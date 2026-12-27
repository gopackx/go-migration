package grammars

import (
	"fmt"
	"strings"

	"github.com/gopackx/go-migration/pkg/schema"
)

// ErrUnsupportedType is returned when a column type is not supported by the grammar.
var ErrUnsupportedType = fmt.Errorf("unsupported column type")

// PostgresGrammar compiles Blueprint definitions into PostgreSQL-specific SQL.
type PostgresGrammar struct{}

// NewPostgresGrammar creates a new PostgresGrammar.
func NewPostgresGrammar() *PostgresGrammar {
	return &PostgresGrammar{}
}

// CompileCreate generates a CREATE TABLE statement from the given Blueprint,
// followed by one CREATE INDEX statement per non-unique index.
func (g *PostgresGrammar) CompileCreate(bp *schema.Blueprint) ([]string, error) {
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

	if pk := primaryKeyColumns(columns); len(pk) > 0 {
		parts = append(parts, fmt.Sprintf("PRIMARY KEY (%s)", strings.Join(quoteSlice(pk), ", ")))
	}

	// Compile foreign keys. One that references a unique index of this same
	// table can only be added once that index exists.
	var deferred []string
	for _, fk := range bp.ForeignKeys() {
		if fk.RefTable == bp.Table() && hasUniqueIndex(bp, fk.RefColumn) {
			deferred = append(deferred, fmt.Sprintf("ALTER TABLE %s ADD %s", quote(bp.Table()), g.compileForeignKey(fk)))
			continue
		}
		parts = append(parts, g.compileForeignKey(fk))
	}

	stmts := []string{fmt.Sprintf("CREATE TABLE %s (%s)", quote(bp.Table()), strings.Join(parts, ", "))}

	// Indexes cannot be declared inline in PostgreSQL; emit one CREATE INDEX
	// statement each, to be executed separately. Unique indexes are created the
	// same way rather than as a table constraint, because DROP INDEX
	// (Blueprint.DropIndex) refuses to drop the index of a constraint.
	for _, idx := range bp.Indexes() {
		stmts = append(stmts, g.compileIndex(bp.Table(), idx))
	}

	return append(stmts, deferred...), nil
}

// hasUniqueIndex reports whether bp declares a UniqueIndex on just column.
func hasUniqueIndex(bp *schema.Blueprint, column string) bool {
	for _, idx := range bp.Indexes() {
		if idx.Type == schema.IndexUnique && len(idx.Columns) == 1 && idx.Columns[0] == column {
			return true
		}
	}
	return false
}

// compileIndex generates the CREATE INDEX statement for one index.
func (g *PostgresGrammar) compileIndex(table string, idx schema.IndexDefinition) string {
	create, method, cols := "CREATE INDEX", "", quoteSlice(idx.Columns)
	switch idx.Type {
	case schema.IndexUnique:
		create = "CREATE UNIQUE INDEX"
	case schema.IndexFulltext:
		// One multicolumn GIN index with a text search vector per column. It
		// serves a search on any of the columns, and unlike a concatenation of
		// the vectors it still finds a row in which another column is NULL.
		method = " USING GIN"
		for i, col := range cols {
			cols[i] = fmt.Sprintf("to_tsvector('english', %s)", col)
		}
	case schema.IndexSpatial:
		method = " USING GIST"
	}
	return fmt.Sprintf("%s %s ON %s%s (%s)", create, quote(idx.Name), quote(table), method, strings.Join(cols, ", "))
}

// primaryKeyColumns returns the names of the columns marked Primary.
func primaryKeyColumns(columns []schema.ColumnDefinition) []string {
	var names []string
	for _, col := range columns {
		if col.IsPrimary {
			names = append(names, col.Name)
		}
	}
	return names
}

// CompileAlter generates ALTER TABLE statements from the given Blueprint.
func (g *PostgresGrammar) CompileAlter(bp *schema.Blueprint) ([]string, error) {
	if err := checkForeignKeys(bp); err != nil {
		return nil, err
	}

	var stmts []string
	table := quote(bp.Table())
	addColumns := func(columns []schema.ColumnDefinition) error {
		for _, col := range columns {
			colSQL, err := g.compileColumnDef(col)
			if err != nil {
				return err
			}
			stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s", table, colSQL))
		}
		return nil
	}

	// Add new columns
	before, after := bp.AlterColumns()
	if err := addColumns(before); err != nil {
		return nil, err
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
			stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s", table, quote(cmd.Name)))
		}
	}

	// Add the columns that take the name of one dropped or renamed above
	if err := addColumns(after); err != nil {
		return nil, err
	}

	// Add the primary key, after the commands so that the previous primary key
	// column can be dropped in the same Alter.
	if pk := primaryKeyColumns(bp.Columns()); len(pk) > 0 {
		stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ADD PRIMARY KEY (%s)", table, strings.Join(quoteSlice(pk), ", ")))
	}

	// Add new indexes
	for _, idx := range bp.Indexes() {
		stmts = append(stmts, g.compileIndex(bp.Table(), idx))
	}

	// Add new foreign keys
	for _, fk := range bp.ForeignKeys() {
		fkSQL := g.compileForeignKey(fk)
		stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ADD %s", table, fkSQL))
	}

	return stmts, nil
}

