package grammars

import (
	"fmt"
	"strings"

	"github.com/gopackx/go-migration/pkg/schema"
)

// SQLiteGrammar compiles Blueprint definitions into SQLite-specific SQL.
type SQLiteGrammar struct{}

// NewSQLiteGrammar creates a new SQLiteGrammar.
func NewSQLiteGrammar() *SQLiteGrammar {
	return &SQLiteGrammar{}
}

// CompileCreate generates a CREATE TABLE statement from the given Blueprint.
func (g *SQLiteGrammar) CompileCreate(bp *schema.Blueprint) ([]string, error) {
	columns := bp.Columns()
	if len(columns) == 0 {
		return nil, fmt.Errorf("table %q: no columns defined", bp.Table())
	}
	if err := checkForeignKeys(bp); err != nil {
		return nil, err
	}

	var parts []string

	// Compile columns
	for _, col := range columns {
		colSQL, err := g.compileColumnDef(col)
		if err != nil {
			return nil, err
		}
		parts = append(parts, colSQL)
	}

	// Collect primary key columns that are NOT auto-increment INTEGER
	// (auto-increment INTEGER PRIMARY KEY is handled inline in compileColumnDef)
	var pkCols []string
	for _, col := range columns {
		if col.IsPrimary && !g.isInlineAutoIncrementPK(col) {
			pkCols = append(pkCols, quote(col.Name))
		}
	}
	if len(pkCols) > 0 {
		parts = append(parts, fmt.Sprintf("PRIMARY KEY (%s)", strings.Join(pkCols, ", ")))
	}

	// Compile foreign keys
	for _, fk := range bp.ForeignKeys() {
		parts = append(parts, fmt.Sprintf("CONSTRAINT %s FOREIGN KEY (%s) %s",
			quote(fk.Name), quote(fk.Column), g.compileReferences(fk)))
	}

	stmts := []string{fmt.Sprintf("CREATE TABLE %s (%s)", quote(bp.Table()), strings.Join(parts, ", "))}

	// Emit one CREATE INDEX statement per index, to be executed separately.
	// Unique indexes are created the same way rather than as a table
	// constraint, because SQLite cannot drop a constraint
	// (Blueprint.DropIndex).
	indexes, err := g.compileIndexes(bp)
	if err != nil {
		return nil, err
	}
	return append(stmts, indexes...), nil
}

// compileIndexes generates the CREATE INDEX statement of every index in bp.
func (g *SQLiteGrammar) compileIndexes(bp *schema.Blueprint) ([]string, error) {
	var stmts []string
	for _, idx := range bp.Indexes() {
		create := "CREATE INDEX"
		switch idx.Type {
		case schema.IndexFulltext:
			return nil, fmt.Errorf("fulltext indexes are not supported by SQLite")
		case schema.IndexSpatial:
			return nil, fmt.Errorf("spatial indexes are not supported by SQLite")
		case schema.IndexUnique:
			create = "CREATE UNIQUE INDEX"
		}
		stmts = append(stmts, fmt.Sprintf("%s %s ON %s (%s)",
			create, quote(idx.Name), quote(bp.Table()), strings.Join(quoteSlice(idx.Columns), ", ")))
	}
	return stmts, nil
}

