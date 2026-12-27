package generator

import (
	"errors"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerator_NeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	g := NewGenerator(dir)
	for name, generate := range map[string]func(string) (string, error){"seeder": g.Seeder, "factory": g.Factory} {
		path, err := generate("users")
		if err != nil {
			t.Fatal(err)
		}
		const mine = "package mine\n"
		if err := os.WriteFile(path, []byte(mine), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := generate("users"); !errors.Is(err, os.ErrExist) || !strings.Contains(err.Error(), path) {
			t.Errorf("%s: err = %v, want os.ErrExist naming the file", name, err)
		}
		if got, _ := os.ReadFile(path); string(got) != mine {
			t.Errorf("%s: the existing file was changed", name)
		}
	}
}

// Go ignores add_token_ios.go outside iOS, and create_ab_test.go always.
func TestMigration_RejectsNamesLeftOutOfTheBuild(t *testing.T) {
	g := NewGenerator(t.TempDir())
	for _, name := range []string{"add_token_ios", "create_ab_test", "add_windows", "drop_arm64", "linux"} {
		if _, err := g.Migration(name, MigrationOptions{}); !errors.Is(err, ErrInvalidDescription) {
			t.Errorf("%s: err = %v, want ErrInvalidDescription", name, err)
		}
	}
	for _, name := range []string{"create_users_table", "add_ios_token", "create_tests", "test_users"} {
		path, err := g.Migration(name, MigrationOptions{})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if ok, err := build.Default.MatchFile(filepath.Dir(path), filepath.Base(path)); err != nil || !ok {
			t.Errorf("%s: left out of the build (%v)", name, err)
		}
	}
}

func TestMigration_TableNameIsQuoted(t *testing.T) {
	g := NewGenerator(t.TempDir())
	for _, opts := range []MigrationOptions{{CreateTable: `odd "name" \`}, {AlterTable: `odd "name" \`}} {
		path, err := g.Migration("odd", opts)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parser.ParseFile(token.NewFileSet(), path, nil, 0); err != nil {
			t.Error(err)
		}
	}
}

func TestPackageNameForDir_Keyword(t *testing.T) {
	if got := packageNameForDir("db/type", "migrations"); got != "migrations" {
		t.Errorf("got %q, want the fallback", got)
	}
}
