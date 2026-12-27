package app

import (
	"bytes"
	"testing"
	"time"

	"github.com/gopackx/go-migration/pkg/migrator"
)

func TestMigrationReport(t *testing.T) {
	up := migrator.ProgressEvent{Name: "20260101000000_a", Direction: "up", Duration: 12 * time.Millisecond}
	down := migrator.ProgressEvent{Name: "20260101000000_a", Direction: "down", Duration: 3 * time.Millisecond}
	cases := []struct {
		name   string
		cmd    string
		dryRun bool
		events []migrator.ProgressEvent
		want   string
	}{
		{"migrate", "migrate", false, []migrator.ProgressEvent{up}, "Migrated:    20260101000000_a (12ms)\n"},
		{"refresh", "migrate:refresh", false, []migrator.ProgressEvent{down, up},
			"Rolled back: 20260101000000_a (3ms)\nMigrated:    20260101000000_a (12ms)\n"},
		{"nothing to migrate", "migrate", false, nil, "Nothing to migrate.\n"},
		{"nothing to roll back", "migrate:rollback", false, nil, "Nothing to roll back.\n"},
		{"dry-run", "migrate", true, []migrator.ProgressEvent{up}, ""},
		{"dry-run, nothing", "migrate", true, nil, "-- Nothing to migrate.\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out bytes.Buffer
			r := newMigrationReport(&out, c.cmd, c.dryRun)
			for _, e := range c.events {
				r.progress(e)
			}
			r.finish()
			if out.String() != c.want {
				t.Errorf("got %q, want %q", out.String(), c.want)
			}
		})
	}
	if r := newMigrationReport(&bytes.Buffer{}, "migrate:status", false); r != nil {
		t.Error("migrate:status runs no migrations and must have no report")
	}
}
