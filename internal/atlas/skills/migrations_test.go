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
	examples := regexp.MustCompile("(?m)(?:^    [^\\n]+\\n)+").FindAllString(migrations, -1)
	if len(examples) != 3 {
		t.Fatalf("expected table, column and constraint examples, got %d", len(examples))
	}
	var program strings.Builder
	program.WriteString("package main\nimport \"goforj.dev/schema\"\nfunc main(){\n")
	for index, example := range examples {
		up, down, ok := strings.Cut(example, "// Down")
		if index == 0 {
			down = `s.DropTable("members")`
		} else if !ok {
			t.Fatal("missing rollback example")
		}
		for _, driver := range []string{"sqlite", "postgres", "mysql", "mariadb"} {
			if index == 2 && driver == "sqlite" {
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
