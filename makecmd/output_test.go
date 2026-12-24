package makecmd

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"goforj.dev/console"
	"goforj.dev/makecmd/internal/makertest"
)

// TestQueueOutput checks that regeneration guidance matches the file the maker actually edited.
func TestQueueOutput(t *testing.T) {
	t.Chdir(t.TempDir())
	previous := console.Default()
	t.Cleanup(func() { console.SetDefault(previous) })
	var out bytes.Buffer
	console.SetDefault(console.New(console.Config{Stdout: &out, Color: console.ColorNever, Width: 100}))
	for _, path := range []string{".env", "fixture.env"} {
		writeQueueEnv(t, path, "# Queue\nQUEUE_DRIVER=workerpool\n")
		cmd := QueueCmd{Name: "reports", Workers: 2, EnvFile: path}
		for _, step := range []string{"create", "repeat", "preview", "remove"} {
			out.Reset()
			cmd.Remove = step == "preview" || step == "remove"
			cmd.DryRun = step == "preview"
			if err := cmd.Run(); err != nil {
				t.Fatal(err)
			}
			want := path == ".env" && (step == "create" || step == "remove")
			if strings.Contains(out.String(), "forj generate") != want || strings.Contains(out.String(), "\x1b") {
				t.Errorf("%s %s: %q", path, step, out.String())
			}
			if step == "create" && !strings.Contains(out.String(), "  Configured  Queue reports\n\n  File") {
				t.Errorf("summary %q", out.String())
			}
		}
	}
}

// TestControllerAccessOutput points developers at the active App without changing the mount.
func TestControllerAccessOutput(t *testing.T) {
	previous := console.Default()
	t.Cleanup(func() { console.SetDefault(previous) })
	var out bytes.Buffer
	console.SetDefault(console.New(console.Config{Stdout: &out, Color: console.ColorNever, Width: 200}))
	for _, tc := range []struct {
		group    string
		declared bool
	}{
		{"api.With(RequireDeclaration)", true},
		{"api.With(requireAuth)", false},
	} {
		t.Run(tc.group, func(t *testing.T) {
			t.Chdir(t.TempDir())
			t.Setenv("FORJ_APP", "reports")
			makertest.WriteFile(t, "go.mod", "module example.com/myapp\n\ngo 1.24\n")
			makertest.WriteFile(t, "app/reports/wire/inject_http_controllers_app.go", `package wire
import "github.com/goforj/wire"

var appHttpControllerSet = wire.NewSet(
)
`)
			makertest.WriteFile(t, "app/reports/routes.go", `package reportsapp
import "goforj.dev/web"

func ProvideRoutes(hello *hello.Controller) DeclaredRoutes {
	var routes web.RouteMap
	api := routes.Group("/api/v1")
	member := `+tc.group+`
	member.Mount(hello.Routes())
	return routes.Groups()
}
`)
			out.Reset()
			cmd := ControllerCmd{Name: "articles", OutputDir: defaultControllerOutputDir, NoOpen: true}
			if err := cmd.Run(); err != nil {
				t.Fatal(err)
			}
			for _, hint := range []string{"New mounts skip RequireDeclaration", filepath.Join("app", "reports", "authorization_http.go")} {
				if strings.Contains(out.String(), hint) != tc.declared {
					t.Errorf("unexpected guidance for %s: %q", tc.group, out.String())
				}
			}
			makertest.AssertContains(t, "app/reports/routes.go", []string{"api.Mount(articlesController.Routes())", "member.Mount(hello.Routes())"})
			out.Reset()
			if err := cmd.Run(); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out.String(), "New mounts") {
				t.Errorf("reported a new mount on a repeat: %q", out.String())
			}
		})
	}
}

// TestMakerDetailsKeepsPathsCopyable protects the file path from hard line breaks.
func TestMakerDetailsKeepsPathsCopyable(t *testing.T) {
	t.Parallel()
	c := console.New(console.Config{Width: 30, Color: console.ColorNever})
	path := "migrations/app/default/2026_01_01_000000_create_widgets.go"
	rows := []console.KeyValue{makerDetail("File", path), makerDetail("Connection", "default")}
	control := makerDetail("File", path+"\r")
	for _, tc := range []struct {
		rows []console.KeyValue
		want string
	}{
		{nil, ""},
		{[]console.KeyValue{control}, c.RenderKeyValues(control)},
		{rows[:1], "  File\n    " + path},
		{rows, "  File\n    " + path + "\n  Connection  default"},
		{rows[1:], "  Connection  default"},
	} {
		if got := makerDetails(c, tc.rows); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}
