//go:build integration

package integration_test

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/gopackx/go-migration/pkg/migrator"
	"github.com/gopackx/go-migration/pkg/schema"
)

// migrateOne runs up as a migration of its own, in a transaction where the
// database supports that, and returns the error of Up.
func migrateOne(t *testing.T, b backend, db *sql.DB, name string, up func(s *schema.Builder) error) error {
	t.Helper()
	m := b.newMigrator(db)
	must(t, m.Register(name, funcMigration{up: up, down: noopDown}), "register "+name)
	return m.Up()
}

const (
	stepOne   = "20240301000001_step_one"
	stepTwo   = "20240301000002_step_two"
	stepThree = "20240301000003_step_three"
)

// TestFulltextIndexSeveralColumns: one index covers all the columns, in Create
// as well as in Alter, and can be dropped by its name.
func TestFulltextIndexSeveralColumns(t *testing.T) {
	forEachBackend(t, func(t *testing.T, b backend, db *sql.DB) {
		if b.name == "sqlite" {
			t.Skip("SQLite has no fulltext indexes")
		}
		must(t, migrateOne(t, b, db, stepOne, func(s *schema.Builder) error {
			if err := s.Create("articles", func(t *schema.Blueprint) {
				t.ID()
				t.String("title", 200)
				t.Text("body").Nullable()
				t.FulltextIndex("title", "body")
			}); err != nil {
				return err
			}
			return s.Alter("articles", func(t *schema.Blueprint) {
				t.FulltextIndex("body", "title").Named("ft_reversed")
			})
		}), "Up")
		for _, name := range []string{"ft_articles_title_body", "ft_reversed"} {
			if !indexExists(t, b, db, "articles", name) {
				t.Errorf("index %s missing", name)
			}
		}

		must(t, migrateOne(t, b, db, stepTwo, func(s *schema.Builder) error {
			return s.Alter("articles", func(t *schema.Blueprint) { t.DropIndex("ft_articles_title_body") })
		}), "drop index")
		if indexExists(t, b, db, "articles", "ft_articles_title_body") {
			t.Error("index still exists after DropIndex")
		}
	})
}

