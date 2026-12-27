package app

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gopackx/go-migration/pkg/cli/commands"
	"github.com/gopackx/go-migration/pkg/config"
	"github.com/gopackx/go-migration/pkg/seeder"
)

func TestLockSettingsFromFlags(t *testing.T) {
	cases := []struct {
		name         string
		withFlags    bool
		args         []string
		wantTimeout  *time.Duration
		wantDisabled bool
		wantOptions  int
	}{
		{"command without lock flags", false, nil, nil, false, 0},
		{"defaults", true, nil, durationPtr(30 * time.Second), false, 1},
		{"custom timeout", true, []string{"--lock-timeout", "2m"}, durationPtr(2 * time.Minute), false, 1},
		{"no lock", true, []string{"--no-lock"}, durationPtr(30 * time.Second), true, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fs := flag.NewFlagSet("cmd", flag.ContinueOnError)
			if c.withFlags {
				commands.AddLockFlags(fs)
			}
			if err := fs.Parse(c.args); err != nil {
				t.Fatal(err)
			}
			got, err := lockSettingsFromFlags(fs)
			if err != nil {
				t.Fatal(err)
			}
			if (got.timeout == nil) != (c.wantTimeout == nil) ||
				(got.timeout != nil && *got.timeout != *c.wantTimeout) {
				t.Errorf("timeout = %v, want %v", fmtDuration(got.timeout), fmtDuration(c.wantTimeout))
			}
			if got.disabled != c.wantDisabled {
				t.Errorf("disabled = %v, want %v", got.disabled, c.wantDisabled)
			}
			if n := len(got.options()); n != c.wantOptions {
				t.Errorf("len(options()) = %d, want %d", n, c.wantOptions)
			}
		})
	}
}

func TestLockSettingsFromFlags_RejectsNonDurationFlag(t *testing.T) {
	fs := flag.NewFlagSet("cmd", flag.ContinueOnError)
	fs.String(commands.LockTimeoutFlag, "soon", "")
	if _, err := lockSettingsFromFlags(fs); err == nil {
		t.Fatal("expected an error for a non-duration --lock-timeout flag")
	}
}

func TestSeederDialect(t *testing.T) {
	for driver, want := range map[string]seeder.Dialect{
		"postgres": seeder.DialectPostgres,
		"mysql":    seeder.DialectMySQL,
		"sqlite":   seeder.DialectSQLite,
		"sqlite3":  seeder.DialectSQLite,
	} {
		if got := seederDialect(driver); got != want {
			t.Errorf("seederDialect(%q) = %v, want %v", driver, got, want)
		}
	}
}

func writeFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "migration.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A problem in an existing config file must be reported as it is, not hidden
// behind the environment variable fallback.
func TestLoadConfig_ReportsTheRealError(t *testing.T) {
	const conn = `"connections": {"main": {"driver": "postgres", "host": "h", "database": "d", "password": "${T_APP_UNSET}"}}`
	for name, c := range map[string]struct{ content, want string }{
		"syntax error":   {`{"default": "main",}`, "failed to parse JSON config"},
		"unset variable": {`{` + conn + `}`, "unresolved environment variables: T_APP_UNSET"},
		"wrong type":     {`{"connections": {"main": {"port": "abc"}}}`, `port must be a whole number, got "abc"`},
	} {
		t.Run(name, func(t *testing.T) {
			// Even usable GOMIGRATE_* variables must not hide the problem.
			t.Setenv("GOMIGRATE_DB_DRIVER", "sqlite")
			t.Setenv("GOMIGRATE_DB_DATABASE", "x.db")
			_, err := loadConfig(writeFile(t, c.content), true)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want %q", err, c.want)
			}
		})
	}
}

func TestLoadConfig_MissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "migration.json")

	_, err := loadConfig(path, true)
	if err == nil || !strings.Contains(err.Error(), "not found") || !strings.Contains(err.Error(), "GOMIGRATE_DB_") {
		t.Errorf("got %v", err)
	}
	if _, err := loadConfig(path, false); err != nil {
		t.Errorf("without a database: %v", err)
	}

	t.Setenv("GOMIGRATE_DB_DRIVER", "sqlite")
	t.Setenv("GOMIGRATE_DB_DATABASE", "x.db")
	cfg, err := loadConfig(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Connections["default"].Database; got != "x.db" {
		t.Errorf("database = %q", got)
	}
}

// make:migration right after "migrator init", before the DB_* variables are
// set, must use the configured directory.
func TestLoadConfig_WithoutDatabaseIgnoresCredentials(t *testing.T) {
	path := writeFile(t, `{"migration_dir": "db/m", "connections": {"main": {"password": "${T_APP_UNSET}"}}}`)
	cfg, err := loadConfig(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MigrationDir != "db/m" {
		t.Errorf("migration_dir = %q", cfg.MigrationDir)
	}
}

func TestDefaultConnection(t *testing.T) {
	conns := func(names ...string) map[string]config.ConnectionConfig {
		m := make(map[string]config.ConnectionConfig)
		for _, n := range names {
			m[n] = config.ConnectionConfig{}
		}
		return m
	}

	if got, err := defaultConnection(&config.Config{DefaultConn: "b", Connections: conns("a", "b")}); err != nil || got != "b" {
		t.Errorf("configured: %q, %v", got, err)
	}
	if got, err := defaultConnection(&config.Config{Connections: conns("only")}); err != nil || got != "only" {
		t.Errorf("single connection: %q, %v", got, err)
	}
	_, err := defaultConnection(&config.Config{Connections: conns("b", "a")})
	if !errors.Is(err, config.ErrConfigValidation) || !strings.HasSuffix(err.Error(), "one of: a, b") {
		t.Errorf("several connections: %v", err)
	}
}

func TestSetupLogger_Output(t *testing.T) {
	for output, wantFile := range map[string]bool{"console": false, "file": true, "both": true} {
		t.Run(output, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "app.log")
			stdout := captureStdout(t, func() {
				log := setupLogger(&config.Config{LogLevel: "info", LogOutput: output, LogFile: path})
				log.Info("hello %d", 42)
				closeLogger(t, log)
			})
			if got, want := strings.Contains(stdout, "hello 42"), output != "file"; got != want {
				t.Errorf("on the console = %v, want %v", got, want)
			}
			data, err := os.ReadFile(path)
			if wantFile != (err == nil && strings.Contains(string(data), "hello 42")) {
				t.Errorf("in the file: %q, %v; want %v", data, err, wantFile)
			}
		})
	}
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdout")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = f
	defer func() { os.Stdout = old }()
	fn()
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func durationPtr(d time.Duration) *time.Duration { return &d }

func fmtDuration(d *time.Duration) string {
	if d == nil {
		return "<nil>"
	}
	return d.String()
}

// closeLogger closes the log file so that the temporary directory can be
// removed on Windows.
func closeLogger(t *testing.T, log any) {
	t.Helper()
	if c, ok := log.(interface{ Close() error }); ok {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	}
}
