package app

import (
	"flag"
	"fmt"
	"io"
	"runtime/debug"

	"github.com/gopackx/go-migration/pkg/cli"
)

// modulePath is the path of the go-migration module in a binary's build info.
const modulePath = "github.com/gopackx/go-migration"

// version and buildDate are set at build time for the release binaries:
//
//	go build -ldflags "-X github.com/gopackx/go-migration/pkg/cli/app.version=v1.2.3 \
//	    -X github.com/gopackx/go-migration/pkg/cli/app.buildDate=2024-01-01" ./cmd/migrator
//
// Without them the version is read from the build info; see currentVersion.
var (
	version   string
	buildDate string
)

// registerVersionCommand adds the "version" command, which prints the version
// of go-migration. It needs neither a config file nor a database.
func registerVersionCommand(router *cli.Router) {
	router.Register("version", "Show the go-migration version",
		func([]string, *flag.FlagSet) error {
			info, _ := debug.ReadBuildInfo()
			return printVersion(router.Out(), currentVersion(version, info), buildDate)
		}, nil)
}

// currentVersion returns the version set at build time or, when there is none,
// the version of the go-migration module recorded by the Go toolchain. That
// covers binaries installed with "go install ...@v1.2.3" as well as projects
// that build their own binary around Run. The result is "dev" when the version
// is unknown, as in a build from a checkout.
func currentVersion(set string, info *debug.BuildInfo) string {
	if set != "" {
		return set
	}
	if info == nil {
		return "dev"
	}
	for _, m := range append([]*debug.Module{&info.Main}, info.Deps...) {
		if m.Path != modulePath {
			continue
		}
		if m.Replace != nil {
			m = m.Replace
		}
		if m.Version != "" && m.Version != "(devel)" {
			return m.Version
		}
		break
	}
	return "dev"
}

// printVersion writes the version and, when it is known, the build date.
func printVersion(w io.Writer, ver, built string) error {
	if built != "" {
		ver += " (built " + built + ")"
	}
	_, err := fmt.Fprintf(w, "go-migration %s\n", ver)
	return err
}
