package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeConfig(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const jsonWithPlaceholders = `{
  "default": "main",
  "connections": {
    "main": {
      "driver": "postgres",
      "host": "db-${T_REGION}.example.com",
      "port": "${T_PORT}",
      "database": "shop",
      "username": "app",
      "password": "${T_PASSWORD}",
      "max_open_conns": "${T_MAX_OPEN}",
      "options": {"connect_timeout": "${T_TIMEOUT}"}
    }
  }
}`

const yamlWithPlaceholders = `
default: main
connections:
  main:
    driver: postgres
    host: "db-${T_REGION}.example.com"
    port: ${T_PORT}
    database: shop
    username: app
    password: ${T_PASSWORD}
    max_open_conns: ${T_MAX_OPEN}
    options:
      connect_timeout: ${T_TIMEOUT}
`

// A password must arrive exactly as it is in the environment, whatever it
// looks like, while the numeric fields still accept a variable.
func TestLoad_PlaceholderValuesAreExact(t *testing.T) {
	passwords := []string{
		"abc", "12345", "1e5", "true", "null", "~", "", " padded ",
		`a"b`, `a\b`, `end\`, `it's`, "a: b", "x #y", "a\nb",
		"<&>", "{}", "$${T_PORT}", "${T_PORT}", "pässwörd",
	}
	for name, content := range map[string]string{
		"config.json": jsonWithPlaceholders,
		"config.yaml": yamlWithPlaceholders,
	} {
		path := writeConfig(t, name, content)
		for _, pw := range passwords {
			t.Run(name+"/"+pw, func(t *testing.T) {
				t.Setenv("T_REGION", "eu")
				t.Setenv("T_PORT", "5433")
				t.Setenv("T_MAX_OPEN", "7")
				t.Setenv("T_TIMEOUT", "10")
				t.Setenv("T_PASSWORD", pw)

				cfg, err := Load(path)
				if err != nil {
					t.Fatal(err)
				}
				c := cfg.Connections["main"]
				if c.Password != pw {
					t.Errorf("password = %q, want %q", c.Password, pw)
				}
				if c.Host != "db-eu.example.com" || c.Port != 5433 || c.MaxOpenConns != 7 {
					t.Errorf("host = %q, port = %d, max_open_conns = %d", c.Host, c.Port, c.MaxOpenConns)
				}
				if c.Options["connect_timeout"] != "10" {
					t.Errorf("options = %v", c.Options)
				}
			})
		}
	}
}

func TestLoad_JSONPlaceholderForms(t *testing.T) {
	t.Setenv("T_PORT", "5433")
	path := writeConfig(t, "config.json", `{
  "migration_table": "$${T_PORT}",
  "connections": {"main": {"driver": "postgres", "port": ${T_PORT}, "username": "a\"${T_PORT}"}}
}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MigrationTable != "${T_PORT}" {
		t.Errorf("escaped placeholder = %q", cfg.MigrationTable)
	}
	c := cfg.Connections["main"]
	if c.Port != 5433 {
		t.Errorf("bare placeholder = %d", c.Port)
	}
	if c.Username != `a"5433` {
		t.Errorf("placeholder after an escaped quote = %q", c.Username)
	}
}

// An unquoted placeholder in a YAML flow mapping only parses after it has been
// replaced; it worked before and must keep working.
func TestLoad_YAMLFlowMapping(t *testing.T) {
	t.Setenv("T_PORT", "5433")
	path := writeConfig(t, "config.yaml", "connections: {main: {driver: postgres, port: ${T_PORT}}}\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Connections["main"].Port; got != 5433 {
		t.Errorf("port = %d", got)
	}
}

func TestLoad_ConnMaxLifetime(t *testing.T) {
	t.Setenv("T_LIFETIME", "90s")
	for value, want := range map[string]time.Duration{
		`"5m"`:            5 * time.Minute,
		`"1h30m"`:         90 * time.Minute,
		`300000000000`:    5 * time.Minute, // nanoseconds, as before
		`"300000000000"`:  5 * time.Minute,
		`"${T_LIFETIME}"`: 90 * time.Second,
		`""`:              0,
		`null`:            0,
	} {
		doc := `{"connections": {"main": {"conn_max_lifetime": ` + value + `}}}`
		for _, name := range []string{"config.json", "config.yaml"} { // JSON is also valid YAML
			cfg, err := Load(writeConfig(t, name, doc))
			if err != nil {
				t.Errorf("%s: %s: %v", name, value, err)
				continue
			}
			if got := cfg.Connections["main"].ConnMaxLifetime; got != want {
				t.Errorf("%s: %s = %v, want %v", name, value, got, want)
			}
		}
	}
}

func TestLoad_InvalidNumbersNameTheField(t *testing.T) {
	for field, value := range map[string]string{
		"port":              `"abc"`,
		"max_open_conns":    `1.5`,
		"max_idle_conns":    `true`,
		"conn_max_lifetime": `"5 minutes"`,
	} {
		doc := `{"connections": {"main": {"` + field + `": ` + value + `}}}`
		for _, name := range []string{"config.json", "config.yaml"} {
			_, err := Load(writeConfig(t, name, doc))
			if err == nil || !strings.Contains(err.Error(), field+" must be") {
				t.Errorf("%s: %s = %s: got %v", name, field, value, err)
			}
		}
	}
}

func TestLoad_ReportsEveryUnsetVariableOnce(t *testing.T) {
	doc := `{"connections": {"a": {"host": "${T_UNSET_A}", "username": "${T_UNSET_B}", "password": "${T_UNSET_A}"}}}`
	for _, name := range []string{"config.json", "config.yaml"} {
		_, err := Load(writeConfig(t, name, doc))
		if err == nil || !strings.HasSuffix(err.Error(), "unresolved environment variables: T_UNSET_A, T_UNSET_B") {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestLoad_MissingFileIsErrNotExist(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "none.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("got %v, want os.ErrNotExist", err)
	}
}

// The code generators only need the directories, so they must work without the
// database variables that "migrator init" puts in migration.json.
func TestLoadSettings_IgnoresConnections(t *testing.T) {
	t.Setenv("T_DIR", "db/migrations")
	for name, content := range map[string]string{
		"config.json": `{"migration_dir": "${T_DIR}", "Connections": {"main": {"port": ${T_UNSET_A}, "password": "${T_UNSET_B}"}}}`,
		"config.yaml": "migration_dir: ${T_DIR}\nconnections:\n  main:\n    port: ${T_UNSET_A}\n    password: ${T_UNSET_B}\n",
	} {
		cfg, err := LoadSettings(writeConfig(t, name, content))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if cfg.MigrationDir != "db/migrations" || len(cfg.Connections) != 0 {
			t.Errorf("%s: migration_dir = %q, connections = %v", name, cfg.MigrationDir, cfg.Connections)
		}
	}

	// Everything outside the connections is still checked.
	if _, err := LoadSettings(writeConfig(t, "c.json", `{"migration_dir": "${T_UNSET_A}"}`)); err == nil {
		t.Error("expected an error for an unset variable in migration_dir")
	}
	if _, err := LoadSettings(writeConfig(t, "c.json", `{"migration_dir": "x",}`)); err == nil {
		t.Error("expected an error for invalid JSON")
	}
}

func TestLogFile(t *testing.T) {
	cfg, err := Load(writeConfig(t, "c.json", `{"log_output": "file"}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LogFile != "migration.log" {
		t.Errorf("default log_file = %q", cfg.LogFile)
	}

	cfg, err = Load(writeConfig(t, "c.json", `{"log_output": "both", "log_file": "logs/db.log"}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LogFile != "logs/db.log" {
		t.Errorf("log_file = %q", cfg.LogFile)
	}

	t.Setenv("GOMIGRATE_LOG_FILE", "env.log")
	if cfg, err = LoadFromEnv(); err != nil {
		t.Fatal(err)
	}
	if cfg.LogFile != "env.log" {
		t.Errorf("GOMIGRATE_LOG_FILE = %q", cfg.LogFile)
	}
}
