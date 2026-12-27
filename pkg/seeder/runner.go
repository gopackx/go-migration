package seeder

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// Logger defines a minimal logging interface for the seeder runner.
type Logger interface {
	Info(msg string, args ...any)
	Error(msg string, args ...any)
}

// Runner resolves seeder dependencies and executes seeders in the correct order.
type Runner struct {
	registry *Registry
	db       *sql.DB
	logger   Logger
	dialect  Dialect
}

// RunnerOption configures a Runner.
type RunnerOption func(*Runner)

// WithDialect sets the SQL dialect the Runner uses for the statements it
// generates itself (currently Truncate's identifier quoting). The default is
// DialectPostgres.
func WithDialect(d Dialect) RunnerOption {
	return func(r *Runner) {
		r.dialect = d
	}
}

// NewRunner creates a new seeder Runner.
// The logger parameter may be nil, in which case logging is silently skipped.
// Options such as WithDialect may follow; without them the PostgreSQL dialect
// is used.
func NewRunner(registry *Registry, db *sql.DB, logger Logger, opts ...RunnerOption) *Runner {
	r := &Runner{
		registry: registry,
		db:       db,
		logger:   logger,
		dialect:  DialectPostgres,
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// RunAll executes all registered seeders in dependency-resolved order.
// If any seeder fails, execution stops and the error is returned.
func (r *Runner) RunAll() error {
	all := r.registry.GetAll()
	names := make([]string, 0, len(all))
	for name := range all {
		names = append(names, name)
	}
	return r.runWithDependencies(names)
}

// runWithDependencies executes the named seeders and their transitive
// dependencies, each one once, in dependency-resolved order.
func (r *Runner) runWithDependencies(names []string) error {
	if len(names) == 0 {
		r.logInfo("No seeders to run")
		return nil
	}

	all := r.registry.GetAll()
	order, err := resolveOrder(all, names)
	if err != nil {
		return err
	}

	for _, name := range order {
		r.logInfo("Running seeder: %s", name)
		if err := all[name].Run(r.db); err != nil {
			r.logError("Seeder %s failed: %v", name, err)
			return fmt.Errorf("seeder %q: %w", name, err)
		}
		r.logInfo("Seeder %s completed", name)
	}

	return nil
}

// Run executes a specific seeder and its transitive dependencies in order.
// Returns ErrSeederNotFound if the named seeder is not registered.
func (r *Runner) Run(name string) error {
	if _, err := r.registry.Get(name); err != nil {
		return err
	}

	return r.runWithDependencies([]string{name})
}

// RunByTag executes the seeders whose tags include the specified tag, together
// with their transitive dependencies, whether those have the tag or not, in
// dependency-resolved order. Returns without error if no seeders match the tag.
func (r *Runner) RunByTag(tag string) error {
	var names []string
	for name, s := range r.registry.GetAll() {
		ts, ok := s.(TaggedSeeder)
		if !ok {
			continue
		}
		for _, t := range ts.Tags() {
			if t == tag {
				names = append(names, name)
				break
			}
		}
	}
	return r.runWithDependencies(names)
}

// Rollback executes the named seeder's Rollback method.
// Returns an error if the seeder is not found or does not implement RollbackableSeeder.
func (r *Runner) Rollback(name string) error {
	s, err := r.registry.Get(name)
	if err != nil {
		return err
	}

	rs, ok := s.(RollbackableSeeder)
	if !ok {
		return fmt.Errorf("seeder %q does not support rollback", name)
	}

	r.logInfo("Rolling back seeder: %s", name)
	if err := rs.Rollback(r.db); err != nil {
		r.logError("Seeder %s rollback failed: %v", name, err)
		return fmt.Errorf("seeder %q rollback: %w", name, err)
	}
	r.logInfo("Seeder %s rolled back", name)
	return nil
}

// Truncate deletes all rows from the specified table.
// Uses DELETE FROM for broad database compatibility (including SQLite). The
// table name is quoted for the Runner's dialect (see WithDialect).
func (r *Runner) Truncate(table string) error {
	query := "DELETE FROM " + r.dialect.quoteIdent(table)
	_, err := r.db.Exec(query)
	if err != nil {
		return fmt.Errorf("truncate table %q: %w", table, err)
	}
	r.logInfo("Table %s truncated", table)
	return nil
}

// resolveOrder returns the named seeders and their transitive dependencies in
// execution order, using a DFS-based topological sort. The order does not
// depend on the order of names, which is sorted in place.
func resolveOrder(all map[string]Seeder, names []string) ([]string, error) {
	var order []string
	visited := make(map[string]bool)    // permanent mark
	inProgress := make(map[string]bool) // temporary mark (cycle detection)
	var path []string                   // current DFS path for cycle reporting

	var visit func(n string) error
	visit = func(n string) error {
		if visited[n] {
			return nil
		}
		if inProgress[n] {
			// Build cycle description from path
			cycle := buildCyclePath(path, n)
			return fmt.Errorf("%s: %w", cycle, ErrCircularDependency)
		}

		inProgress[n] = true
		path = append(path, n)

		s, ok := all[n]
		if !ok {
			return fmt.Errorf("dependency %q: %w", n, ErrSeederNotFound)
		}

		if ds, ok := s.(DependentSeeder); ok {
			// Sort a copy of the dependencies for a deterministic order; the
			// slice belongs to the seeder.
			deps := append([]string(nil), ds.DependsOn()...)
			sort.Strings(deps)
			for _, dep := range deps {
				if err := visit(dep); err != nil {
					return err
				}
			}
		}

		path = path[:len(path)-1]
		inProgress[n] = false
		visited[n] = true
		order = append(order, n)
		return nil
	}

	sort.Strings(names)
	for _, name := range names {
		if err := visit(name); err != nil {
			return nil, err
		}
	}

	return order, nil
}

// buildCyclePath constructs a human-readable cycle description.
func buildCyclePath(path []string, target string) string {
	// Find where the cycle starts in the path
	start := -1
	for i, n := range path {
		if n == target {
			start = i
			break
		}
	}
	if start == -1 {
		return target + " -> " + target
	}
	cycle := append(path[start:], target)
	return strings.Join(cycle, " -> ")
}

func (r *Runner) logInfo(msg string, args ...any) {
	if r.logger != nil {
		r.logger.Info(msg, args...)
	}
}

func (r *Runner) logError(msg string, args ...any) {
	if r.logger != nil {
		r.logger.Error(msg, args...)
	}
}
