package grammars

import (
	"slices"
	"testing"

	"github.com/gopackx/go-migration/pkg/schema"
)

func TestPostgres_FulltextIndex_SeveralColumns(t *testing.T) {
	const want = `CREATE INDEX "ft_articles_title_body" ON "articles" USING GIN (to_tsvector('english', "title"), to_tsvector('english', "body"))`

	bp := schema.NewBlueprint("articles")
	bp.FulltextIndex("title", "body")
	stmts, err := NewPostgresGrammar().CompileAlter(bp)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(stmts, []string{want}) {
		t.Errorf("CompileAlter = %q, want only %q", stmts, want)
	}

	bp.String("title", 255)
	bp.Text("body")
	stmts, err = NewPostgresGrammar().CompileCreate(bp)
	if err != nil {
		t.Fatal(err)
	}
	if len(stmts) != 2 || stmts[1] != want {
		t.Errorf("CompileCreate = %q, want one index: %q", stmts, want)
	}
}

// A foreign key to a unique index of the same table needs that index first.
func TestPostgres_CompileCreate_SelfReferenceToUniqueIndex(t *testing.T) {
	bp := schema.NewBlueprint("nodes")
	bp.ID()
	bp.String("code", 20)
	bp.String("parent_code", 20).Nullable()
	bp.BigInteger("root_id").Nullable()
	bp.UniqueIndex("code")
	bp.Foreign("parent_code").References("code").On("nodes")
	bp.Foreign("root_id").References("id").On("nodes")

	stmts, err := NewPostgresGrammar().CompileCreate(bp)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`CREATE TABLE "nodes" ("id" BIGSERIAL, "code" VARCHAR(20) NOT NULL, "parent_code" VARCHAR(20), "root_id" BIGINT, ` +
			`PRIMARY KEY ("id"), CONSTRAINT "fk_nodes_root_id" FOREIGN KEY ("root_id") REFERENCES "nodes" ("id"))`,
		`CREATE UNIQUE INDEX "uniq_nodes_code" ON "nodes" ("code")`,
		`ALTER TABLE "nodes" ADD CONSTRAINT "fk_nodes_parent_code" FOREIGN KEY ("parent_code") REFERENCES "nodes" ("code")`,
	}
	if !slices.Equal(stmts, want) {
		t.Errorf("got  %q\nwant %q", stmts, want)
	}
}

func TestCompileAlter_PrimaryKey(t *testing.T) {
	composite := func(bp *schema.Blueprint) {
		bp.DropColumn("old_id")
		bp.BigInteger("a").Primary()
		bp.BigInteger("b").Primary()
	}
	id := func(bp *schema.Blueprint) {
		bp.String("name", 10)
		bp.ID()
	}
	for name, c := range map[string]struct {
		g     schema.Grammar
		alter func(bp *schema.Blueprint)
		want  []string
	}{
		"postgres composite": {NewPostgresGrammar(), composite, []string{
			`ALTER TABLE "t" ADD COLUMN "a" BIGINT NOT NULL`,
			`ALTER TABLE "t" ADD COLUMN "b" BIGINT NOT NULL`,
			`ALTER TABLE "t" DROP COLUMN "old_id"`,
			`ALTER TABLE "t" ADD PRIMARY KEY ("a", "b")`,
		}},
		"postgres ID": {NewPostgresGrammar(), id, []string{
			`ALTER TABLE "t" ADD COLUMN "name" VARCHAR(10) NOT NULL`,
			`ALTER TABLE "t" ADD COLUMN "id" BIGSERIAL`,
			`ALTER TABLE "t" ADD PRIMARY KEY ("id")`,
		}},
		"mysql composite": {NewMySQLGrammar(), composite, []string{
			"ALTER TABLE `t` ADD COLUMN `a` BIGINT NOT NULL",
			"ALTER TABLE `t` ADD COLUMN `b` BIGINT NOT NULL",
			"ALTER TABLE `t` DROP COLUMN `old_id`",
			"ALTER TABLE `t` ADD PRIMARY KEY (`a`, `b`)",
		}},
		// MySQL refuses an AUTO_INCREMENT column that is not a key yet.
		"mysql ID": {NewMySQLGrammar(), id, []string{
			"ALTER TABLE `t` ADD COLUMN `name` VARCHAR(10) NOT NULL, " +
				"ADD COLUMN `id` BIGINT UNSIGNED AUTO_INCREMENT NOT NULL, ADD PRIMARY KEY (`id`)",
		}},
	} {
		t.Run(name, func(t *testing.T) {
			bp := schema.NewBlueprint("t")
			c.alter(bp)
			stmts, err := c.g.CompileAlter(bp)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(stmts, c.want) {
				t.Errorf("got  %q\nwant %q", stmts, c.want)
			}
		})
	}
}
