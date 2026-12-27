package app

import (
	"bytes"
	"errors"
	"flag"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/gopackx/go-migration/pkg/cli"
)

func TestCurrentVersion(t *testing.T) {
	lib := func(version string, replace *debug.Module) *debug.Module {
		return &debug.Module{Path: modulePath, Version: version, Replace: replace}
	}
	project := debug.Module{Path: "myapp", Version: "v9.9.9"}

	cases := []struct {
		name string
		set  string
		info *debug.BuildInfo
		want string
	}{
		{"set at build time", "v1.2.3", &debug.BuildInfo{Main: *lib("v1.0.0", nil)}, "v1.2.3"},
		{"go install", "", &debug.BuildInfo{Main: *lib("v1.2.3", nil)}, "v1.2.3"},
		{"checkout", "", &debug.BuildInfo{Main: *lib("(devel)", nil)}, "dev"},
		{"project binary shows the library, not the project", "",
			&debug.BuildInfo{Main: project, Deps: []*debug.Module{{Path: "other", Version: "v0.1.0"}, lib("v1.2.3", nil)}}, "v1.2.3"},
		{"replaced by a fork", "",
			&debug.BuildInfo{Main: project, Deps: []*debug.Module{lib("v1.2.3", &debug.Module{Path: "fork", Version: "v1.2.4"})}}, "v1.2.4"},
		{"replaced by a directory", "",
			&debug.BuildInfo{Main: project, Deps: []*debug.Module{lib("v1.2.3", &debug.Module{Path: "../go-migration"})}}, "dev"},
		{"module not listed", "", &debug.BuildInfo{Main: project}, "dev"},
		{"no build info", "", nil, "dev"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := currentVersion(c.set, c.info); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestVersionCommand(t *testing.T) {
	origVersion, origDate := version, buildDate
	t.Cleanup(func() { version, buildDate = origVersion, origDate })

	cases := []struct {
		name, version, date string
		args                []string
		want                string
	}{
		{"command", "v1.2.3", "2024-06-15", []string{"version"}, "go-migration v1.2.3 (built 2024-06-15)\n"},
		{"flag", "v1.2.3", "2024-06-15", []string{"--version"}, "go-migration v1.2.3 (built 2024-06-15)\n"},
		{"flag after --config", "v1.2.3", "", []string{"--config", "missing.json", "--version"}, "go-migration v1.2.3\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			version, buildDate = c.version, c.date
			var out bytes.Buffer
			router := cli.NewRouter(&out, &out, nil)
			registerVersionCommand(router)
			router.SetPreRun(func(name, _ string, _ *flag.FlagSet) error {
				if name != "version" || commandsNeedingDB[name] {
					return errors.New("version must not need a database")
				}
				return nil
			})

			if err := router.Run(c.args); err != nil {
				t.Fatal(err)
			}
			if out.String() != c.want {
				t.Errorf("got %q, want %q", out.String(), c.want)
			}
		})
	}
}

// A router without a version command treats --version like any unknown command.
func TestVersionFlag_WithoutCommand(t *testing.T) {
	var out bytes.Buffer
	err := cli.NewRouter(&out, &out, nil).Run([]string{"--version"})
	if err == nil || !strings.Contains(err.Error(), `unknown command "--version"`) {
		t.Errorf("got %v", err)
	}
}