// CompileAlter generates ALTER TABLE statements from the given Blueprint.
//
// SQLite's ALTER TABLE is limited. A foreign key can only be added together
// with its column, and a primary key cannot be added, nor a foreign key
// dropped, at all: for those an error is returned, before anything has been
// executed.
func (g *SQLiteGrammar) CompileAlter(bp *schema.Blueprint) ([]string, error) {
	if err := checkForeignKeys(bp); err != nil {
		return nil, err
	}

	var stmts []string
	table := quote(bp.Table())

	// Foreign keys by the column they are declared on.
	foreignKeys := make(map[string][]schema.ForeignKeyDefinition)
	for _, fk := range bp.ForeignKeys() {
		foreignKeys[fk.Column] = append(foreignKeys[fk.Column], fk)
	}

	var uniqueIndexes []string
	addColumn := func(col schema.ColumnDefinition) error {
		if col.IsPrimary {
			return fmt.Errorf("column %q: SQLite cannot add a primary key to an existing table", col.Name)
		}
		if col.IsUnique {
			// SQLite cannot add a UNIQUE column; add an index instead, named
			// like UniqueIndex would name it.
			col.IsUnique = false
			if name := "uniq_" + bp.Table() + "_" + col.Name; !hasIndexNamed(bp, name) {
				uniqueIndexes = append(uniqueIndexes, fmt.Sprintf("CREATE UNIQUE INDEX %s ON %s (%s)", quote(name), table, quote(col.Name)))
			}
		}
		colSQL, err := g.compileColumnDef(col)
		if err != nil {
			return err
		}
		for _, fk := range foreignKeys[col.Name] {
			colSQL += fmt.Sprintf(" CONSTRAINT %s %s", quote(fk.Name), g.compileReferences(fk))
		}
		delete(foreignKeys, col.Name)
		stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s", table, colSQL))
		return nil
	}

	// Add new columns
	before, after := bp.AlterColumns()
	for _, col := range before {
		if err := addColumn(col); err != nil {
			return nil, err
		}
	}

	// Process commands
	for _, cmd := range bp.Commands() {
		switch cmd.Type {
		case schema.CommandDropColumn:
			stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s", table, quote(cmd.Name)))
		case schema.CommandRenameColumn:
			stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s RENAME COLUMN %s TO %s", table, quote(cmd.Name), quote(cmd.To)))
		case schema.CommandDropIndex:
			stmts = append(stmts, fmt.Sprintf("DROP INDEX %s", quote(cmd.Name)))
		case schema.CommandDropForeign:
			return nil, fmt.Errorf("foreign key %q: SQLite cannot drop a foreign key; recreate the table without it", cmd.Name)
		}
	}

	// Add the columns that take the name of one dropped or renamed above
	for _, col := range after {
		if err := addColumn(col); err != nil {
			return nil, err
		}
	}

	// The foreign keys that are left are on an existing column.
	for _, fk := range bp.ForeignKeys() {
		if _, left := foreignKeys[fk.Column]; left {
			return nil, fmt.Errorf("foreign key %q: SQLite cannot add a foreign key to the existing column %q, only to a column added in the same Alter", fk.Name, fk.Column)
		}
	}

	// Add new indexes
	indexes, err := g.compileIndexes(bp)
	if err != nil {
		return nil, err
	}
	stmts = append(stmts, uniqueIndexes...)
	return append(stmts, indexes...), nil
}

// hasIndexNamed reports whether bp declares an index with the given name.
func hasIndexNamed(bp *schema.Blueprint, name string) bool {
	for _, idx := range bp.Indexes() {
		if idx.Name == name {
			return true
		}
	}
	return false
}

// CompileDrop generates a DROP TABLE statement.
func (g *SQLiteGrammar) CompileDrop(table string) string {
	return fmt.Sprintf("DROP TABLE %s", quote(table))
}

// CompileDropIfExists generates a DROP TABLE IF EXISTS statement.
func (g *SQLiteGrammar) CompileDropIfExists(table string) string {
	return fmt.Sprintf("DROP TABLE IF EXISTS %s", quote(table))
}

// CompileRename generates an ALTER TABLE ... RENAME TO statement.
func (g *SQLiteGrammar) CompileRename(from, to string) string {
	return fmt.Sprintf("ALTER TABLE %s RENAME TO %s", quote(from), quote(to))
}

// CompileHasTable generates a query to check if a table exists using sqlite_master.
func (g *SQLiteGrammar) CompileHasTable(table string) string {
	return fmt.Sprintf("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=%s", quoteString(table))
}

// CompileHasTableIn generates a query to check if a table exists in the given
// database ("main", "temp" or an attached database), by reading that
// database's sqlite_master.
func (g *SQLiteGrammar) CompileHasTableIn(schemaName, table string) string {
	return fmt.Sprintf("SELECT COUNT(*) FROM %s.sqlite_master WHERE type='table' AND name=%s", quote(schemaName), quoteString(table))
}

// CompileHasColumn generates a PRAGMA table_info query to check column existence.
func (g *SQLiteGrammar) CompileHasColumn(table, column string) string {
	return fmt.Sprintf("SELECT COUNT(*) FROM pragma_table_info(%s) WHERE name=%s", quoteString(table), quoteString(column))
}

// CompileListTables generates a query listing all user tables (excluding
// SQLite's internal sqlite_* tables).
func (g *SQLiteGrammar) CompileListTables() string {
	return `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite\_%' ESCAPE '\'`
}

// CompileListViews generates a query listing all views.
func (g *SQLiteGrammar) CompileListViews() string {
	return "SELECT name FROM sqlite_master WHERE type='view'"
}

// CompileDropView generates a DROP VIEW IF EXISTS statement.
func (g *SQLiteGrammar) CompileDropView(view string) string {
	return fmt.Sprintf("DROP VIEW IF EXISTS %s", quote(view))
}

// CompileDropAllTables generates statements to drop every given table.
// SQLite cannot drop all tables in a single statement, so foreign key
// enforcement is switched off and each table is dropped individually.
func (g *SQLiteGrammar) CompileDropAllTables(tables []string) []string {
	stmts := make([]string, 0, len(tables)+1)
	stmts = append(stmts, "PRAGMA foreign_keys = OFF")
	for _, t := range tables {
		stmts = append(stmts, g.CompileDropIfExists(t))
	}
	return stmts
}

