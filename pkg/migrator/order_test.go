package migrator

import (
	"bytes"
	"errors"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"

	"github.com/gopackx/go-migration/pkg/schema/grammars"
)

// sortedByTimestamp returns valid migration names in the expected order. It
// computes the timestamp differently from compareMigrationNames on purpose.
func sortedByTimestamp(names []string) []string {
	sorted := slices.Clone(names)
	sort.Slice(sorted, func(i, j int) bool {
		a := strings.ReplaceAll(sorted[i], "_", "")[:14]
		b := strings.ReplaceAll(sorted[j], "_", "")[:14]
		if a != b {
			return a < b
		}
		return sorted[i] < sorted[j]
	})
	return sorted
}

// Migration names of both formats in one year, in timestamp order. A byte
// comparison puts the March one first; MySQL's ORDER BY, which sorts "_"
// before the digits, happens to give the right order here.
const (
	januaryNew  = "2026_01_01_000000_0001_b_second"
	marchLegacy = "20260301000000_a_first"
	aprilNew    = "2026_04_01_000000_0001_c_third"
)

func TestCompareMigrationNames(t *testing.T) {
	ordered := []string{
		"20251231235959_z",
		januaryNew,
		"2026_01_01_000000_0002_a", // same second: by name
		"20260101000001_a",
		"2026_02_28_000000_9999_z",
		marchLegacy,
		"20260301000000_b",
		aprilNew,
	}
	for i, a := range ordered {
		for j, b := range ordered {
			got := compareMigrationNames(a, b)
			if (i < j && got >= 0) || (i > j && got <= 0) || (i == j && got != 0) {
				t.Errorf("compareMigrationNames(%q, %q) = %d", a, b, got)
			}
		}
	}
}

// Rollback must undo migrations in the reverse of the order Up applies them,
// whatever order the database returns the tracking rows in.
func TestMixedNameFormats_RollbackReversesUp(t *testing.T) {
	names := []string{marchLegacy, aprilNew, januaryNew}
	want := []string{januaryNew, marchLegacy, aprilNew}

	newMigrator := func(t *testing.T) (*Migrator, sqlmock.Sqlmock, *[]string) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		var ran []string
		m := New(db, WithGrammar(grammars.NewMySQLGrammar()), WithoutLock(),
			WithProgress(func(e ProgressEvent) { ran = append(ran, e.Name) }))
		for _, name := range names {
			if err := m.Register(name, &noopMigration{}); err != nil {
				t.Fatal(err)
			}
		}
		mock.ExpectExec("CREATE TABLE IF NOT EXISTS").WillReturnResult(sqlmock.NewResult(0, 0))
		return m, mock, &ran
	}
	records := func(order ...string) *sqlmock.Rows {
		rows := sqlmock.NewRows([]string{"migration", "batch", "created_at"})
		for _, name := range order {
			rows.AddRow(name, 1, time.Now())
		}
		return rows
	}
	lastBatch := func() *sqlmock.Rows { return sqlmock.NewRows([]string{"max"}).AddRow(1) }

	t.Run("Up", func(t *testing.T) {
		m, mock, ran := newMigrator(t)
		mock.ExpectQuery("SELECT migration").WillReturnRows(records())
		mock.ExpectQuery("SELECT COALESCE").WillReturnRows(sqlmock.NewRows([]string{"max"}).AddRow(0))
		for _, name := range want {
			mock.ExpectBegin()
			mock.ExpectExec("INSERT INTO").WithArgs(name, 1).WillReturnResult(sqlmock.NewResult(1, 1))
			mock.ExpectCommit()
		}
		if err := m.Up(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(*ran, want) {
			t.Errorf("Up ran %q, want %q", *ran, want)
		}
	})

	reversed := slices.Clone(want)
	slices.Reverse(reversed)

	// Two orders a database may return: by bytes, and with "_" first.
	for collation, order := range map[string][]string{
		"bytes":            {marchLegacy, januaryNew, aprilNew},
		"underscore first": {januaryNew, aprilNew, marchLegacy},
	} {
		for op, run := range map[string]func(m *Migrator) error{
			"Rollback(0)": func(m *Migrator) error { return m.Rollback(0) },
			"Rollback(3)": func(m *Migrator) error { return m.Rollback(3) },
			"Reset":       (*Migrator).Reset,
		} {
			t.Run(op+"/"+collation, func(t *testing.T) {
				m, mock, ran := newMigrator(t)
				if op == "Rollback(0)" {
					mock.ExpectQuery("SELECT COALESCE").WillReturnRows(lastBatch())
				}
				mock.ExpectQuery("SELECT migration").WillReturnRows(records(order...))
				for _, name := range reversed {
					mock.ExpectBegin()
					mock.ExpectExec("DELETE FROM").WithArgs(name).WillReturnResult(sqlmock.NewResult(0, 1))
					mock.ExpectCommit()
				}
				if err := run(m); err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(*ran, reversed) {
					t.Errorf("ran %q, want %q", *ran, reversed)
				}
			})
		}
	}
}

