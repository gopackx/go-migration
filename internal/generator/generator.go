// Package generator provides migration and seeder file generation
// using Go text/template and embedded template files.
package generator

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"go/token"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
	"time"
	"unicode"
)

//go:embed templates/*.tmpl
var templateFS embed.FS

// MigrationOptions configures optional flags for migration generation.
type MigrationOptions struct {
	// CreateTable pre-populates Up() with a Schema_Builder Create call.
	CreateTable string
	// AlterTable pre-populates Up() with a Schema_Builder Alter call.
	AlterTable string
}

// descriptionPattern is the set of valid descriptions for generated files.
// It matches the description part of migrator's migration name pattern
// (YYYY_MM_DD_HHMMSS_RRRR_<description>), so a generated migration's init()
// never panics in migrator.AutoRegister.
var descriptionPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// ErrInvalidDescription is returned when a make:* description is not
// lower snake_case.
var ErrInvalidDescription = errors.New("invalid description")

// validateDescription checks that description is lower snake_case
// (starts with a lowercase letter; only a-z, 0-9 and underscores).
func validateDescription(kind, description string) error {
	if !descriptionPattern.MatchString(description) {
		return fmt.Errorf("%w: %s name %q must be lower snake_case matching %s (e.g. \"create_users_table\")",
			ErrInvalidDescription, kind, description, descriptionPattern.String())
	}
	return nil
}

// buildConstraintSuffix returns the last word of description if it excludes a
// file of that name from the build: "test", or an operating system or
// architecture known to Go. It returns "" for any other word.
func buildConstraintSuffix(description string) string {
	last := description[strings.LastIndex(description, "_")+1:]
	if buildConstraintWords[last] {
		return last
	}
	return ""
}

// buildConstraintWords are "test" and the names in go/build/syslist.go.
var buildConstraintWords = func() map[string]bool {
	words := make(map[string]bool)
	for _, w := range strings.Fields(`test
		aix android darwin dragonfly freebsd hurd illumos ios js linux nacl netbsd openbsd plan9 solaris wasip1 windows zos
		386 amd64 amd64p32 arm arm64 arm64be armbe loong64 mips mips64 mips64le mips64p32 mips64p32le mipsle
		ppc ppc64 ppc64le riscv riscv64 s390 s390x sparc sparc64 wasm`) {
		words[w] = true
	}
	return words
}()

// templateData holds the data passed to templates.
type templateData struct {
	StructName    string
	TableName     string
	MigrationName string // e.g., "2024_02_15_120405_4827_create_users_table"
	PackageName   string // Go package name, derived from the output directory
}

// Generator generates migration and seeder files from templates.
type Generator struct {
	outputDir string
	// nowFunc allows overriding time for testing.
	nowFunc func() time.Time
	// randFunc allows overriding random number generation for testing.
	randFunc func(int) int
}

// NewGenerator creates a new Generator that writes files to outputDir.
func NewGenerator(outputDir string) *Generator {
	return &Generator{
		outputDir: outputDir,
		nowFunc:   time.Now,
		randFunc:  rand.Intn,
	}
}

// Migration generates a migration file and returns the full filepath.
// The filename follows the pattern YYYY_MM_DD_HHMMSS_RRRR_description.go.
// The opts parameter controls whether the template includes pre-populated
// Schema_Builder calls for --create or --table flags.
func (g *Generator) Migration(description string, opts MigrationOptions) (string, error) {
	if err := validateDescription("migration", description); err != nil {
		return "", err
	}
	if suffix := buildConstraintSuffix(description); suffix != "" {
		return "", fmt.Errorf("%w: migration name %q ends in %q: Go leaves a file with such a name out of the build, so the migration would never run; use another ending, such as %q",
			ErrInvalidDescription, description, "_"+suffix, description+"_table")
	}
	timestamp := g.nowFunc().Format("2006_01_02_150405")
	random := fmt.Sprintf("%04d", g.randFunc(10000))
	filename := fmt.Sprintf("%s_%s_%s.go", timestamp, random, description)
	migrationName := strings.TrimSuffix(filename, ".go")
	structName := toStructName(description)

	tmplName := "migration.go.tmpl"
	data := templateData{
		StructName:    structName,
		MigrationName: migrationName,
		PackageName:   packageNameForDir(g.outputDir, "migrations"),
	}

	if opts.CreateTable != "" {
		tmplName = "migration_create.go.tmpl"
		data.TableName = opts.CreateTable
	} else if opts.AlterTable != "" {
		tmplName = "migration_alter.go.tmpl"
		data.TableName = opts.AlterTable
	}

	return g.write(tmplName, filename, data)
}