// TestBackslashLiterals: defaults and enum values are stored as written.
func TestBackslashLiterals(t *testing.T) {
	values := []string{`App\User`, `C:\temp\new`, `ends with \`, `a\'b`, `100\%`, `it's`}
	forEachBackend(t, func(t *testing.T, b backend, db *sql.DB) {
		must(t, migrateOne(t, b, db, stepOne, func(s *schema.Builder) error {
			return s.Create("literals", func(t *schema.Blueprint) {
				t.Integer("id")
				for i, v := range values {
					t.String(fmt.Sprintf("d%d", i), 50).Default(v)
				}
				t.Enum("kind", values).Default(values[0])
			})
		}), "Up")

		mustExec(t, b, db, "INSERT INTO literals (id) VALUES (0)")
		for i, want := range values {
			var got string
			must(t, db.QueryRow(fmt.Sprintf("SELECT d%d FROM literals WHERE id = 0", i)).Scan(&got), "select default")
			if got != want {
				t.Errorf("default %q stored as %q", want, got)
			}
			mustExec(t, b, db, "INSERT INTO literals (id, kind) VALUES (?, ?)", i+1, want)
			must(t, db.QueryRow(fmt.Sprintf("SELECT kind FROM literals WHERE id = %d", i+1)).Scan(&got), "select enum")
			if got != want {
				t.Errorf("enum value %q stored as %q", want, got)
			}
		}
	})
}

// TestUniqueIndexCreateAndDrop: a UniqueIndex declared in Create is enforced,
// can be referenced by a foreign key of the same table, and can be dropped with
// DropIndex.
func TestUniqueIndexCreateAndDrop(t *testing.T) {
	forEachBackend(t, func(t *testing.T, b backend, db *sql.DB) {
		must(t, migrateOne(t, b, db, stepOne, func(s *schema.Builder) error {
			if err := s.Create("nodes", func(t *schema.Blueprint) {
				t.String("code", 20)
				t.String("parent_code", 20).Nullable()
				t.UniqueIndex("code")
				t.Foreign("parent_code").References("code").On("nodes")
			}); err != nil {
				return err
			}
			return s.Create("codes", func(t *schema.Blueprint) {
				t.String("code", 20)
				t.UniqueIndex("code")
			})
		}), "Up")

		mustExec(t, b, db, "INSERT INTO nodes (code) VALUES ('a')")
		mustExec(t, b, db, "INSERT INTO nodes (code, parent_code) VALUES ('b', 'a')")
		if _, err := db.Exec("INSERT INTO nodes (code, parent_code) VALUES ('c', 'nope')"); err == nil {
			t.Error("foreign key to the unique index is not enforced")
		}

		mustExec(t, b, db, "INSERT INTO codes (code) VALUES ('a')")
		if _, err := db.Exec("INSERT INTO codes (code) VALUES ('a')"); err == nil {
			t.Error("unique index is not enforced")
		}
		must(t, migrateOne(t, b, db, stepTwo, func(s *schema.Builder) error {
			return s.Alter("codes", func(t *schema.Blueprint) { t.DropIndex("uniq_codes_code") })
		}), "drop unique index")
		mustExec(t, b, db, "INSERT INTO codes (code) VALUES ('a')")
	})
}

// TestAlterAddPrimaryKey: Primary() works in Alter where the database can add a
// primary key; SQLite cannot, and refuses it without changing the table.
func TestAlterAddPrimaryKey(t *testing.T) {
	forEachBackend(t, func(t *testing.T, b backend, db *sql.DB) {
		must(t, migrateOne(t, b, db, stepOne, func(s *schema.Builder) error {
			for _, table := range []string{"auto", "swap"} {
				if err := s.Create(table, func(t *schema.Blueprint) {
					t.Integer("old_id").Primary()
					t.String("name", 20).Nullable()
				}); err != nil {
					return err
				}
			}
			return s.Create("keyless", func(t *schema.Blueprint) { t.String("name", 20) })
		}), "create")
		mustExec(t, b, db, "INSERT INTO keyless (name) VALUES ('x')")
		mustExec(t, b, db, "INSERT INTO keyless (name) VALUES ('y')")

		err := migrateOne(t, b, db, stepTwo, func(s *schema.Builder) error {
			if err := s.Alter("keyless", func(t *schema.Blueprint) {
				t.String("extra", 10).Nullable()
				t.ID()
			}); err != nil {
				return err
			}
			return s.Alter("swap", func(t *schema.Blueprint) {
				t.DropColumn("old_id")
				t.Integer("a").Primary()
				t.Integer("b").Primary()
			})
		})
		if b.name == "sqlite" {
			if err == nil || !strings.Contains(err.Error(), "cannot add a primary key") {
				t.Fatalf("got %v, want an error about the primary key", err)
			}
			assertColumns(t, b, db, "keyless", "name")
			return
		}
		must(t, err, "alter")

		// The existing rows got a number and new ones get the next.
		mustExec(t, b, db, "INSERT INTO keyless (name) VALUES ('z')")
		var ids int
		must(t, db.QueryRow("SELECT COUNT(DISTINCT id) FROM keyless").Scan(&ids), "count ids")
		if ids != 3 {
			t.Errorf("distinct ids = %d, want 3", ids)
		}
		if _, err := db.Exec("INSERT INTO keyless (id, name) SELECT MIN(id), 'dup' FROM keyless"); err == nil {
			t.Error("duplicate id accepted: no primary key")
		}

		assertColumns(t, b, db, "swap", "a", "b", "name")
		mustExec(t, b, db, "INSERT INTO swap (a, b) VALUES (1, 1)")
		mustExec(t, b, db, "INSERT INTO swap (a, b) VALUES (1, 2)")
		if _, err := db.Exec("INSERT INTO swap (a, b) VALUES (1, 2)"); err == nil {
			t.Error("duplicate (a, b) accepted: no composite primary key")
		}
	})
}

// TestAlterForeignKeyAndUnique: a column with a foreign key, or a Unique one,
// can be added in an Alter on every database. A foreign key on a column that
// already exists, and dropping one, is refused on SQLite and nothing changes.
func TestAlterForeignKeyAndUnique(t *testing.T) {
	forEachBackend(t, func(t *testing.T, b backend, db *sql.DB) {
		must(t, migrateOne(t, b, db, stepOne, func(s *schema.Builder) error {
			if err := s.Create("depts", func(t *schema.Blueprint) { t.ID() }); err != nil {
				return err
			}
			return s.Create("staff", func(t *schema.Blueprint) {
				t.ID()
				t.BigInteger("boss_id").Unsigned().Nullable()
			})
		}), "create")
		mustExec(t, b, db, "INSERT INTO staff (boss_id) VALUES (NULL)")

		must(t, migrateOne(t, b, db, stepTwo, func(s *schema.Builder) error {
			return s.Alter("staff", func(t *schema.Blueprint) {
				t.String("badge", 20).Nullable().Unique()
				t.BigInteger("dept_id").Unsigned().Nullable()
				t.Foreign("dept_id").References("id").On("depts").OnDeleteAction("CASCADE")
			})
		}), "alter")

		mustExec(t, b, db, "INSERT INTO depts (id) VALUES (7)")
		mustExec(t, b, db, "INSERT INTO staff (dept_id, badge) VALUES (7, 'b1')")
		if _, err := db.Exec("INSERT INTO staff (badge) VALUES ('b1')"); err == nil {
			t.Error("Unique() column accepted a duplicate")
		}
		if _, err := db.Exec("INSERT INTO staff (dept_id) VALUES (8)"); err == nil {
			t.Error("foreign key is not enforced")
		}
		mustExec(t, b, db, "DELETE FROM depts WHERE id = 7")
		if n := rowCount(t, db, "staff"); n != 1 {
			t.Errorf("staff rows after deleting the dept = %d, want 1 (ON DELETE CASCADE)", n)
		}

		err := migrateOne(t, b, db, stepThree, func(s *schema.Builder) error {
			return s.Alter("staff", func(t *schema.Blueprint) {
				t.String("note", 20).Nullable()
				t.Foreign("boss_id").References("id").On("staff")
			})
		})
		if b.name != "sqlite" {
			must(t, err, "foreign key on an existing column")
			return
		}
		if err == nil || !strings.Contains(err.Error(), `existing column "boss_id"`) {
			t.Errorf("foreign key on an existing column: got %v", err)
		}
		if hasColumn(t, b, db, "staff", "note") {
			t.Error("the refused Alter was partly applied")
		}
		err = migrateOne(t, b, db, stepThree, func(s *schema.Builder) error {
			return s.Alter("staff", func(t *schema.Blueprint) { t.DropForeign("fk_staff_dept_id") })
		})
		if err == nil || !strings.Contains(err.Error(), "cannot drop a foreign key") {
			t.Errorf("DropForeign: got %v", err)
		}
		// Undoing the Alter: a column added with its foreign key can be dropped
		// as is, a Unique one after its index.
		must(t, migrateOne(t, b, db, stepThree, func(s *schema.Builder) error {
			return s.Alter("staff", func(t *schema.Blueprint) {
				t.DropColumn("dept_id")
				t.DropIndex("uniq_staff_badge")
				t.DropColumn("badge")
			})
		}), "drop the columns again")
		assertColumns(t, b, db, "staff", "id", "boss_id")
	})
}

// TestPostgresErrorPosition: MigrationError has the position PostgreSQL gives.
func TestPostgresErrorPosition(t *testing.T) {
	forEachBackend(t, func(t *testing.T, b backend, db *sql.DB) {
		if b.name != "postgres" {
			t.Skip("PostgreSQL only")
		}
		for query, want := range map[string]string{
			"CREATE TABLE x (a nope)":       "at column 19",
			"CREATE TABLE x (\n  a nope\n)": "at position 2:5",
		} {
			err := migrateOne(t, b, db, stepOne, func(s *schema.Builder) error { return s.RawExec(query) })
			var migErr *migrator.MigrationError
			if !errors.As(err, &migErr) {
				t.Fatalf("got %v, want a MigrationError", err)
			}
			if migErr.Position != want {
				t.Errorf("%q: Position = %q, want %q (cause: %v)", query, migErr.Position, want, migErr.Cause)
			}
		}
	})
}

// openWithSearchPath opens the PostgreSQL test database with searchPath as the
// search_path of every connection.
func openWithSearchPath(t *testing.T, searchPath string) *sql.DB {
	t.Helper()
	dsn := os.Getenv(envPostgresDSN)
	if u, err := url.Parse(dsn); err == nil && u.Scheme != "" {
		query := u.Query()
		query.Set("search_path", searchPath)
		u.RawQuery = query.Encode()
		dsn = u.String()
	} else {
		dsn += " search_path=" + searchPath
	}
	db, err := sql.Open("postgres", dsn)
	must(t, err, "open with search_path")
	t.Cleanup(func() { _ = db.Close() })
	must(t, db.Ping(), "ping with search_path")
	return db
}

// TestPostgresSearchPath: with a search_path, tables are created, looked up and
// dropped in the schema it names, and Fresh leaves the other schemas alone.
func TestPostgresSearchPath(t *testing.T) {
	forEachBackend(t, func(t *testing.T, b backend, db *sql.DB) {
		if b.name != "postgres" {
			t.Skip("PostgreSQL only")
		}
		const tenant = "Gomig tenant"
		quoted := b.grammar.QuoteIdentifier(tenant)
		drop := "DROP SCHEMA IF EXISTS " + quoted + " CASCADE"
		mustExec(t, b, db, drop)
		mustExec(t, b, db, "CREATE SCHEMA "+quoted)
		t.Cleanup(func() { _, _ = db.Exec(drop) })
		mustExec(t, b, db, "CREATE TABLE keep_me (id INTEGER)")

		tenantDB := openWithSearchPath(t, `"Gomig tenant"`)
		m := b.newMigrator(tenantDB)
		register(t, m, createUsers, addBio) // addBio checks HasColumn itself
		must(t, m.Up(), "Up")
		if !tableExistsIn(t, b, db, tenant, "users") || tableExistsIn(t, b, db, "public", "users") {
			t.Fatal("users was not created in the tenant schema only")
		}

		// The dry run needs to find the tracking table.
		var out bytes.Buffer
		dry := b.newMigrator(tenantDB, migrator.WithDryRun(&out))
		register(t, dry, createUsers, addBio, createPosts)
		must(t, dry.Up(), "dry-run Up")
		if got := out.String(); !strings.Contains(got, createPosts) || strings.Contains(got, createUsers) {
			t.Errorf("dry run should show only %s, got:\n%s", createPosts, got)
		}

		mustExec(t, b, tenantDB, "CREATE TABLE leftover (id INTEGER)")
		must(t, m.Fresh(), "Fresh")
		if tableExistsIn(t, b, db, tenant, "leftover") {
			t.Error("Fresh did not clear the tenant schema")
		}
		if !tableExistsIn(t, b, db, tenant, "users") {
			t.Error("Fresh did not migrate the tenant schema again")
		}
		if !tableExistsIn(t, b, db, "public", "keep_me") {
			t.Error("Fresh dropped a table of the public schema")
		}

		// With no usable schema, Fresh fails and drops nothing.
		if err := b.newMigrator(openWithSearchPath(t, "gomig_missing")).Fresh(); err == nil {
			t.Error("Fresh succeeded without a current schema")
		}
		if !tableExistsIn(t, b, db, "public", "keep_me") {
			t.Error("Fresh without a current schema dropped the public schema")
		}
	})
}
