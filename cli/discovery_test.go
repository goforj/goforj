package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goforj.dev/command"
)

// writeDiscoveryFile builds a source fixture without requiring a module download or a compiler.
func writeDiscoveryFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
}

// TestSourceDiscoveryTracksRegistration checks edits with a stale binary and no runnable App.
func TestSourceDiscoveryTracksRegistration(t *testing.T) {
	t.Chdir(t.TempDir())
	writeSourceApp(t, "app")
	writeSourceApp(t, "admin")
	writeDiscoveryFile(t, "go.mod", "module example.org/sample\n")
	writeDiscoveryFile(t, ".goforj.yml", "project_name: Ledger\n")
	writeDiscoveryFile(t, "app/root.go", "package app\ntype RootCmd struct{ Commands; Ignored `kong:\"-\"` }; type Ignored struct{ Missing External `cmd:\"\"` }")
	writeDiscoveryFile(t, "app/admin/root.go", "package admin\nimport \"goforj.dev/makecmd\"\ntype RootCmd struct{ Policy makecmd.PolicyCmd `cmd:\"\"`; Make makecmd.ControllerCmd `cmd:\"\"`; Private makecmd.JobCmd `cmd:\"\" hidden:\"\"` }")
	writeDiscoveryFile(t, "app/commands.go", "package app\nimport a \"example.org/sample/internal/audit\"\ntype Commands struct{ Ping *a.Ping `cmd:\"\"`; Hidden a.Ping `cmd:\"\" name:\"secret\" hidden:\"\"` }")
	source := "package audit\ntype Ping struct { DryRun bool `aliases:\"preview, simulate\" short:\"d\" help:\"Preview\"`; Token string `hidden:\"\"`; ID string `arg:\"\"` }\nfunc (*Ping) Signature() string {return `name:\"audit:ping\" aliases:\"ping, check\" help:\"Check ledger\"`}\nfunc (*Ping) Help() string{return \"Extra detail\"}"
	writeDiscoveryFile(t, "internal/audit/cmd.go", source)
	writeDiscoveryFile(t, "internal/audit/cmd_test.go", strings.ReplaceAll(source, "audit:ping", "wrong"))
	writeDiscoveryFile(t, "internal/audit/ignored.go", "//go:build ignore\n\n"+strings.ReplaceAll(source, "audit:ping", "ignored"))
	writeDiscoveryFile(t, "bin/app", "#!/bin/sh\ntouch ran\n")
	if err := os.Chmod("bin/app", 0755); err != nil {
		t.Fatal(err)
	}
	if discoverCommands("app").partial {
		t.Fatal("ignored registrations should not require runtime discovery")
	}
	root := &command.Help{}
	for _, tc := range []struct{ words, want []string }{
		{[]string{"audit:"}, []string{"audit:ping"}},
		{[]string{"ping", "--"}, []string{"--dry-run", "--help", "--preview", "--simulate"}},
		{[]string{"chec"}, []string{"check"}},
		{[]string{"check", "--sim"}, []string{"--simulate"}},
		{[]string{"ping", "-d"}, []string{"-d"}},
		{[]string{"secret"}, nil},
		{[]string{"admin", "audit:"}, nil},
		{[]string{"admin", "make:"}, []string{"make:controller", "make:policy"}},
		{[]string{"admin", "make:policy", "--d"}, []string{"--diff", "--dry-run"}},
		{[]string{"admin", "make:controller", "--o"}, []string{"--open", "--output-dir"}},
		{[]string{"admin", "make:controller", "--", ""}, nil},
		{[]string{"help", "admin", "make:"}, []string{"make:controller", "make:policy"}},
		{[]string{"admin", "help", "make:"}, []string{"make:controller", "make:policy"}},
	} {
		if got := completions(root, tc.words, true); !slices.Equal(got, tc.want) {
			t.Errorf("%q = %q, want %q", tc.words, got, tc.want)
		}
	}
	out := captureStdout(t, func() {
		if !printSourceHelp([]string{"ping", "-h"}) {
			t.Error("expected static help")
		}
	})
	for _, want := range []string{"Check ledger", "--dry-run", "Extra detail", "id"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in %s", want, out)
		}
	}
	writeDiscoveryFile(t, "internal/audit/cmd.go", strings.ReplaceAll(source, "audit:ping", "audit:check"))
	out = captureStdout(t, func() { _ = printGeneratedAppHelp([]string{"app"}, appHelpFixtureTimeout) })
	if !strings.Contains(out, "audit:check") || strings.Contains(out, "audit:ping") {
		t.Fatal(out)
	}
	writeDiscoveryFile(t, "app/commands.go", "package app\ntype Commands struct{}")
	if got := completions(root, []string{"audit:"}, true); len(got) > 0 {
		t.Fatal(got)
	}
	for _, path := range []string{"ran", ".env", "bin/admin"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("unexpected %s", path)
		}
	}
}

