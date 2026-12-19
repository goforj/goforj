package skills

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestMigrationSkillCoversSchemaAPI requires guidance for new constructors, editor operations and modifiers.
func TestMigrationSkillCoversSchemaAPI(t *testing.T) {
	paths, err := filepath.Glob("../../../schema/*.go")
	if err != nil || len(paths) == 0 {
		t.Fatalf("schema sources: %v, %v", paths, err)
	}
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || !fn.Name.IsExported() {
				continue
			}
			name := fn.Name.Name
			if fn.Recv == nil {
				name = "schema." + name
			}
			if !regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`).MatchString(migrations) {
				t.Errorf("describe %s from %s in goforj-migrations", name, path)
			}
		}
	}
}

// TestMigrationSkillExamples renders the actual offline examples so guidance cannot drift from the schema API.
func TestMigrationSkillExamples(t *testing.T) {
	examples := regexp.MustCompile(`(?m)(?:^    [^\n]+\n(?:\n)?)+`).FindAllString(migrations, -1)
	if len(examples) != 4 {
		t.Fatalf("expected parent, child, column and constraint examples, got %d", len(examples))
	}
	for index, table := range []string{"teams", "members"} {
		up, down, ok := strings.Cut(examples[index], "// Down")
		if !ok || strings.Count(examples[index], "s.CreateTable(") != 1 ||
			!strings.Contains(up, fmt.Sprintf("s.CreateTable(%q,\n        schema.ID(\"id\"),", table)) ||
			strings.TrimSpace(down) != fmt.Sprintf("s.DropTable(%q)", table) {
			t.Fatalf("expected a separate reversible migration for %s:\n%s", table, examples[index])
		}
	}
	for _, layout := range []string{
		`schema.ForeignID("team_id").References("teams", "id")`,
		`schema.Timestamp("created_at").CurrentTimestamp(),
    )
    s.UniqueIndex("members",`,
		`s.Index("members", "members_created", "created_at")`,
	} {
		if !strings.Contains(examples[1], layout) {
			t.Fatalf("missing child migration layout %q in:\n%s", layout, examples[1])
		}
	}
	var program strings.Builder
	program.WriteString("package main\nimport \"goforj.dev/schema\"\nfunc main(){\n")
	for _, example := range examples {
		up, down, ok := strings.Cut(example, "// Down")
		if !ok {
			t.Fatal("missing rollback example")
		}
		for _, driver := range []string{"sqlite", "postgres", "mysql", "mariadb"} {
			if driver == "sqlite" && strings.Contains(up, "s.AddForeignKey(") {
				continue
			}
			for _, direction := range []string{up, down} {
				fmt.Fprintf(&program, "if _,err:=schema.Compile(%q,func(s *schema.Editor){\n%s\n});err!=nil{panic(err)}\n", driver, direction)
			}
		}
	}
	program.WriteString("}\n")
	path := filepath.Join(t.TempDir(), "examples.go")
	if err := os.WriteFile(path, []byte(program.String()), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(t.Context(), "go", "run", path).CombinedOutput(); err != nil {
		t.Fatalf("migration examples: %v: %s", err, out)
	}
}