// A real refresh removes every tracking row before it migrates up again, so a
// dry run must print the up phase of the migrations that are applied now.
func TestRefresh_DryRun_PrintsBothPhases(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const name = "20240101000000_create_users"
	var out bytes.Buffer
	m := New(db, WithGrammar(grammars.NewPostgresGrammar()), WithoutLock(), WithDryRun(&out))
	if err := m.Register(name, &createTableMigration{}); err != nil {
		t.Fatal(err)
	}
	expectTrackingTableExists(mock, true)
	mock.ExpectQuery("SELECT migration").WillReturnRows(
		sqlmock.NewRows([]string{"migration", "batch", "created_at"}).AddRow(name, 1, time.Now()))

	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	drop := strings.Index(out.String(), `DROP TABLE "users"`)
	create := strings.Index(out.String(), `CREATE TABLE "users"`)
	if drop < 0 || create < drop {
		t.Errorf("want DROP TABLE and then CREATE TABLE, got:\n%s", out.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// An after hook cannot undo a committed migration, so its error does not fail
// the operation, but it must not disappear either.
func TestAfterHookError_IsLogged(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	log := &recordingLogger{}
	m := New(db, WithGrammar(grammars.NewPostgresGrammar()), WithoutLock(), WithLogger(log))
	const name = "20240101000000_create_users"
	if err := m.Register(name, &noopMigration{}); err != nil {
		t.Fatal(err)
	}
	m.AfterMigrate(func(string, string, time.Duration) error { return errors.New("notify failed") })

	mock.ExpectExec("CREATE TABLE IF NOT EXISTS").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT migration").WillReturnRows(sqlmock.NewRows([]string{"migration", "batch", "created_at"}))
	mock.ExpectQuery("SELECT COALESCE").WillReturnRows(sqlmock.NewRows([]string{"max"}).AddRow(0))
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO").WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	if err := m.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	if len(log.errors) != 1 || !strings.Contains(log.errors[0], name) || !strings.Contains(log.errors[0], "notify failed") {
		t.Errorf("logged errors = %q", log.errors)
	}
}

func TestExtractPosition(t *testing.T) {
	for msg, want := range map[string]string{
		`pq: type "nope" does not exist at column 20 (42704)`:     "at column 20",
		`pq: syntax error at or near "x" at position 2:5 (42601)`: "at position 2:5",
		`ERROR: syntax error at character 42`:                     "at character 42",
		`pq: relation "users" already exists (42P07)`:             "",
	} {
		if got := extractPosition(errors.New(msg)); got != want {
			t.Errorf("extractPosition(%q) = %q, want %q", msg, got, want)
		}
	}
	if got := extractPosition(nil); got != "" {
		t.Errorf("extractPosition(nil) = %q", got)
	}
}