// TestPartialDiscovery keeps a dynamic registration from hiding its static siblings.
func TestPartialDiscovery(t *testing.T) {
	t.Chdir(t.TempDir())
	writeDiscoveryFile(t, "app/root.go", "package app\ntype RootCmd struct{ Dynamic Cmd `cmd:\"\"`; Ready Cmd `cmd:\"\" name:\"ready\"` };type Cmd struct{};func(Cmd) Signature()string{return compute()}")
	c := discoverCommands("app")
	if !c.partial || len(c.nodes) != 1 || c.nodes[0].Name != "ready" {
		t.Fatalf("%+v", c)
	}
}

// TestBenchmarkDiscoveryParity keeps the CLI independent of Lighthouse's runtime dependencies.
func TestBenchmarkDiscoveryParity(t *testing.T) {
	root, err := os.OpenRoot("..")
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	t.Chdir("..")
	c := sourceCatalog{root: root, packages: make(map[string]map[string]*sourceType)}
	actual := sourceNode(c.sourcePackage("lighthouse/benchmark")["Command"], "")
	got := benchmarkNode()
	if actual == nil || actual.Name != got.Name || actual.Summary != got.Summary || len(actual.Flags) != len(got.Flags) {
		t.Fatal("benchmark metadata changed")
	}
	for i, f := range actual.Flags {
		if f.Name != got.Flags[i].Name || f.Help != got.Flags[i].Help {
			t.Fatalf("flag %d = %s, want %s", i, got.Flags[i].Name, f.Name)
		}
	}
}

// TestTypedSourceDiscovery checks the commands available before an App has a binary.
func TestTypedSourceDiscovery(t *testing.T) {
	t.Chdir(t.TempDir())
	writeSourceApp(t, "app")
	writeDiscoveryFile(t, "app/root.go", `package app

type RootCmd struct { Commands; Unlisted Export }
func (r *RootCmd) CommandList() []command.Definition { return r.Commands.CommandList() }

type Commands struct { Export Export; Ignored Ignored; Internal Internal }
func (c *Commands) CommandList() []command.Definition {
    return []command.Definition{&c.Export, &c.Internal}
}

type Internal struct{}
func (*Internal) Define(s *command.Command) {
    s.Name("private").Summary("Internal")
    s.Hidden()
}

type Ignored struct{}
func (*Ignored) Define(s *command.Command) { s.Name("ignored").Summary("Unused") }

type Export struct { File string; DryRun bool; Token string }
func (c *Export) Define(s *command.Command) {
    s.Name("reports:export").Summary("Export reports").
        Alias("export").Group("reports").
        Description("Write a report to disk.")
    s.Arg(&c.File).Help("File")
    s.Flag(&c.DryRun).Name("preview").Short('p').Alias("check")
    s.Flag(&c.Token).Hidden()
}
`)
	catalog := discoverCommands("app")
	if catalog.partial || len(catalog.nodes) != 1 {
		t.Fatalf("unexpected catalog: %+v", catalog)
	}
	h := catalog.nodes[0]
	if h.Name != "reports:export" || h.Summary != "Export reports" || h.Description != "Write a report to disk." || h.Group != "reports" || len(h.Args) != 1 || h.Args[0].Help != "File" {
		t.Fatalf("unexpected help: %+v", h)
	}
	got := completions(&command.Help{}, []string{"export", "--"}, true)
	if !slices.Equal(got, []string{"--check", "--help", "--preview"}) {
		t.Fatalf("flags: %v", got)
	}
}

