package seeder

import (
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

// A statement must not have more parameters than the database accepts, whatever
// the chunk size.
func TestCreateMany_StaysBelowTheParameterLimit(t *testing.T) {
	const columns = 70
	records := make([]map[string]any, 1000)
	for i := range records {
		records[i] = make(map[string]any, columns)
		for c := 0; c < columns; c++ {
			records[i][fmt.Sprintf("c%02d", c)] = i
		}
	}

	cases := []struct {
		name       string
		dialect    Dialect
		chunkSize  int
		statements int
	}{
		{"sqlite, default chunk", DialectSQLite, 0, 3}, // 32766/70 = 468 rows
		{"postgres, default chunk", DialectPostgres, 0, 2},
		{"postgres, one chunk", DialectPostgres, 1000, 2}, // 65535/70 = 936 rows
		{"mysql, one chunk", DialectMySQL, 1000, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			for i := 0; i < c.statements; i++ {
				mock.ExpectExec("INSERT INTO").WillReturnResult(sqlmock.NewResult(0, 0))
			}
			if err := CreateManyWithDialect(db, "wide", records, c.chunkSize, c.dialect); err != nil {
				t.Fatal(err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestCreateMany_RecordWithoutColumns(t *testing.T) {
	db, _, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := CreateMany(db, "t", []map[string]any{{}}, 0); err == nil || !strings.Contains(err.Error(), "no columns") {
		t.Errorf("err = %v, want it to say that there are no columns", err)
	}
}

type dependentSeeder struct{ deps []string }

func (dependentSeeder) Run(*sql.DB) error     { return nil }
func (s dependentSeeder) DependsOn() []string { return s.deps }

func TestResolveOrder_KeepsTheSeedersSlice(t *testing.T) {
	deps := []string{"b", "a"}
	all := map[string]Seeder{"a": dependentSeeder{}, "b": dependentSeeder{}, "c": dependentSeeder{deps: deps}}
	order, err := resolveOrder(all, []string{"c"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a", "b", "c"}; !reflect.DeepEqual(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}
	if want := []string{"b", "a"}; !reflect.DeepEqual(deps, want) {
		t.Errorf("DependsOn's slice was reordered to %v", deps)
	}
}

func TestRunner_NothingToRunIsLogged(t *testing.T) {
	log := &lineLogger{}
	r := NewRunner(NewRegistry(), nil, log)
	if err := r.RunAll(); err != nil {
		t.Fatal(err)
	}
	if err := r.RunByTag("typo"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"No seeders to run", "No seeders to run"}; !reflect.DeepEqual(log.lines, want) {
		t.Errorf("logged %q, want %q", log.lines, want)
	}
}

type lineLogger struct{ lines []string }

func (l *lineLogger) Info(msg string, args ...any) {
	l.lines = append(l.lines, fmt.Sprintf(msg, args...))
}
func (l *lineLogger) Error(msg string, args ...any) { l.Info(msg, args...) }
