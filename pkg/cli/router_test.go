package cli

import (
	"bytes"
	"flag"
	"slices"
	"strings"
	"testing"
)

// Flags must work before and after the positional argument: the documented form
// is "make:migration create_users --create users".
func TestRouter_FlagsAroundPositionalArguments(t *testing.T) {
	cases := []struct {
		args       []string
		wantArgs   []string
		wantCreate string
		wantForce  bool
	}{
		{[]string{"create_users", "--create", "users"}, []string{"create_users"}, "users", false},
		{[]string{"create_users", "--create=users"}, []string{"create_users"}, "users", false},
		{[]string{"--create", "users", "create_users"}, []string{"create_users"}, "users", false},
		{[]string{"--force", "create_users", "--create", "users"}, []string{"create_users"}, "users", true},
		{[]string{"a", "--force", "b", "--create", "users", "c"}, []string{"a", "b", "c"}, "users", true},
		{[]string{"a", "--", "--create", "users"}, []string{"a", "--create", "users"}, "", false},
		{[]string{"--", "a", "--force"}, []string{"a", "--force"}, "", false},
		{nil, nil, "", false},
	}
	for _, c := range cases {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			r := NewRouter(&bytes.Buffer{}, &bytes.Buffer{}, strings.NewReader(""))
			var create *string
			var force *bool
			var gotArgs []string
			var preRunCreate string
			r.SetPreRun(func(_, _ string, fs *flag.FlagSet) error {
				preRunCreate = fs.Lookup("create").Value.String()
				return nil
			})
			r.Register("make", "", func(args []string, _ *flag.FlagSet) error {
				gotArgs = args
				return nil
			}, func(fs *flag.FlagSet) {
				create = fs.String("create", "", "")
				force = fs.Bool("force", false, "")
			})

			if err := r.Run(append([]string{"make"}, c.args...)); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(gotArgs, c.wantArgs) || *create != c.wantCreate || *force != c.wantForce {
				t.Errorf("args = %q, create = %q, force = %v", gotArgs, *create, *force)
			}
			if preRunCreate != c.wantCreate {
				t.Errorf("pre-run hook saw create = %q", preRunCreate)
			}
		})
	}
}

func TestRouter_UnknownFlagAfterPositionalArgument(t *testing.T) {
	r := NewRouter(&bytes.Buffer{}, &bytes.Buffer{}, strings.NewReader(""))
	r.Register("make", "", func([]string, *flag.FlagSet) error {
		t.Error("the handler must not run")
		return nil
	}, nil)
	if err := r.Run([]string{"make", "create_users", "--creat", "users"}); err == nil {
		t.Error("expected an error for an unknown flag")
	}
}
