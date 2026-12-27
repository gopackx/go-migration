package drivers

import (
	"testing"

	"github.com/go-sql-driver/mysql"

	"github.com/gopackx/go-migration/pkg/database"
)

// The DSN is checked with the parser of the driver that receives it.
func TestMySQLDSN_ParsesToTheConfig(t *testing.T) {
	parse := func(t *testing.T, c database.ConnectionConfig) *mysql.Config {
		t.Helper()
		dsn := NewMySQLDriver().buildDSN(c)
		cfg, err := mysql.ParseDSN(dsn)
		if err != nil {
			t.Fatalf("ParseDSN(%q): %v", dsn, err)
		}
		return cfg
	}

	for _, loc := range []string{"Asia/Jakarta", "Asia%2FJakarta"} {
		if got := parse(t, database.ConnectionConfig{Host: "db", Port: 3307, Options: map[string]string{"loc": loc}}); got.Loc.String() != "Asia/Jakarta" {
			t.Errorf("loc %q: got %v", loc, got.Loc)
		}
	}
	if got := parse(t, database.ConnectionConfig{Host: "db", Options: map[string]string{"time_zone": "'+07:00'"}}); got.Params["time_zone"] != "'+07:00'" {
		t.Errorf("time_zone = %q", got.Params["time_zone"])
	}

	for host, want := range map[string]string{"db": "db:3306", "::1": "[::1]:3306", "[::1]": "[::1]:3306"} {
		if got := parse(t, database.ConnectionConfig{Host: host}); got.Addr != want {
			t.Errorf("host %q without a port: address %q, want %q", host, got.Addr, want)
		}
	}
}

func TestSQLiteDSN_PathWithParameters(t *testing.T) {
	got := NewSQLiteDriver().buildDSN(database.ConnectionConfig{
		Database: "file:app.db?_pragma=busy_timeout(5000)",
		Options:  map[string]string{"_txlock": "immediate", "_pragma": "foreign_keys(1)"},
	})
	want := "file:app.db?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_txlock=immediate"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
