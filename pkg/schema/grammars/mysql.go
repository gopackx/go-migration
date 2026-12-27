package grammars

import (
	"fmt"
	"strings"

	"github.com/gopackx/go-migration/pkg/schema"
)

// MySQLGrammar compiles Blueprint definitions into MySQL-specific SQL.
type MySQLGrammar struct{}

// NewMySQLGrammar creates a new MySQLGrammar.
func NewMySQLGrammar() *MySQLGrammar {
	return &MySQLGrammar{}
}

// CompileCreate generates a CREATE TABLE statement from the given Blueprint.
// MySQL declares every index inline, so exactly one statement is returned.
func (g *MySQLGrammar) CompileCreate(bp *schema.Blueprint) ([]string, error) {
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
		parts = append(parts, fmt.Sprintf("PRIMARY KEY (%s)", strings.Join(mysqlQuoteSlice(pk), ", ")))
	}

	// Compile indexes
	for _, idx := range bp.Indexes() {
		quotedCols := mysqlQuoteSlice(idx.Columns)
		switch idx.Type {
		case schema.IndexUnique:
			parts = append(parts, fmt.Sprintf("UNIQUE KEY %s (%s)", mysqlQuote(idx.Name), strings.Join(quotedCols, ", ")))
		case schema.IndexFulltext:
			parts = append(parts, fmt.Sprintf("FULLTEXT KEY %s (%s)", mysqlQuote(idx.Name), strings.Join(quotedCols, ", ")))
		case schema.IndexSpatial:
			parts = append(parts, fmt.Sprintf("SPATIAL KEY %s (%s)", mysqlQuote(idx.Name), strings.Join(quotedCols, ", ")))
		default:
			parts = append(parts, fmt.Sprintf("KEY %s (%s)", mysqlQuote(idx.Name), strings.Join(quotedCols, ", ")))
		}
	}

	// Compile foreign keys
	for _, fk := range bp.ForeignKeys() {
		fkSQL := g.compileForeignKey(fk)
		parts = append(parts, fkSQL)
	}

	sql := fmt.Sprintf("CREATE TABLE %s (%s)", mysqlQuote(bp.Table()), strings.Join(parts, ", "))
	return []string{sql}, nil
}