// TestTypedSourceRejectsUnresolvedNames keeps completion from advertising a guessed spelling.
func TestTypedSourceRejectsUnresolvedNames(t *testing.T) {
	for _, stmt := range []string{`cmd.Name()`, `cmd.Name(dynamic())`, `cmd.Name("bad name")`, `cmd.Flag(&c.File).Name(dynamic())`} {
		src := `package app
func (c *Export) Define(cmd *command.Command) {
 cmd.Name("export")
 ` + stmt + `
}`
		file, err := parser.ParseFile(token.NewFileSet(), "export.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		if h := typedSource(file.Decls[0].(*ast.FuncDecl), nil); h != nil {
			t.Errorf("%s produced speculative help %+v", stmt, h)
		}
	}
}

// TestTypedSourceValues checks completion before a build, including sensitive input ordering.
func TestTypedSourceValues(t *testing.T) {
	t.Chdir(t.TempDir())
	writeSourceApp(t, "app")
	writeDiscoveryFile(t, "app/root.go", `package app
type RootCmd struct{ Send SendCmd }
func (r *RootCmd) CommandList() []command.Definition { return []command.Definition{&r.Send} }
func (c *SendCmd) Define(cmd *command.Command) {
 cmd.Name("send").Summary("Send a file").Example("Send a CSV", "forj send --format csv")
 cmd.Flag(&c.Format).Short('f').Alias("output").In("csv","json","unsafe value")
 cmd.Flag(&c.DryRun)
 cmd.Flag(&c.HTTP2Port)
 cmd.Flag(&c.Verbose).Counter().Short('v')
 cmd.Flag(&c.Color).Negatable().Name("colour")
 cmd.Flag(&c.Token).In("redacted").Sensitive()
 cmd.Flag(&c.Secret).Sensitive().In("redacted")
 cmd.Flag(&c.Private).In("redacted").Hidden()
 cmd.Arg(&c.Paths).In("one","two")
}`)
	writeDiscoveryFile(t, "app/send.go", `package app
type SendCmd struct { Format,Token,Secret,Private string; DryRun,Color bool; HTTP2Port,Verbose int; Paths []string }`)
	for _, tc := range []struct{ words, want []string }{
		{[]string{"--format", ""}, []string{"csv", "json"}},
		{[]string{"--dry-run", "--output", "j"}, []string{"json"}},
		{[]string{"--format=c"}, []string{"--format=csv"}},
		{[]string{"-f", "j"}, []string{"json"}},
		{[]string{"-vv", "--format", "c"}, []string{"csv"}},
		{[]string{"--http"}, []string{"--http-2-port"}},
		{[]string{"--no-"}, []string{"--no-colour"}},
		{[]string{"--token", ""}, nil},
		{[]string{"--secret", ""}, nil},
		{[]string{"--private", ""}, nil},
		{[]string{"one", "t"}, []string{"two"}},
	} {
		if got := completions(&command.Help{}, append([]string{"send"}, tc.words...), true); !slices.Equal(got, tc.want) {
			t.Errorf("%q: got %q, want %q", tc.words, got, tc.want)
		}
	}
	out := captureStdout(t, func() {
		if !printSourceHelp([]string{"send", "--help"}) {
			t.Fatal("no help")
		}
	})
	if strings.Contains(out, "redacted") || !strings.Contains(out, "forj send --format csv") || !strings.Contains(out, "[csv, json, unsafe value]") {
		t.Fatal(out)
	}
}
