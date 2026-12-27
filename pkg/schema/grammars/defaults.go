package grammars

import (
	"database/sql/driver"
	"fmt"
	"reflect"
	"strconv"
	"time"

	"github.com/gopackx/go-migration/pkg/schema"
)

// literalStyle is how a dialect writes the literals of DEFAULT values.
type literalStyle struct {
	quoteString func(string) string
	formatTime  func(time.Time) string
}

var (
	postgresLiterals = literalStyle{quoteString, func(t time.Time) string {
		return t.Format("2006-01-02 15:04:05.999999-07:00")
	}}
	// The columns of MySQL and SQLite hold no time zone. The time is written in
	// UTC, as the MySQL driver does by default and CURRENT_TIMESTAMP on SQLite.
	mysqlLiterals = literalStyle{mysqlQuoteString, func(t time.Time) string {
		return t.UTC().Format("2006-01-02 15:04:05") // TIMESTAMP has no fractions
	}}
	sqliteLiterals = literalStyle{quoteString, func(t time.Time) string {
		return t.UTC().Format("2006-01-02 15:04:05.999999")
	}}
)

// defaultValue returns the default value of col as SQL. As with the arguments
// of database/sql, only the underlying type of a value counts: a constant of
// type "type Status string" is a string, whether or not it has a String method.
func (l literalStyle) defaultValue(col schema.ColumnDefinition) string {
	value := col.DefaultValue
	if raw, ok := value.(schema.RawExpression); ok {
		return raw.Expression
	}

	// A driver.Valuer, such as sql.NullString or a UUID type, knows its
	// database representation.
	if valuer, ok := value.(driver.Valuer); ok && !isNilPointer(value) {
		if v, err := valuer.Value(); err == nil {
			value = v
		}
	}

	rv := reflect.ValueOf(value)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return "NULL"
		}
		rv = rv.Elem()
	}
	if !rv.IsValid() {
		return "NULL"
	}

	if t, ok := rv.Interface().(time.Time); ok {
		if col.Type == schema.TypeDate {
			return l.quoteString(t.Format("2006-01-02"))
		}
		return l.quoteString(l.formatTime(t))
	}
	if rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() == reflect.Uint8 {
		return l.quoteString(string(rv.Bytes())) // []byte, json.RawMessage
	}

	switch rv.Kind() {
	case reflect.String:
		return l.quoteString(rv.String())
	case reflect.Bool:
		if rv.Bool() {
			return "TRUE"
		}
		return "FALSE"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(rv.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(rv.Uint(), 10)
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(rv.Float(), 'g', -1, rv.Type().Bits())
	default:
		return fmt.Sprintf("%v", value)
	}
}

func isNilPointer(value any) bool {
	rv := reflect.ValueOf(value)
	return rv.Kind() == reflect.Pointer && rv.IsNil()
}

// isInteger reports whether t is one of the integer types, the ones that can be
// auto-incrementing.
func isInteger(t schema.ColumnType) bool {
	switch t {
	case schema.TypeInteger, schema.TypeBigInteger, schema.TypeSmallInt, schema.TypeTinyInt:
		return true
	}
	return false
}

// checkForeignKeys returns an error for a foreign key that does not say what it
// references. SQLite would accept it, and then reject every row inserted.
func checkForeignKeys(bp *schema.Blueprint) error {
	for _, fk := range bp.ForeignKeys() {
		if fk.RefTable == "" || fk.RefColumn == "" {
			return fmt.Errorf(`foreign key on column %q: the referenced column and table are required, as in Foreign(%q).References("id").On("users")`,
				fk.Column, fk.Column)
		}
	}
	return nil
}