// CompileAlter generates ALTER TABLE statements from the given Blueprint.
func (g *MySQLGrammar) CompileAlter(bp *schema.Blueprint) ([]string, error) {
	if err := checkForeignKeys(bp); err != nil {
		return nil, err
	}

	var stmts []string
	table := mysqlQuote(bp.Table())
	alter := func(clause string) {
		stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s %s", table, clause))
	}

	var addPrimary string
	if pk := primaryKeyColumns(bp.Columns()); len(pk) > 0 {
		addPrimary = fmt.Sprintf("ADD PRIMARY KEY (%s)", strings.Join(mysqlQuoteSlice(pk), ", "))
	}

	before, after := bp.AlterColumns()
	// MySQL only accepts an AUTO_INCREMENT column together with its key, so the
	// columns and the primary key are then added by one statement. It has to
	// come after a DropColumn, which may drop the previous primary key.
	oneStatement := addPrimary != "" && hasAutoIncrement(bp.Columns())
	if oneStatement && dropsColumn(bp) {
		before, after = nil, bp.Columns()
	}
	addColumns := func(columns []schema.ColumnDefinition) error {
		var adds []string
		for _, col := range columns {
			colSQL, err := g.compileColumnDef(col)
			if err != nil {
				return err
			}
			adds = append(adds, "ADD COLUMN "+colSQL)
		}
		if oneStatement && hasAutoIncrement(columns) {
			alter(strings.Join(append(adds, addPrimary), ", "))
			addPrimary = ""
			return nil
		}
		for _, add := range adds {
			alter(add)
		}
		return nil
	}

	// Add new columns
	if err := addColumns(before); err != nil {
		return nil, err
	}

	// Process commands
	for _, cmd := range bp.Commands() {
		switch cmd.Type {
		case schema.CommandDropColumn:
			stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s", table, mysqlQuote(cmd.Name)))
		case schema.CommandRenameColumn:
			stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s RENAME COLUMN %s TO %s", table, mysqlQuote(cmd.Name), mysqlQuote(cmd.To)))
		case schema.CommandDropIndex:
			stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s DROP INDEX %s", table, mysqlQuote(cmd.Name)))
		case schema.CommandDropForeign:
			stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s DROP FOREIGN KEY %s", table, mysqlQuote(cmd.Name)))
		}
	}

	// Add the columns that take the name of one dropped or renamed above
	if err := addColumns(after); err != nil {
		return nil, err
	}

	// Add the primary key, after the commands so that the previous primary key
	// column can be dropped in the same Alter.
	if addPrimary != "" {
		stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s %s", table, addPrimary))
	}

	// Add new indexes
	for _, idx := range bp.Indexes() {
		quotedCols := mysqlQuoteSlice(idx.Columns)
		switch idx.Type {
		case schema.IndexUnique:
			stmts = append(stmts, fmt.Sprintf("CREATE UNIQUE INDEX %s ON %s (%s)", mysqlQuote(idx.Name), table, strings.Join(quotedCols, ", ")))
		case schema.IndexFulltext:
			stmts = append(stmts, fmt.Sprintf("CREATE FULLTEXT INDEX %s ON %s (%s)", mysqlQuote(idx.Name), table, strings.Join(quotedCols, ", ")))
		case schema.IndexSpatial:
			stmts = append(stmts, fmt.Sprintf("CREATE SPATIAL INDEX %s ON %s (%s)", mysqlQuote(idx.Name), table, strings.Join(quotedCols, ", ")))
		default:
			stmts = append(stmts, fmt.Sprintf("CREATE INDEX %s ON %s (%s)", mysqlQuote(idx.Name), table, strings.Join(quotedCols, ", ")))
		}
	}

	// Add new foreign keys
	for _, fk := range bp.ForeignKeys() {
		fkSQL := g.compileForeignKey(fk)
		stmts = append(stmts, fmt.Sprintf("ALTER TABLE %s ADD %s", table, fkSQL))
	}

	return stmts, nil
}

// hasAutoIncrement reports whether one of columns is AUTO_INCREMENT.
func hasAutoIncrement(columns []schema.ColumnDefinition) bool {
	for _, col := range columns {
		if col.IsAutoIncrement && isInteger(col.Type) {
			return true
		}
	}
	return false
}

// dropsColumn reports whether bp drops a column.
func dropsColumn(bp *schema.Blueprint) bool {
	for _, cmd := range bp.Commands() {
		if cmd.Type == schema.CommandDropColumn {
			return true
		}
	}
	return false
}

// CompileDrop generates a DROP TABLE statement.
func (g *MySQLGrammar) CompileDrop(table string) string {
	return fmt.Sprintf("DROP TABLE %s", mysqlQuote(table))
}

// CompileDropIfExists generates a DROP TABLE IF EXISTS statement.
func (g *MySQLGrammar) CompileDropIfExists(table string) string {
	return fmt.Sprintf("DROP TABLE IF EXISTS %s", mysqlQuote(table))
}

// CompileRename generates a RENAME TABLE statement.
func (g *MySQLGrammar) CompileRename(from, to string) string {
	return fmt.Sprintf("RENAME TABLE %s TO %s", mysqlQuote(from), mysqlQuote(to))
}

// CompileHasTable generates a query to check if a table exists.
func (g *MySQLGrammar) CompileHasTable(table string) string {
	return fmt.Sprintf("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = %s", mysqlQuoteString(table))
}

// CompileHasTableIn generates a query to check if a table exists in the given
// database (MySQL's schema).
func (g *MySQLGrammar) CompileHasTableIn(schemaName, table string) string {
	return fmt.Sprintf("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = %s AND table_name = %s", mysqlQuoteString(schemaName), mysqlQuoteString(table))
}

// CompileHasColumn generates a query to check if a column exists in a table.
func (g *MySQLGrammar) CompileHasColumn(table, column string) string {
	return fmt.Sprintf("SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = %s AND column_name = %s", mysqlQuoteString(table), mysqlQuoteString(column))
}

// CompileListTables generates a query listing all base tables in the
// current database.
func (g *MySQLGrammar) CompileListTables() string {
	return "SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE() AND table_type = 'BASE TABLE'"
}