// CompileTrackingTable generates the CREATE TABLE IF NOT EXISTS statement for
// the migration tracking table. The table name may be qualified with an
// attached database name and is quoted with schema.QuoteQualified.
func (g *SQLiteGrammar) CompileTrackingTable(table string) string {
	return fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		migration  VARCHAR(255) NOT NULL UNIQUE,
		batch      INTEGER NOT NULL,
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`, schema.QuoteQualified(g, table))
}

// QuoteIdentifier quotes a table or column name for SQLite: it is wrapped in
// double quotes, and embedded double quotes are doubled.
func (g *SQLiteGrammar) QuoteIdentifier(name string) string {
	return quote(name)
}

// Placeholder returns the SQLite placeholder ("?").
func (g *SQLiteGrammar) Placeholder(index int) string {
	return "?"
}

// CompileTryLock returns "": SQLite needs no explicit migration lock, since
// its database file lock already serialises writers.
func (g *SQLiteGrammar) CompileTryLock(key string) string {
	return ""
}

// CompileUnlock returns "" (see CompileTryLock).
func (g *SQLiteGrammar) CompileUnlock(key string) string {
	return ""
}

// CompileColumnType returns the SQLite-specific SQL type string for a column.
func (g *SQLiteGrammar) CompileColumnType(col schema.ColumnDefinition) (string, error) {
	switch col.Type {
	case schema.TypeString:
		return "TEXT", nil
	case schema.TypeText:
		return "TEXT", nil
	case schema.TypeInteger, schema.TypeBigInteger, schema.TypeSmallInt, schema.TypeTinyInt:
		if col.IsAutoIncrement && col.IsPrimary {
			return "INTEGER PRIMARY KEY AUTOINCREMENT", nil
		}
		return "INTEGER", nil
	case schema.TypeBoolean:
		return "INTEGER", nil
	case schema.TypeTimestamp:
		return "TEXT", nil
	case schema.TypeDate:
		return "TEXT", nil
	case schema.TypeDecimal:
		return "REAL", nil
	case schema.TypeFloat:
		return "REAL", nil
	case schema.TypeUUID:
		return "TEXT", nil
	case schema.TypeJSON:
		return "TEXT", nil
	case schema.TypeBinary:
		return "BLOB", nil
	case schema.TypeEnum:
		if len(col.AllowedValues) == 0 {
			return "", fmt.Errorf("column %q: enum column requires at least one allowed value", col.Name)
		}
		quoted := make([]string, len(col.AllowedValues))
		for i, v := range col.AllowedValues {
			quoted[i] = quoteString(v)
		}
		return fmt.Sprintf(`TEXT CHECK (%s IN (%s))`, quote(col.Name), strings.Join(quoted, ",")), nil
	case schema.TypeChar:
		return "TEXT", nil
	case schema.TypeLongText:
		return "TEXT", nil
	case schema.TypeMediumText:
		return "TEXT", nil
	default:
		return "", fmt.Errorf("column %q: type %q: %w", col.Name, col.Type.String(), ErrUnsupportedType)
	}
}

// isInlineAutoIncrementPK returns true if the column is an auto-increment
// integer primary key, which SQLite handles inline (INTEGER PRIMARY KEY AUTOINCREMENT).
func (g *SQLiteGrammar) isInlineAutoIncrementPK(col schema.ColumnDefinition) bool {
	return col.IsPrimary && col.IsAutoIncrement && isInteger(col.Type)
}

// compileColumnDef compiles a single column definition into SQL.
func (g *SQLiteGrammar) compileColumnDef(col schema.ColumnDefinition) (string, error) {
	colType, err := g.CompileColumnType(col)
	if err != nil {
		return "", err
	}

	var sb strings.Builder
	sb.WriteString(quote(col.Name))
	sb.WriteString(" ")
	sb.WriteString(colType)

	// For INTEGER PRIMARY KEY AUTOINCREMENT, skip NOT NULL and other modifiers
	// since the type string already includes PRIMARY KEY AUTOINCREMENT.
	if g.isInlineAutoIncrementPK(col) {
		return sb.String(), nil
	}

	if !col.IsNullable {
		sb.WriteString(" NOT NULL")
	}

	if col.DefaultValue != nil {
		sb.WriteString(fmt.Sprintf(" DEFAULT %s", sqliteLiterals.defaultValue(col)))
	}

	if col.IsUnique {
		sb.WriteString(" UNIQUE")
	}

	return sb.String(), nil
}

// compileReferences compiles the REFERENCES clause of a foreign key.
func (g *SQLiteGrammar) compileReferences(fk schema.ForeignKeyDefinition) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("REFERENCES %s (%s)", quote(fk.RefTable), quote(fk.RefColumn)))

	if fk.OnDelete != "" {
		sb.WriteString(fmt.Sprintf(" ON DELETE %s", fk.OnDelete))
	}
	if fk.OnUpdate != "" {
		sb.WriteString(fmt.Sprintf(" ON UPDATE %s", fk.OnUpdate))
	}

	return sb.String()
}
