package commands

import (
	"flag"
	"fmt"
	"strings"
)

// noArgs returns an error if a command that takes only flags was given an
// argument. Ignoring it would be dangerous: "migrate:rollback 2" would roll back
// the whole last batch instead of two migrations, and "migrate:fresh --force
// false" would drop every table.
func noArgs(args []string) error {
	if len(args) == 0 {
		return nil
	}
	return fmt.Errorf("unexpected argument %q: the command takes only flags, written as --name=value", args[0])
}

// oneArg returns the only argument of a make:* command.
func oneArg(args []string) (string, error) {
	switch len(args) {
	case 0:
		return "", fmt.Errorf("requires exactly 1 arg(s), only received 0")
	case 1:
		return args[0], nil
	default:
		return "", fmt.Errorf("requires exactly 1 arg(s), received %d: %s", len(args), strings.Join(args, " "))
	}
}

// isDryRun reports whether the command was given --dry-run.
func isDryRun(flags *flag.FlagSet) bool {
	if flags == nil {
		return false
	}
	f := flags.Lookup("dry-run")
	return f != nil && f.Value.String() == "true"
}
