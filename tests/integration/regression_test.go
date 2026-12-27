//go:build integration

package integration_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/gopackx/go-migration/pkg/migrator"
	"github.com/gopackx/go-migration/pkg/schema"
	"github.com/gopackx/go-migration/pkg/seeder"
)

// createTableMigration creates a table with an id and, when parent is set, a
// foreign key to that table.
func createTableMigration(table, parent string) migrator.Migration {
	return funcMigration{
		up: func(s *schema.Builder) error {
			return s.Create(table, func(bp *schema.Blueprint) {
				bp.ID()
				if parent != "" {
					bp.BigInteger("parent_id").Unsigned().Nullable()
					bp.Foreign("parent_id").References("id").On(parent)
				}
			})
		},
		down: func(s *schema.Builder) error { return s.Drop(table) },
	}
}

// TestRollbackFollowsTheBatches rolls back a migration that was merged late: it
// has an older timestamp than its parent, which an earlier batch applied.
func TestRollbackFollowsTheBatches(t *testing.T) {
	const parent, child = "20260103000000_create_parents", "20260102000000_create_children"
	forEachBackend(t, func(t *testing.T, b backend, db *sql.DB) {
		setup := func(t *testing.T) *migrator.Migrator {
			t.Helper()
			first := b.newMigrator(db)
			must(t, first.Register(parent, createTableMigration("parents", "")), "register parent")
			must(t, first.Up(), "Up (batch 1)")
			m := b.newMigrator(db)
			must(t, m.Register(parent, createTableMigration("parents", "")), "register parent")
			must(t, m.Register(child, createTableMigration("children", "parents")), "register child")
			must(t, m.Up(), "Up (batch 2)")
			return m
		}

		m := setup(t)
		must(t, m.Rollback(1), "Rollback(1)")
		if tableExists(t, b, db, "children") || !tableExists(t, b, db, "parents") {
			t.Error("Rollback(1) must undo the migration of the last batch, create_children")
		}
		must(t, m.Reset(), "Reset")

		m = setup(t)
		must(t, m.Reset(), "Reset with both applied")
		assertTracking(t, db)
	})
}

// TestAlterReusesColumnName adds a column with the name of one that the same
// Alter drops or renames, and replaces a primary key.
func TestAlterReusesColumnName(t *testing.T) {
	forEachBackend(t, func(t *testing.T, b backend, db *sql.DB) {
		must(t, migrateOne(t, b, db, "20260101000000_create", func(s *schema.Builder) error {
			return s.Create("items", func(bp *schema.Blueprint) {
				bp.ID()
				bp.String("status", 20).Nullable()
				bp.String("name", 20).Nullable()
			})
		}), "create")
		must(t, migrateOne(t, b, db, "20260102000000_alter", func(s *schema.Builder) error {
			return s.Alter("items", func(bp *schema.Blueprint) {
				bp.DropColumn("status")
				bp.Integer("status").Nullable()
				bp.RenameColumn("name", "old_name")
				bp.Text("name").Nullable()
			})
		}), "alter")
		assertColumns(t, b, db, "items", "id", "old_name", "status", "name")

		if b.name == "sqlite" {
			return // SQLite cannot change a primary key
		}
		must(t, migrateOne(t, b, db, "20260103000000_create", func(s *schema.Builder) error {
			if err := s.Create("tokens", func(bp *schema.Blueprint) {
				bp.UUID("uid").Primary()
				bp.String("name", 20).Nullable()
			}); err != nil {
				return err
			}
			return s.Alter("tokens", func(bp *schema.Blueprint) {
				bp.DropColumn("uid")
				bp.ID()
			})
		}), "replace the primary key")
		mustExec(t, b, db, "INSERT INTO tokens (name) VALUES ('a')")
	})
}

type status string

// TestDefaultValues reads back defaults of every kind of Go value, on the
// column types that need special treatment.
func TestDefaultValues(t *testing.T) {
	forEachBackend(t, func(t *testing.T, b backend, db *sql.DB) {
		must(t, migrateOne(t, b, db, "20260101000000_create", func(s *schema.Builder) error {
			return s.Create("defaults", func(bp *schema.Blueprint) {
				bp.SmallInt("id").AutoIncrement().Primary()
				bp.String("status", 20).Default(status("active"))
				bp.Text("body").Default(`it's a \ test`)
				bp.JSON("meta").Default("{}")
				bp.Date("day").Default(time.Date(2026, 1, 2, 23, 0, 0, 0, time.UTC))
				bp.Timestamp("at").Default(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
				bp.Timestamp("deleted_at").Nullable()
				bp.Integer("n").Nullable()
			})
		}), "create")
		mustExec(t, b, db, "INSERT INTO defaults (n) VALUES (1)")
		mustExec(t, b, db, "INSERT INTO defaults (n) VALUES (2)")

		var id int
		var st, body, meta, day, at string
		var deleted sql.NullString
		must(t, db.QueryRow("SELECT id, status, body, meta, day, at, deleted_at FROM defaults WHERE n = 2").
			Scan(&id, &st, &body, &meta, &day, &at, &deleted), "select")
		got := []any{id, st, body, meta, day[:10], strings.Replace(at[:19], "T", " ", 1), deleted.Valid}
		want := []any{2, "active", `it's a \ test`, "{}", "2026-01-02", "2026-01-02 03:04:05", false}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got  %v\nwant %v", got, want)
		}
	})
}

