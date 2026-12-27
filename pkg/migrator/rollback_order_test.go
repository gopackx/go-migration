package migrator

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gopackx/go-migration/pkg/schema"
	"github.com/gopackx/go-migration/pkg/schema/grammars"
)

// lateMerge are the tracking rows after "b", which has an older timestamp than
// "c", was merged and applied later. They are in the order of the query.
func lateMerge() []MigrationRecord {
	now := time.Now()
	return []MigrationRecord{
		{Name: "20260101000000_a", Batch: 1, CreatedAt: now},
		{Name: "20260102000000_b", Batch: 2, CreatedAt: now},
		{Name: "20260103000000_c", Batch: 1, CreatedAt: now},
	}
}

func TestRollbackOrder_LateMigration(t *testing.T) {
	cases := []struct {
		name string
		run  func(m *Migrator) error
		want []string
	}{
		{"Rollback(1)", func(m *Migrator) error { return m.Rollback(1) }, []string{"20260102000000_b"}},
		{"Rollback(2)", func(m *Migrator) error { return m.Rollback(2) }, []string{"20260102000000_b", "20260103000000_c"}},
		{"Reset", (*Migrator).Reset, []string{"20260102000000_b", "20260103000000_c", "20260101000000_a"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, db, mock := newTestMigrator(t)
			defer db.Close()
			var downs []string
			for _, rec := range lateMerge() {
				if err := m.Register(rec.Name, &trackingMigration{name: rec.Name, downCalls: &downs}); err != nil {
					t.Fatal(err)
				}
			}
			expectEnsureTable(mock)
			expectGetApplied(mock, lateMerge())
			for _, name := range c.want {
				expectMigrationTxRemove(mock, name)
			}
			if err := c.run(m); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(downs, c.want) {
				t.Errorf("rolled back %v, want %v", downs, c.want)
			}
		})
	}
}

// A migration that is not registered must stop a rollback before anything has
// been rolled back.
func TestReset_UnregisteredMigrationChangesNothing(t *testing.T) {
	m, db, mock := newTestMigrator(t)
	defer db.Close()
	var downs []string
	for _, name := range []string{"20260102000000_b", "20260103000000_c"} {
		if err := m.Register(name, &trackingMigration{name: name, downCalls: &downs}); err != nil {
			t.Fatal(err)
		}
	}
	expectEnsureTable(mock)
	expectGetApplied(mock, lateMerge())

	err := m.Reset()
	if !errors.Is(err, ErrMigrationNotFound) || !strings.Contains(err.Error(), "20260101000000_a") {
		t.Errorf("err = %v, want ErrMigrationNotFound for 20260101000000_a", err)
	}
	if len(downs) != 0 {
		t.Errorf("rolled back %v before the error", downs)
	}
}

func TestRollback_NegativeSteps(t *testing.T) {
	m, db, _ := newTestMigrator(t)
	defer db.Close()
	if err := m.Rollback(-1); err == nil || !strings.Contains(err.Error(), "-1") {
		t.Errorf("err = %v, want one that names the value", err)
	}
}

type panickingMigration struct{ noopMigration }

func (panickingMigration) Up(*schema.Builder) error { panic("boom") }

func TestUp_PanicEndsTheTransaction(t *testing.T) {
	m, db, mock := newTestMigrator(t)
	defer db.Close()
	if err := m.Register("20260101000000_a", &panickingMigration{}); err != nil {
		t.Fatal(err)
	}
	expectEnsureTable(mock)
	expectGetApplied(mock, nil)
	expectMaxBatch(mock, 0)
	mock.ExpectBegin()
	mock.ExpectRollback()

	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic was swallowed")
			}
		}()
		_ = m.Up()
	}()
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

func TestDryRun_SkipsHooks(t *testing.T) {
	db, mock := newMockDB(t)
	defer db.Close()
	m := New(db, WithGrammar(&mockGrammar{}), WithDryRun(nil)) // nil must not panic
	if err := m.Register("20260101000000_a", &noopMigration{}); err != nil {
		t.Fatal(err)
	}
	m.BeforeMigrate(func(string, string) error { return errors.New("before hook ran") })
	m.AfterMigrate(func(string, string, time.Duration) error { t.Error("after hook ran"); return nil })
	expectMockHasTable(mock, true)
	expectGetApplied(mock, nil)
	expectMaxBatch(mock, 0)
	if err := m.Up(); err != nil {
		t.Error(err)
	}
}

func TestFreshDryRun_PrintsQualifiedTrackingTable(t *testing.T) {
	db, mock := newMockDB(t)
	defer db.Close()
	var out bytes.Buffer
	m := New(db, WithGrammar(grammars.NewSQLiteGrammar()), WithTableName("app.migrations"), WithDryRun(&out))
	mock.ExpectQuery("type='table'").WillReturnRows(mock.NewRows([]string{"name"}).AddRow("users"))
	mock.ExpectQuery("type='view'").WillReturnRows(mock.NewRows([]string{"name"}).AddRow("active"))
	if err := m.Fresh(); err != nil {
		t.Fatal(err)
	}
	want := `-- Fresh: drop all tables
DROP VIEW IF EXISTS "active";
PRAGMA foreign_keys = OFF;
DROP TABLE IF EXISTS "users";
DROP TABLE IF EXISTS "app"."migrations";
`
	if out.String() != want {
		t.Errorf("got\n%s\nwant\n%s", out.String(), want)
	}
}
