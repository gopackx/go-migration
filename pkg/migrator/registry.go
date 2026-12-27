package migrator

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// namePattern validates migration names in both legacy and Laravel-style formats:
//   - Legacy:  "20240215120000_create_users_table"  (14-digit timestamp + description)
//   - New:     "2024_02_15_120405_4827_create_users_table"  (YYYY_MM_DD_HHMMSS_RRRR + description)
var namePattern = regexp.MustCompile(`^(\d{14}|\d{4}_\d{2}_\d{2}_\d{6}_\d{4})_[a-z][a-z0-9_]*$`)

// registeredMigration pairs a migration name with its implementation.
type registeredMigration struct {
	Name      string
	Migration Migration
}

// compareMigrationNames orders migration names by their timestamp, whichever of
// the two name formats each of them uses, and then by name. Everything that
// depends on the order of migrations must use it: neither a byte comparison nor
// a database's ORDER BY gives the same order when both formats are in use, as
// they place "_" and the digits differently.
func compareMigrationNames(a, b string) int {
	if c := strings.Compare(migrationTimestamp(a), migrationTimestamp(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

// migrationTimestamp returns the timestamp of a migration name as the digits
// YYYYMMDDHHMMSS.
func migrationTimestamp(name string) string {
	const length = 14
	digits := make([]byte, 0, length)
	for i := 0; i < len(name) && len(digits) < length; i++ {
		switch c := name[i]; {
		case c >= '0' && c <= '9':
			digits = append(digits, c)
		case c != '_':
			return string(digits)
		}
	}
	return string(digits)
}

// searchMigration returns the position of name in the sorted list, or where it
// belongs, and whether it is there.
func searchMigration(list []registeredMigration, name string) (int, bool) {
	idx := sort.Search(len(list), func(i int) bool {
		return compareMigrationNames(list[i].Name, name) >= 0
	})
	return idx, idx < len(list) && list[idx].Name == name
}

// insertMigration inserts rm into the sorted list at idx.
func insertMigration(list []registeredMigration, idx int, rm registeredMigration) []registeredMigration {
	list = append(list, registeredMigration{})
	copy(list[idx+1:], list[idx:])
	list[idx] = rm
	return list
}

// Registry stores migrations in timestamp-sorted order.
type Registry struct {
	migrations []registeredMigration
}

// NewRegistry creates an empty migration registry.
func NewRegistry() *Registry {
	return &Registry{
		migrations: make([]registeredMigration, 0),
	}
}

// Register adds a migration with the given name to the registry.
// Names must match YYYYMMDDHHMMSS_description or YYYY_MM_DD_HHMMSS_RRRR_description and be unique.
func (r *Registry) Register(name string, m Migration) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("migration name %q: %w", name, ErrInvalidMigrationName)
	}

	idx, exists := searchMigration(r.migrations, name)
	if exists {
		return fmt.Errorf("migration name %q: %w", name, ErrDuplicateMigration)
	}
	r.migrations = insertMigration(r.migrations, idx, registeredMigration{Name: name, Migration: m})

	return nil
}

// GetAll returns all registered migrations in timestamp-sorted order.
func (r *Registry) GetAll() []registeredMigration {
	result := make([]registeredMigration, len(r.migrations))
	copy(result, r.migrations)
	return result
}

// Get retrieves a migration by name. Returns ErrMigrationNotFound if not found.
func (r *Registry) Get(name string) (Migration, error) {
	if idx, ok := searchMigration(r.migrations, name); ok {
		return r.migrations[idx].Migration, nil
	}

	return nil, fmt.Errorf("migration name %q: %w", name, ErrMigrationNotFound)
}

// Count returns the number of registered migrations.
func (r *Registry) Count() int {
	return len(r.migrations)
}
