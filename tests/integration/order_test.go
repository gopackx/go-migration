//go:build integration

package integration_test

import (
	"bytes"
	"database/sql"
	"slices"
	"strings"
	"testing"

	"github.com/gopackx/go-migration/pkg/migrator"
	"github.com/gopackx/go-migration/pkg/schema"
)

// TestMixedNameFormats applies migrations named in both formats. They run in
// the order of their timestamps, and Rollback and Reset undo them in exactly
// the reverse order, whatever the collation of the tracking table.
func TestMixedNameFormats(t *testing.T) {
	const (
		january = "2026_01_01_000000_0001_b_second"
		march   = "20260301000000_a_first"
		april   = "2026_04_01_000000_0001_c_third"
	)
	inOrder := []string{january, march, april}
	reversed := []string{april, march, january}

	forEachBackend(t, func(t *testing.T, b backend, db *sql.DB) {
		var ran []string
		m := b.newMigrator(db, migrator.WithProgress(func(e migrator.ProgressEvent) { ran = append(ran, e.Name) }))
		for _, name := range []string{march, april, january} {
			must(t, m.Register(name, funcMigration{
				up:   func(*schema.Builder) error { return nil },
				down: noopDown,
			}), "register "+name)
		}
		for _, step := range []struct {
			name string
			run  func() error
			want []string
		}{
			{"Up", m.Up, inOrder},
			{"Rollback(0)", func() error { return m.Rollback(0) }, reversed},
			{"Up again", m.Up, inOrder},
			{"Rollback(2)", func() error { return m.Rollback(2) }, reversed[:2]},
			{"Reset", m.Reset, reversed[2:]},
		} {
			ran = nil
			must(t, step.run(), step.name)
			if !slices.Equal(ran, step.want) {
				t.Errorf("%s ran %q, want %q", step.name, ran, step.want)
			}
		}
	})
}

// TestRefreshDryRun prints both phases of a refresh and changes nothing.
func TestRefreshDryRun(t *testing.T) {
	forEachBackend(t, func(t *testing.T, b backend, db *sql.DB) {
		m := b.newMigrator(db)
		register(t, m, createUsers, createPosts)
		must(t, m.Up(), "Up")

		var out bytes.Buffer
		dry := b.newMigrator(db, migrator.WithDryRun(&out))
		register(t, dry, createUsers, createPosts)
		must(t, dry.Refresh(), "dry-run Refresh")

		drop, create := strings.Index(out.String(), "DROP TABLE"), strings.Index(out.String(), "CREATE TABLE")
		if drop < 0 || create < drop {
			t.Errorf("want the drops and then the creates, got:\n%s", out.String())
		}
		assertTracking(t, db, trackRow{createUsers, 1}, trackRow{createPosts, 1})
	})
}