// CompileListViews generates a query listing all views in the current database.
func (g *MySQLGrammar) CompileListViews() string {
	return "SELECT table_name FROM information_schema.views WHERE table_schema = DATABASE()"
}

// CompileDropView generates a DROP VIEW IF EXISTS statement.
func (g *MySQLGrammar) CompileDropView(view string) string {
	return fmt.Sprintf("DROP VIEW IF EXISTS %s", mysqlQuote(view))
}

// CompileDropAllTables generates statements to drop every given table with
// foreign key checks disabled. FOREIGN_KEY_CHECKS is a session variable, so
// the statements must run in order on the same connection.
func (g *MySQLGrammar) CompileDropAllTables(tables []string) []string {
	stmts := make([]string, 0, len(tables)+2)
	stmts = append(stmts, "SET FOREIGN_KEY_CHECKS = 0")
	for _, t := range tables {
		stmts = append(stmts, g.CompileDropIfExists(t))
	}
	stmts = append(stmts, "SET FOREIGN_KEY_CHECKS = 1")
	return stmts
}

// CompileTrackingTable generates the CREATE TABLE IF NOT EXISTS statement for
// the migration tracking table. The table name may be qualified with a
// database name and is quoted with schema.QuoteQualified.
func (g *MySQLGrammar) CompileTrackingTable(table string) string {
	return fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
		id         INT AUTO_INCREMENT PRIMARY KEY,
		migration  VARCHAR(255) NOT NULL UNIQUE,
		batch      INTEGER NOT NULL,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`, schema.QuoteQualified(g, table))
}

// QuoteIdentifier quotes a table or column name for MySQL: it is wrapped in
// backticks, and embedded backticks are doubled.
func (g *MySQLGrammar) QuoteIdentifier(name string) string {
	return mysqlQuote(name)
}

// Placeholder returns the MySQL placeholder ("?").
func (g *MySQLGrammar) Placeholder(index int) string {
	return "?"
}

// CompileTryLock returns a query that tries to take a named lock without
// waiting. GET_LOCK names are server-wide, so the key is prefixed with the
// current database name. The result is 1 (acquired), 0 (held elsewhere) or
// NULL (error); callers treat NULL as not acquired.
func (g *MySQLGrammar) CompileTryLock(key string) string {
	return "SELECT GET_LOCK(" + mysqlLockName + ", 0) FROM " + mysqlLockNameFrom
}

// CompileUnlock returns a query that releases the named lock taken by
// CompileTryLock.
func (g *MySQLGrammar) CompileUnlock(key string) string {
	return "SELECT RELEASE_LOCK(" + mysqlLockName + ") FROM " + mysqlLockNameFrom
}

// The name of the migration lock: the database name and the key, or a hash of
// them when that is longer than the 64 characters MySQL allows.
const (
	mysqlLockName     = "IF(CHAR_LENGTH(l.name) > 64, MD5(l.name), l.name)"
	mysqlLockNameFrom = "(SELECT CONCAT(DATABASE(), ':', ?) AS name) AS l"
)

// CompileColumnType returns the MySQL-specific SQL type string for a column.
func (g *MySQLGrammar) CompileColumnType(col schema.ColumnDefinition) (string, error) {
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
		return mysqlNumeric("INT", col), nil
	case schema.TypeBigInteger:
		return mysqlNumeric("BIGINT", col), nil
	case schema.TypeBoolean:
		return "TINYINT(1)", nil
	case schema.TypeTimestamp:
		return "TIMESTAMP", nil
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
		return mysqlNumeric(fmt.Sprintf("DECIMAL(%d, %d)", precision, scale), col), nil
	case schema.TypeFloat:
		return mysqlNumeric("DOUBLE", col), nil
	case schema.TypeUUID:
		return "CHAR(36)", nil
	case schema.TypeJSON:
		return "JSON", nil
	case schema.TypeBinary:
		return "BLOB", nil
	case schema.TypeEnum:
		if len(col.AllowedValues) == 0 {
			return "", fmt.Errorf("column %q: enum column requires at least one allowed value", col.Name)
		}
		quoted := make([]string, len(col.AllowedValues))
		for i, v := range col.AllowedValues {
			quoted[i] = mysqlQuoteString(v)
		}
		return fmt.Sprintf("ENUM(%s)", strings.Join(quoted, ",")), nil
	case schema.TypeChar:
		length := col.Length
		if length <= 0 {
			length = 255
		}
		return fmt.Sprintf("CHAR(%d)", length), nil
	case schema.TypeLongText:
		return "LONGTEXT", nil
	case schema.TypeMediumText:
		return "MEDIUMTEXT", nil
	case schema.TypeTinyInt:
		return mysqlNumeric("TINYINT", col), nil
	case schema.TypeSmallInt:
		return mysqlNumeric("SMALLINT", col), nil
	default:
		return "", fmt.Errorf("column %q: type %q: %w", col.Name, col.Type.String(), ErrUnsupportedType)
	}
}

// mysqlNumeric adds the attributes of col to a numeric type.
func mysqlNumeric(base string, col schema.ColumnDefinition) string {
	if col.IsUnsigned {
		base += " UNSIGNED"
	}
	if col.IsAutoIncrement && isInteger(col.Type) {
		base += " AUTO_INCREMENT"
	}
	return base
}

// compileColumnDef compiles a single column definition into SQL.
func (g *MySQLGrammar) compileColumnDef(col schema.ColumnDefinition) (string, error) {
	colType, err := g.CompileColumnType(col)
	if err != nil {
		return "", err
	}

	var sb strings.Builder
	sb.WriteString(mysqlQuote(col.Name))
	sb.WriteString(" ")
	sb.WriteString(colType)

	if !col.IsNullable {
		sb.WriteString(" NOT NULL")
	} else if col.Type == schema.TypeTimestamp {
		// Without explicit_defaults_for_timestamp (off by default before MySQL
		// 8.0 and MariaDB 10.10) a TIMESTAMP is NOT NULL unless it says NULL.
		sb.WriteString(" NULL")
	}

	if col.DefaultValue != nil {
		sb.WriteString(fmt.Sprintf(" DEFAULT %s", mysqlDefault(col)))
	}

	if col.IsUnique {
		sb.WriteString(" UNIQUE")
	}

	return sb.String(), nil
}

// compileForeignKey compiles a foreign key constraint into SQL.
func (g *MySQLGrammar) compileForeignKey(fk schema.ForeignKeyDefinition) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("CONSTRAINT %s FOREIGN KEY (%s) REFERENCES %s (%s)",
		mysqlQuote(fk.Name), mysqlQuote(fk.Column), mysqlQuote(fk.RefTable), mysqlQuote(fk.RefColumn)))

	if fk.OnDelete != "" {
		sb.WriteString(fmt.Sprintf(" ON DELETE %s", fk.OnDelete))
	}
	if fk.OnUpdate != "" {
		sb.WriteString(fmt.Sprintf(" ON UPDATE %s", fk.OnUpdate))
	}

	return sb.String()
}

// mysqlQuote wraps an identifier in backticks for MySQL, doubling any
// embedded backtick.
func mysqlQuote(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

// mysqlQuoteString returns s as a single-quoted MySQL string literal. Single
// quotes are doubled, and so are backslashes, since MySQL treats a backslash
// in a string literal as an escape character (unless the NO_BACKSLASH_ESCAPES
// SQL mode is set, in which case the value gets two backslashes).
func mysqlQuoteString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// mysqlDefault returns the default value of col as SQL. MySQL accepts only an
// expression, written in parentheses, for a TEXT, JSON or BLOB column.
func mysqlDefault(col schema.ColumnDefinition) string {
	value := mysqlLiterals.defaultValue(col)
	if _, raw := col.DefaultValue.(schema.RawExpression); raw {
		return value
	}
	switch col.Type {
	case schema.TypeText, schema.TypeMediumText, schema.TypeLongText, schema.TypeJSON, schema.TypeBinary:
		return "(" + value + ")"
	}
	return value
}

// mysqlQuoteSlice quotes each element in a string slice with backticks.
func mysqlQuoteSlice(names []string) []string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = mysqlQuote(n)
	}
	return quoted
}