// CompileDrop generates a DROP TABLE statement.
func (g *PostgresGrammar) CompileDrop(table string) string {
	return fmt.Sprintf("DROP TABLE %s", quote(table))
}

// CompileDropIfExists generates a DROP TABLE IF EXISTS statement.
func (g *PostgresGrammar) CompileDropIfExists(table string) string {
	return fmt.Sprintf("DROP TABLE IF EXISTS %s", quote(table))
}

// CompileRename generates an ALTER TABLE ... RENAME TO statement.
func (g *PostgresGrammar) CompileRename(from, to string) string {
	return fmt.Sprintf("ALTER TABLE %s RENAME TO %s", quote(from), quote(to))
}

// CompileHasTable generates a query to check if a table exists in the current
// schema: the first existing schema of the connection's search_path, "public"
// by default, which is where CREATE TABLE creates it.
func (g *PostgresGrammar) CompileHasTable(table string) string {
	return fmt.Sprintf("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = %s", quoteString(table))
}

// CompileHasTableIn generates a query to check if a table exists in the given
// schema.
func (g *PostgresGrammar) CompileHasTableIn(schemaName, table string) string {
	return fmt.Sprintf("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = %s AND table_name = %s", quoteString(schemaName), quoteString(table))
}

// CompileHasColumn generates a query to check if a column exists in a table of
// the current schema (see CompileHasTable).
func (g *PostgresGrammar) CompileHasColumn(table, column string) string {
	return fmt.Sprintf("SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = %s AND column_name = %s", quoteString(table), quoteString(column))
}

// CompileListTables generates a query listing all tables in the current schema
// (see CompileHasTable).
func (g *PostgresGrammar) CompileListTables() string {
	return "SELECT tablename FROM pg_tables WHERE schemaname = current_schema()"
}

// CompileDropAllTables generates the statement that drops all tables by
// dropping and recreating the current schema (see CompileHasTable), so that no
// other schema is touched. It is a single DO block, because once the schema is
// gone current_schema() no longer names it; being one statement also means
// that the schema is kept if it cannot be created again. The table list is not
// needed and is ignored.
func (g *PostgresGrammar) CompileDropAllTables(tables []string) []string {
	return []string{
		"DO $$ DECLARE s text := current_schema(); BEGIN" +
			" IF s IS NULL THEN RAISE EXCEPTION 'no schema in the search_path exists'; END IF;" +
			" EXECUTE format('DROP SCHEMA %I CASCADE', s);" +
			" EXECUTE format('CREATE SCHEMA %I', s);" +
			" END $$",
	}
}

