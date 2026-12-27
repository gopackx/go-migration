package drivers

import (
	"database/sql"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/gopackx/go-migration/pkg/database"
)

// PostgresDriver implements the Driver interface for PostgreSQL.
type PostgresDriver struct{}

// NewPostgresDriver creates a new PostgresDriver.
func NewPostgresDriver() *PostgresDriver {
	return &PostgresDriver{}
}

// Name returns the driver name used for sql.Open registration.
func (d *PostgresDriver) Name() string {
	return "postgres"
}

// Open creates a PostgreSQL database connection using the provided config.
// It builds a DSN in the format: host='X' port='Y' user='Z' password='W' dbname='D' sslmode='disable'
func (d *PostgresDriver) Open(config database.ConnectionConfig) (*sql.DB, error) {
	dsn := d.buildDSN(config)

	db, err := sql.Open(d.Name(), dsn)
	if err != nil {
		return nil, fmt.Errorf("postgres open: %w", err)
	}

	configurePool(db, config)

	return db, nil
}

// buildDSN constructs a PostgreSQL connection string from the config.
//
// Every value is quoted: an unquoted empty value makes the parser take the
// next setting as the value ("password= dbname=shop" is a password of
// "dbname=shop"), and an unquoted space ends the value. A port of 0 (not set)
// is left out, so that the driver uses its default.
func (d *PostgresDriver) buildDSN(config database.ConnectionConfig) string {
	params := []string{"host=" + quoteDSNValue(config.Host)}
	if config.Port != 0 {
		params = append(params, "port="+quoteDSNValue(strconv.Itoa(config.Port)))
	}
	params = append(params,
		"user="+quoteDSNValue(config.Username),
		"password="+quoteDSNValue(config.Password),
		"dbname="+quoteDSNValue(config.Database),
	)

	// Default sslmode to disable if not specified in options
	if _, ok := config.Options["sslmode"]; !ok {
		params = append(params, "sslmode='disable'")
	}

	// Sort for a deterministic DSN (map iteration order is random).
	keys := make([]string, 0, len(config.Options))
	for key := range config.Options {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		params = append(params, key+"="+quoteDSNValue(config.Options[key]))
	}

	return strings.Join(params, " ")
}

// quoteDSNValue quotes a value for a key=value connection string, in which a
// backslash escapes a single quote or another backslash.
func quoteDSNValue(v string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'"
}
