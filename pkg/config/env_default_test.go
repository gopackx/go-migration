package config

import "testing"

// Docker Compose passes a variable that is not set as an empty string.
func TestLoadFromEnv_EmptyDefaultConnection(t *testing.T) {
	t.Setenv("GOMIGRATE_DEFAULT_CONNECTION", "")
	t.Setenv("GOMIGRATE_DB_DRIVER", "sqlite")
	t.Setenv("GOMIGRATE_DB_DATABASE", "app.db")
	cfg, err := LoadFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.Connections["default"]; cfg.DefaultConn != "default" || !ok {
		t.Errorf("DefaultConn = %q, connections %v, want the connection default", cfg.DefaultConn, cfg.Connections)
	}
}
