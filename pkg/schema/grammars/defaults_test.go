package grammars

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/gopackx/go-migration/pkg/schema"
)

type testStatus string

func (testStatus) String() string { return "not the value" }

type testLevel int

func (testLevel) String() string { return "high" }

func TestDefaultValue(t *testing.T) {
	jakarta := time.FixedZone("WIB", 7*3600)
	at := time.Date(2026, 1, 2, 3, 4, 5, 600_000_000, jakarta)
	name := `it's a \`
	var nilString *string

	cases := []struct {
		name                    string
		colType                 schema.ColumnType
		value                   any
		postgres, mysql, sqlite string
	}{
		{"string", schema.TypeString, name, `'it''s a \'`, `'it''s a \\'`, `'it''s a \'`},
		{"string type", schema.TypeString, testStatus("active"), `'active'`, `'active'`, `'active'`},
		{"string pointer", schema.TypeString, &name, `'it''s a \'`, `'it''s a \\'`, `'it''s a \'`},
		{"nil pointer", schema.TypeString, nilString, "NULL", "NULL", "NULL"},
		{"int type", schema.TypeInteger, testLevel(3), "3", "3", "3"},
		{"uint64", schema.TypeBigInteger, uint64(1 << 63), "9223372036854775808", "9223372036854775808", "9223372036854775808"},
		{"float32", schema.TypeFloat, float32(0.1), "0.1", "0.1", "0.1"},
		{"bool", schema.TypeBoolean, true, "TRUE", "TRUE", "TRUE"},
		{"raw", schema.TypeText, schema.Raw("now()"), "now()", "now()", "now()"},
		{"valuer", schema.TypeString, sql.NullString{String: "x", Valid: true}, `'x'`, `'x'`, `'x'`},
		{"null valuer", schema.TypeString, sql.NullString{}, "NULL", "NULL", "NULL"},
		{"raw JSON", schema.TypeJSON, json.RawMessage(`{"a":1}`), `'{"a":1}'`, `('{"a":1}')`, `'{"a":1}'`},
		{"text", schema.TypeText, "x", `'x'`, `('x')`, `'x'`},
		{"time", schema.TypeTimestamp, at, `'2026-01-02 03:04:05.6+07:00'`, `'2026-01-01 20:04:05'`, `'2026-01-01 20:04:05.6'`},
		{"date", schema.TypeDate, at, `'2026-01-02'`, `'2026-01-02'`, `'2026-01-02'`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			col := schema.ColumnDefinition{Name: "c", Type: c.colType, DefaultValue: c.value}
			if got := postgresLiterals.defaultValue(col); got != c.postgres {
				t.Errorf("postgres = %s, want %s", got, c.postgres)
			}
			if got := mysqlDefault(col); got != c.mysql {
				t.Errorf("mysql = %s, want %s", got, c.mysql)
			}
			if got := sqliteLiterals.defaultValue(col); got != c.sqlite {
				t.Errorf("sqlite = %s, want %s", got, c.sqlite)
			}
		})
	}
}

func TestForeignKeyWithoutReference(t *testing.T) {
	for name, g := range map[string]schema.Grammar{
		"postgres": NewPostgresGrammar(), "mysql": NewMySQLGrammar(), "sqlite": NewSQLiteGrammar(),
	} {
		t.Run(name, func(t *testing.T) {
			bp := schema.NewBlueprint("posts")
			bp.BigInteger("user_id")
			bp.Foreign("user_id").References("id")
			if _, err := g.CompileCreate(bp); err == nil || !strings.Contains(err.Error(), `"user_id"`) {
				t.Errorf("CompileCreate: err = %v, want one that names the column", err)
			}
			if _, err := g.CompileAlter(bp); err == nil {
				t.Error("CompileAlter: expected an error")
			}
		})
	}
}

func TestSmallIntegerTypes(t *testing.T) {
	small := schema.ColumnDefinition{Name: "id", Type: schema.TypeSmallInt, IsUnsigned: true, IsAutoIncrement: true, IsPrimary: true}
	tiny := small
	tiny.Type = schema.TypeTinyInt
	cases := []struct {
		grammar schema.Grammar
		col     schema.ColumnDefinition
		want    string
	}{
		{NewMySQLGrammar(), small, "SMALLINT UNSIGNED AUTO_INCREMENT"},
		{NewMySQLGrammar(), tiny, "TINYINT UNSIGNED AUTO_INCREMENT"},
		{NewPostgresGrammar(), small, "SMALLSERIAL"},
		{NewPostgresGrammar(), tiny, "SMALLSERIAL"},
		{NewSQLiteGrammar(), small, "INTEGER PRIMARY KEY AUTOINCREMENT"},
		{NewSQLiteGrammar(), tiny, "INTEGER PRIMARY KEY AUTOINCREMENT"},
		{NewMySQLGrammar(), schema.ColumnDefinition{Type: schema.TypeDecimal, Precision: 12, Scale: 2, IsUnsigned: true}, "DECIMAL(12, 2) UNSIGNED"},
		{NewMySQLGrammar(), schema.ColumnDefinition{Type: schema.TypeFloat, IsUnsigned: true}, "DOUBLE UNSIGNED"},
	}
	for _, c := range cases {
		got, err := c.grammar.CompileColumnType(c.col)
		if err != nil || got != c.want {
			t.Errorf("%T %s: got %q, %v, want %q", c.grammar, c.col.Type, got, err, c.want)
		}
	}
}

func TestMySQL_NullableTimestamp(t *testing.T) {
	bp := schema.NewBlueprint("t")
	bp.Timestamp("a").Nullable()
	bp.Timestamp("b")
	stmts, err := NewMySQLGrammar().CompileCreate(bp)
	if err != nil {
		t.Fatal(err)
	}
	if want := "CREATE TABLE `t` (`a` TIMESTAMP NULL, `b` TIMESTAMP NOT NULL)"; stmts[0] != want {
		t.Errorf("got  %s\nwant %s", stmts[0], want)
	}
}
