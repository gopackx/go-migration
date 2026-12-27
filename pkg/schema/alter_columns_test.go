package schema

import (
	"reflect"
	"testing"
)

// The definitions returned by the column, index and foreign key methods must
// stay valid when more are added.
func TestBlueprint_DefinitionsStayValid(t *testing.T) {
	bp := NewBlueprint("users")
	nick := bp.String("nick", 50)
	idx := bp.Index("nick")
	fk := bp.Foreign("team_id")
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		bp.String(name, 50)
		bp.Index(name)
		bp.Foreign(name)
	}
	nick.Nullable()
	idx.Named("my_index")
	fk.References("id").On("teams")

	if !bp.Columns()[0].IsNullable {
		t.Error("Nullable on a kept column definition was lost")
	}
	if got := bp.Indexes()[0].Name; got != "my_index" {
		t.Errorf("index name = %q, want my_index", got)
	}
	if got := bp.ForeignKeys()[0]; got.RefColumn != "id" || got.RefTable != "teams" {
		t.Errorf("foreign key = %+v, want it to reference teams.id", got)
	}
}

func TestBlueprint_AlterColumns(t *testing.T) {
	cases := []struct {
		name          string
		build         func(bp *Blueprint)
		before, after []string
	}{
		{"no commands", func(bp *Blueprint) { bp.Text("a"); bp.Text("b") }, []string{"a", "b"}, nil},
		{"unrelated command", func(bp *Blueprint) { bp.DropColumn("x"); bp.Text("a") }, []string{"a"}, nil},
		{"dropped, then added", func(bp *Blueprint) { bp.DropColumn("a"); bp.Text("a"); bp.Text("b") }, []string{"b"}, []string{"a"}},
		{"renamed, then added", func(bp *Blueprint) { bp.RenameColumn("a", "b"); bp.Text("a") }, nil, []string{"a"}},
		{"added, then renamed", func(bp *Blueprint) { bp.Text("a"); bp.RenameColumn("a", "b") }, []string{"a"}, nil},
		{"index of the same name", func(bp *Blueprint) { bp.DropIndex("a"); bp.Text("a") }, []string{"a"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bp := NewBlueprint("t")
			c.build(bp)
			before, after := bp.AlterColumns()
			names := func(cols []ColumnDefinition) (out []string) {
				for _, col := range cols {
					out = append(out, col.Name)
				}
				return out
			}
			if got := names(before); !reflect.DeepEqual(got, c.before) {
				t.Errorf("before = %v, want %v", got, c.before)
			}
			if got := names(after); !reflect.DeepEqual(got, c.after) {
				t.Errorf("after = %v, want %v", got, c.after)
			}
		})
	}
}