// write renders a template to a new file in the output directory and returns
// its path. An existing file is never overwritten: it may hold the user's code.
func (g *Generator) write(tmplName, filename string, data templateData) (string, error) {
	content, err := templateFS.ReadFile("templates/" + tmplName)
	if err != nil {
		return "", fmt.Errorf("read template %s: %w", tmplName, err)
	}

	tmpl, err := template.New(tmplName).Parse(string(content))
	if err != nil {
		return "", fmt.Errorf("parse template %s: %w", tmplName, err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("execute template %s: %w", tmplName, err)
	}

	outPath := filepath.Join(g.outputDir, filename)
	if err := os.MkdirAll(g.outputDir, 0o755); err != nil {
		return "", fmt.Errorf("create output dir: %w", err)
	}

	f, err := os.OpenFile(outPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return "", fmt.Errorf("%s was not overwritten; choose another name or delete it first: %w", outPath, os.ErrExist)
	}
	if err != nil {
		return "", fmt.Errorf("create file %s: %w", outPath, err)
	}
	_, err = f.Write(buf.Bytes())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", fmt.Errorf("write file %s: %w", outPath, err)
	}
	return outPath, nil
}

// Seeder generates a seeder file and returns the full filepath.
// The filename follows the pattern description_seeder.go.
func (g *Generator) Seeder(description string) (string, error) {
	if err := validateDescription("seeder", description); err != nil {
		return "", err
	}
	data := templateData{
		StructName:  toStructName(description),
		PackageName: packageNameForDir(g.outputDir, "seeders"),
	}
	return g.write("seeder.go.tmpl", description+"_seeder.go", data)
}

// Factory generates a factory file and returns the full filepath.
// The filename follows the pattern description_factory.go.
func (g *Generator) Factory(description string) (string, error) {
	if err := validateDescription("factory", description); err != nil {
		return "", err
	}
	data := templateData{
		StructName:  toStructName(description),
		PackageName: packageNameForDir(g.outputDir, "factories"),
	}
	return g.write("factory.go.tmpl", description+"_factory.go", data)
}

// packageNameForDir derives a Go package name from the output directory's
// base name, so a folder configured as "db/schema" yields "package schema"
// instead of a hardcoded name that would not compile. Separators such as
// hyphens, dots, and spaces are stripped ("db-migrations" -> "dbmigrations").
// If the base name does not yield a valid Go identifier (empty, a keyword, or
// starting with a digit — e.g. the numbered temp dirs used in tests), fallback is used.
func packageNameForDir(dir, fallback string) string {
	base := filepath.Base(filepath.Clean(dir))
	var b strings.Builder
	for _, r := range base {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	name := b.String()
	if name == "" || unicode.IsDigit(rune(name[0])) || token.IsKeyword(name) {
		return fallback
	}
	return name
}

// toStructName converts a snake_case description to PascalCase.
// For example, "create_users" becomes "CreateUsers".
func toStructName(description string) string {
	parts := strings.Split(description, "_")
	var b strings.Builder
	for _, part := range parts {
		if part == "" {
			continue
		}
		runes := []rune(part)
		runes[0] = unicode.ToUpper(runes[0])
		b.WriteString(string(runes))
	}
	return b.String()
}
