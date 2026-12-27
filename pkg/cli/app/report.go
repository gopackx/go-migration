package app

import (
	"fmt"
	"io"
	"time"

	"github.com/gopackx/go-migration/pkg/migrator"
)

// migrationReport prints what a migrate command did: one line for each
// migration, or that there was nothing to do.
type migrationReport struct {
	out     io.Writer
	dryRun  bool   // the SQL is printed instead
	nothing string // printed when no migration ran
	count   int
}

// nothingMessages holds, for each command that runs migrations, what to print
// when there were none to run.
var nothingMessages = map[string]string{
	"migrate":          "Nothing to migrate.",
	"migrate:refresh":  "Nothing to migrate.",
	"migrate:fresh":    "Nothing to migrate.",
	"migrate:rollback": "Nothing to roll back.",
	"migrate:reset":    "Nothing to roll back.",
}

// newMigrationReport returns the report for a command, or nil if the command
// does not run migrations.
func newMigrationReport(out io.Writer, cmdName string, dryRun bool) *migrationReport {
	nothing, ok := nothingMessages[cmdName]
	if !ok {
		return nil
	}
	return &migrationReport{out: out, dryRun: dryRun, nothing: nothing}
}

// progress is the migrator.ProgressFunc of the report.
func (r *migrationReport) progress(e migrator.ProgressEvent) {
	r.count++
	if r.dryRun {
		return
	}
	label := "Migrated:   "
	if e.Direction == "down" {
		label = "Rolled back:"
	}
	fmt.Fprintf(r.out, "%s %s (%s)\n", label, e.Name, e.Duration.Round(time.Millisecond))
}

// finish completes the report of a command that succeeded.
func (r *migrationReport) finish() {
	switch {
	case r.count > 0:
	case r.dryRun:
		fmt.Fprintln(r.out, "-- "+r.nothing)
	default:
		fmt.Fprintln(r.out, r.nothing)
	}
}