// CompileTrackingTable generates the CREATE TABLE IF NOT EXISTS statement for
// the migration tracking table. The table name may be schema-qualified and is
// quoted with schema.QuoteQualified.
func (g *PostgresGrammar) CompileTrackingTable(table string) string {
	return fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
		id         SERIAL PRIMARY KEY,
		migration  VARCHAR(255) NOT NULL UNIQUE,
		batch      INTEGER NOT NULL,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`, schema.QuoteQualified(g, table))
}

// QuoteIdentifier quotes a table or column name for PostgreSQL: it is wrapped
// in double quotes, and embedded double quotes are doubled.
func (g *PostgresGrammar) QuoteIdentifier(name string) string {
	return quote(name)
}

// Placeholder returns the PostgreSQL positional placeholder ($1, $2, ...).
func (g *PostgresGrammar) Placeholder(index int) string {
	return fmt.Sprintf("$%d", index)
}

// CompileTryLock returns a query that tries to take a session-level advisory
// lock on hashtext(key). Advisory locks are scoped to the current database.
func (g *PostgresGrammar) CompileTryLock(key string) string {
	return "SELECT pg_try_advisory_lock(hashtext($1))"
}

// CompileUnlock returns a query that releases the advisory lock taken by
// CompileTryLock.
func (g *PostgresGrammar) CompileUnlock(key string) string {
	return "SELECT pg_advisory_unlock(hashtext($1))"
}

// CompileColumnType returns the PostgreSQL-specific SQL type string for a column.
func (g *PostgresGrammar) CompileColumnType(col schema.ColumnDefinition) (string, error) {
	switch col.Type {
	case schema.TypeString:
		length := col.Length
		if length <= 0 {
			length = 255
		}
		return fmt.Sprintf("VARCHAR(%d)", length), nil
	case schema.TypeText:
		return "TEXT", nil
	case schema.TypeInteger:
		if col.IsAutoIncrement {
			return "SERIAL", nil
		}
		return "INTEGER", nil
	case schema.TypeBigInteger:
		if col.IsAutoIncrement {
			return "BIGSERIAL", nil
		}
		return "BIGINT", nil
	case schema.TypeBoolean:
		return "BOOLEAN", nil
	case schema.TypeTimestamp:
		return "TIMESTAMPTZ", nil
	case schema.TypeDate:
		return "DATE", nil
	case schema.TypeDecimal:
		precision := col.Precision
		scale := col.Scale
		if precision <= 0 {
			precision = 10
		}
		if scale < 0 {
			scale = 0
		}
		return fmt.Sprintf("DECIMAL(%d, %d)", precision, scale), nil
	case schema.TypeFloat:
		return "DOUBLE PRECISION", nil
	case schema.TypeUUID:
		return "UUID", nil
	case schema.TypeJSON:
		return "JSONB", nil
	case schema.TypeBinary:
		return "BYTEA", nil
	case schema.TypeEnum:
		if len(col.AllowedValues) == 0 {
			return "", fmt.Errorf("column %q: enum column requires at least one allowed value", col.Name)
		}
		quoted := make([]string, len(col.AllowedValues))
		for i, v := range col.AllowedValues {
			quoted[i] = quoteString(v)
		}
		return fmt.Sprintf(`VARCHAR(255) CHECK (%s IN (%s))`, quote(col.Name), strings.Join(quoted, ",")), nil
	case schema.TypeChar:
		length := col.Length
		if length <= 0 {
			length = 255
		}
		return fmt.Sprintf("CHAR(%d)", length), nil
	case schema.TypeLongText:
		return "TEXT", nil
	case schema.TypeMediumText:
		return "TEXT", nil
	case schema.TypeTinyInt, schema.TypeSmallInt:
		if col.IsAutoIncrement {
			return "SMALLSERIAL", nil
		}
		return "SMALLINT", nil
	default:
		return "", fmt.Errorf("column %q: type %q: %w", col.Name, col.Type.String(), ErrUnsupportedType)
	}
}

// compileColumnDef compiles a single column definition into SQL.
func (g *PostgresGrammar) compileColumnDef(col schema.ColumnDefinition) (string, error) {
	colType, err := g.CompileColumnType(col)
	if err != nil {
		return "", err
	}

	var sb strings.Builder
	sb.WriteString(quote(col.Name))
	sb.WriteString(" ")
	sb.WriteString(colType)

	// For the SERIAL types, skip NOT NULL (they are implicitly NOT NULL)
	isSerial := col.IsAutoIncrement && isInteger(col.Type)

	if !col.IsNullable && !isSerial {
		sb.WriteString(" NOT NULL")
	}

	if col.DefaultValue != nil {
		sb.WriteString(fmt.Sprintf(" DEFAULT %s", postgresLiterals.defaultValue(col)))
	}

	if col.IsUnique {
		sb.WriteString(" UNIQUE")
	}

	return sb.String(), nil
}

// compileForeignKey compiles a foreign key constraint into SQL.
func (g *PostgresGrammar) compileForeignKey(fk schema.ForeignKeyDefinition) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("CONSTRAINT %s FOREIGN KEY (%s) REFERENCES %s (%s)",
		quote(fk.Name), quote(fk.Column), quote(fk.RefTable), quote(fk.RefColumn)))

	if fk.OnDelete != "" {
		sb.WriteString(fmt.Sprintf(" ON DELETE %s", fk.OnDelete))
	}
	if fk.OnUpdate != "" {
		sb.WriteString(fmt.Sprintf(" ON UPDATE %s", fk.OnUpdate))
	}

	return sb.String()
}

// quote wraps an identifier in double quotes, doubling any embedded double
// quote, as PostgreSQL and SQLite expect.
func quote(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// quoteString returns s as a single-quoted SQL string literal for PostgreSQL
// and SQLite, doubling any embedded single quote. A backslash is an ordinary
// character there; for MySQL use mysqlQuoteString.
func quoteString(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// quoteSlice quotes each element in a string slice.
func quoteSlice(names []string) []string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = quote(n)
	}
	return quoted
}
