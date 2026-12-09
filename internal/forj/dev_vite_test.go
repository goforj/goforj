package forj

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/bubbletea/v2"
	"github.com/goforj/goforj/project"
	"gopkg.in/yaml.v3"
)

// TestViteServerURL checks the local address printed by Vite when a preferred port is busy.
func TestViteServerURL(t *testing.T) {
	for line, want := range map[string]string{
		"  ➜  Local:   \x1b[36mhttp://localhost:\x1b[1m5174\x1b[0m/": "http://localhost:5174/",
		"Local: https://[::1]:5175/dashboard/":                       "https://[::1]:5175/dashboard/",
		"Network: http://192.0.2.1:5173/   en0":                      "http://192.0.2.1:5173/",
		"Network: use --host to expose":                              "",
		"Port 5173 is in use, trying another one...":                 "",
		"Local: http://":                     "",
		"Local: ://":                         "",
		"Local: ftp://localhost/":            "",
		"Local: http://user:pass@localhost/": "",
		"Local: http://localhost/ extra":     "",
	} {
		if got := viteServerURL(line); got != want {
			t.Errorf("viteServerURL(%q) = %q, want %q", line, got, want)
		}
	}
}

// TestViteShowURLs lists live servers by App and removes expired addresses on process exit.
func TestViteShowURLs(t *testing.T) {
	t.Setenv("APP_URL", "http://localhost:3000")
	t.Setenv("ADMIN_APP_URL", "http://localhost:3100")
	defaultUI := devFrontend{"app", "frontend"}
	adminUI := devFrontend{"admin", "frontend"}
	servers := devViteServers{urls: map[devFrontend]string{defaultUI: "", adminUI: ""}}
	var out bytes.Buffer
	servers.update(devFrontendEvent{defaultUI, "http://localhost:5174/"}, &out)
	servers.update(devFrontendEvent{adminUI, "http://localhost:5175/"}, &out)
	if want := "app/frontend    Frontend (hot reload)       http://localhost:5174/\n" +
		"app             Go App (embedded frontend)  http://localhost:3000\n" +
		"admin/frontend  Frontend (hot reload)       http://localhost:5175/\n" +
		"admin           Go App (embedded frontend)  http://localhost:3100\n"; out.String() != want {
		t.Fatalf("URL columns:\n%s\nwant:\n%s", out.String(), want)
	}
	out.Reset()
	servers.update(devFrontendEvent{defaultUI, "http://localhost:5174/"}, &out)
	if out.Len() != 0 {
		t.Fatal("duplicate URL announcement")
	}
	servers.update(devFrontendEvent{adminUI, ""}, io.Discard)
	servers.printURLs(&out, &project.Config{})
	if want := "admin/frontend  Frontend (hot reload)       Unavailable\n" +
		"admin           Go App (embedded frontend)  http://localhost:3100\n" +
		"app/frontend    Frontend (hot reload)       http://localhost:5174/\n" +
		"app             Go App (embedded frontend)  http://localhost:3000\n"; out.String() != want {
		t.Fatalf("URL columns:\n%s\nwant:\n%s", out.String(), want)
	}
	var request devShellCommandRequest
	m := devBubbleModel{helpVisible: true, requestCommand: func(req devShellCommandRequest) { request = req }}
	next, _ := m.Update(tea.KeyPressMsg{Code: 'u', Text: "u"})
	if !request.ShowURLs || next.(devBubbleModel).helpVisible {
		t.Fatal("Show URLs did not dismiss help and request current URLs")
	}
}

// TestViteSPAConfiguration preserves the production build while transferring frontend file watching to Vite.
func TestViteSPAConfiguration(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		spa := project.DevSPA{Path: "./cmd/app/frontend", Vite: enabled}
		data, err := yaml.Marshal(spa)
		if err != nil {
			t.Fatal(err)
		}
		var loaded project.DevSPA
		if err := yaml.Unmarshal(data, &loaded); err != nil {
			t.Fatal(err)
		}
		watcher, err := compileStructuredSPA(project.DefaultApp(), "frontend", loaded, nil)
		if err != nil {
			t.Fatal(err)
		}
		if watcher.WatchChanges == enabled || watcher.Command.Shell != generatedFrontendSPABuildCommand {
			t.Fatalf("vite=%t: unexpected build watcher %#v", enabled, watcher)
		}
	}
	replaced := project.DevSPA{Vite: true}
	if err := yaml.Unmarshal([]byte("./ui"), &replaced); err != nil || replaced.Vite || replaced.Path != "./ui" {
		t.Fatalf("legacy SPA after reload = %#v, error = %v", replaced, err)
	}
}

// TestViteProcessExit verifies the selected App owns its child, stdout discovery, and failure diagnostics.
func TestViteProcessExit(t *testing.T) {
	t.Setenv("FORJ_APP", "admin")
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf 'Local: http://localhost:5199/\\n'\nexit 7\n"
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var diagnostics bytes.Buffer
	controller, err := newDevWatcherController(nil, nil, io.Discard, &diagnostics, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { controller.stop(time.Second) })
	spas := map[string]project.DevSPA{"ui": {Path: bin, Vite: true}, "embedded": {Path: bin}}
	config := &project.Config{Dev: project.DevConfig{Apps: map[string]project.DevApp{"admin": {SPAs: spas}, "app": {SPAs: spas}}}}
	r := devWatcherRuntime{session: &devWatchSession{config: config}, controller: controller}
	servers := r.startViteServers()
	for _, want := range []string{"http://localhost:5199/", ""} {
		select {
		case event := <-servers.events:
			if event.frontend != (devFrontend{"admin", "ui"}) || event.url != want {
				t.Fatalf("unexpected frontend event %#v, want URL %q", event, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("waiting for frontend URL %q", want)
		}
	}
	controller.stop(time.Second)
	if !strings.Contains(diagnostics.String(), "admin/ui Vite stopped") || !strings.Contains(diagnostics.String(), "7") {
		t.Fatal(diagnostics.String())
	}
}