// TestFreshDropsViews runs Fresh twice with a migration that creates a view.
func TestFreshDropsViews(t *testing.T) {
	forEachBackend(t, func(t *testing.T, b backend, db *sql.DB) {
		m := b.newMigrator(db)
		must(t, m.Register("20260101000000_create_users", createUsersMigration()), "register")
		// The table name looks like one of SQLite's own ("sqlite_...").
		must(t, m.Register("20260102000000_create_stats", createTableMigration("sqlitestats", "")), "register")
		must(t, m.Register("20260103000000_create_view", funcMigration{
			up: func(s *schema.Builder) error {
				return s.RawExec("CREATE VIEW user_emails AS SELECT email FROM users")
			},
			down: noopDown,
		}), "register")
		must(t, m.Up(), "Up")
		must(t, m.Fresh(), "Fresh")
		must(t, m.Fresh(), "second Fresh")
	})
}

// TestPanicReleasesConnection checks that a panicking migration leaves neither
// its connection in use nor its table behind.
func TestPanicReleasesConnection(t *testing.T) {
	forEachBackend(t, func(t *testing.T, b backend, db *sql.DB) {
		func() {
			defer func() { _ = recover() }()
			_ = migrateOne(t, b, db, "20260101000000_panic", func(s *schema.Builder) error {
				if err := s.Create("half", func(bp *schema.Blueprint) { bp.ID() }); err != nil {
					return err
				}
				panic("boom")
			})
			t.Error("the panic was swallowed")
		}()
		if n := db.Stats().InUse; n != 0 {
			t.Errorf("%d connections still in use", n)
		}
		if b.transactionalDDL && tableExists(t, b, db, "half") {
			t.Error("the table of the panicking migration was not rolled back")
		}
	})
}

// TestCreateManyWideTable inserts more values than fit in one statement.
func TestCreateManyWideTable(t *testing.T) {
	const columns, rows = 70, 1000
	forEachBackend(t, func(t *testing.T, b backend, db *sql.DB) {
		must(t, migrateOne(t, b, db, "20260101000000_create", func(s *schema.Builder) error {
			return s.Create("wide", func(bp *schema.Blueprint) {
				for i := 0; i < columns; i++ {
					bp.Integer(fmt.Sprintf("c%d", i))
				}
			})
		}), "create")
		records := make([]map[string]any, rows)
		for r := range records {
			records[r] = make(map[string]any, columns)
			for i := 0; i < columns; i++ {
				records[r][fmt.Sprintf("c%d", i)] = r
			}
		}
		must(t, seeder.CreateManyWithDialect(db, "wide", records, rows, b.dialect), "CreateMany")
		if n := rowCount(t, db, "wide"); n != rows {
			t.Errorf("%d rows, want %d", n, rows)
		}
	})
}

// mysqlDB opens the MySQL test server with a changed configuration.
func mysqlDB(t *testing.T, change func(*mysql.Config)) *sql.DB {
	t.Helper()
	dsn := os.Getenv(envMySQLDSN)
	if dsn == "" {
		t.Skipf("%s not set", envMySQLDSN)
	}
	cfg, err := mysql.ParseDSN(dsn)
	must(t, err, "parse DSN")
	change(cfg)
	db, err := sql.Open("mysql", cfg.FormatDSN())
	must(t, err, "open")
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// TestMySQLLongDatabaseName takes the migration lock in a database whose name
// makes the lock name longer than the 64 characters MySQL allows.
func TestMySQLLongDatabaseName(t *testing.T) {
	const name = "gomigrate_a_database_with_a_name_of_more_than_forty_characters"
	admin := mysqlDB(t, func(*mysql.Config) {})
	_, err := admin.Exec("CREATE DATABASE IF NOT EXISTS " + name)
	must(t, err, "create database")
	t.Cleanup(func() { _, _ = admin.Exec("DROP DATABASE " + name) })

	b := backends()[2]
	db := mysqlDB(t, func(c *mysql.Config) { c.DBName = name })
	peer := b.newMigrator(mysqlDB(t, func(c *mysql.Config) { c.DBName = name }), migrator.WithLockTimeout(0))

	release, err := b.newMigrator(db).Lock(context.Background())
	must(t, err, "Lock")
	if err := peer.Up(); err == nil {
		t.Error("a second process got the lock while it was held")
	}
	must(t, release(), "release")
	must(t, peer.Up(), "Up after the release")
}

// TestMySQLImplicitTimestampDefaults uses the setting that is the default
// before MySQL 8.0 and MariaDB 10.10, with which a TIMESTAMP column is NOT NULL
// unless it says otherwise.
func TestMySQLImplicitTimestampDefaults(t *testing.T) {
	b := backends()[2]
	b.open(t) // wipes the database
	db := mysqlDB(t, func(c *mysql.Config) {
		c.Params = map[string]string{"explicit_defaults_for_timestamp": "0"}
	})
	must(t, migrateOne(t, b, db, "20260101000000_create", func(s *schema.Builder) error {
		return s.Create("posts", func(bp *schema.Blueprint) { bp.ID(); bp.Integer("n"); bp.SoftDeletes() })
	}), "create")
	mustExec(t, b, db, "INSERT INTO posts (n) VALUES (1)")
	var deleted sql.NullTime
	must(t, db.QueryRow("SELECT deleted_at FROM posts").Scan(&deleted), "select")
	if deleted.Valid {
		t.Errorf("deleted_at of a new row = %v, want NULL", deleted.Time)
	}
}
