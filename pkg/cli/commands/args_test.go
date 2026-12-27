package commands

import (
	"bytes"
	"flag"
	"strings"
	"testing"

	"github.com/gopackx/go-migration/internal/generator"
	"github.com/gopackx/go-migration/pkg/seeder"
)

// runCommand registers one command and runs it the way the Router does.
func runCommand(t *testing.T, register func(func(string, string, func([]string, *flag.FlagSet) error, func(*flag.FlagSet))), args ...string) error {
	t.Helper()
	var err error
	register(func(name, _ string, handler func([]string, *flag.FlagSet) error, setup func(*flag.FlagSet)) {
		fs := flag.NewFlagSet(name, flag.ContinueOnError)
		if setup != nil {
			setup(fs)
		}
		if perr := fs.Parse(args); perr != nil {
			t.Fatal(perr)
		}
		err = handler(fs.Args(), fs)
	})
	return err
}

func TestCommands_RejectArgumentsTheyWouldIgnore(t *testing.T) {
	touched := false
	ctx := &CommandContext{
		Migrator:  stubMigrator{rollbackFn: func(int) error { touched = true; return nil }},
		Seeder:    seeder.NewRunner(seeder.NewRegistry(), nil, nil),
		Generator: generator.NewGenerator(t.TempDir()),
	}
	getCtx := func() *CommandContext { return ctx }
	type reg = func(string, string, func([]string, *flag.FlagSet) error, func(*flag.FlagSet))
	out, in := &bytes.Buffer{}, strings.NewReader("y\n")

	cases := []struct {
		name     string
		register func(reg)
		args     []string
		want     string
	}{
		{"migrate:rollback 2", func(r reg) { RegisterMigrateRollbackCommand(r, getCtx, out) }, []string{"2"}, `unexpected argument "2"`},
		{"migrate:fresh --force false", func(r reg) { RegisterMigrateFreshCommand(r, getCtx, out, in) }, []string{"--force", "false"}, `unexpected argument "false"`},
		{"db:seed users", func(r reg) { RegisterSeedCommand(r, getCtx) }, []string{"users"}, `unexpected argument "users"`},
		{"db:seed --class --tag", func(r reg) { RegisterSeedCommand(r, getCtx) }, []string{"--class=A", "--tag=b"}, "cannot be used together"},
		{"make:migration two names", func(r reg) { RegisterMakeMigrationCommand(r, getCtx, out) }, []string{"create", "users"}, "received 2"},
		{"make:migration --create --table", func(r reg) { RegisterMakeMigrationCommand(r, getCtx, out) }, []string{"--create=a", "--table=b", "x"}, "cannot be used together"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := runCommand(t, c.register, c.args...); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want it to contain %q", err, c.want)
			}
		})
	}
	if touched {
		t.Error("the rollback ran in spite of the error")
	}
}

func TestConfirm_EndOfInput(t *testing.T) {
	if ok, err := confirm(strings.NewReader("y"), &bytes.Buffer{}, "Sure?"); err != nil || !ok {
		t.Errorf("answer without a newline: got %v, %v, want true", ok, err)
	}
	if ok, err := confirm(strings.NewReader(""), &bytes.Buffer{}, "Sure?"); ok || err == nil || !strings.Contains(err.Error(), "--force") {
		t.Errorf("no input: got %v, %v, want an error that mentions --force", ok, err)
	}
}

func TestDryRun_NeedsNoConfirmation(t *testing.T) {
	ctx := &CommandContext{Migrator: stubMigrator{}}
	out := &bytes.Buffer{}
	err := runCommand(t, func(r func(string, string, func([]string, *flag.FlagSet) error, func(*flag.FlagSet))) {
		RegisterMigrateFreshCommand(r, func() *CommandContext { return ctx }, out, strings.NewReader(""))
	}, "--dry-run")
	if err != nil || out.Len() != 0 {
		t.Errorf("err = %v, output %q, want neither", err, out)
	}
}
