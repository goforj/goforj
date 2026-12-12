package forj

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"charm.land/bubbletea/v2"
	"goforj.dev/project"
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
	const app = `┏ Dev URLs · app/frontend
┃ Frontend → http://localhost:5174/ · hot reload
┗ Go App   → http://localhost:3000 · embedded frontend
`
	const admin = `┏ Dev URLs · admin/frontend
┃ Frontend → http://localhost:5175/ · hot reload
┗ Go App   → http://localhost:3100 · embedded frontend
`
	if got := stripANSI(out.String()); got != app+admin {
		t.Fatalf("URL announcements:\n%s", got)
	}
	out.Reset()
	servers.update(devFrontendEvent{defaultUI, "http://localhost:5174/"}, &out)
	if out.Len() != 0 {
		t.Fatal("duplicate URL announcement")
	}
	servers.update(devFrontendEvent{adminUI, ""}, io.Discard)
	servers.printURLs(&out, &project.Config{})
	stopped := strings.Replace(admin, "http://localhost:5175/", "Unavailable", 1)
	if got := stripANSI(out.String()); got != stopped+app {
		t.Fatalf("current URLs:\n%s", got)
	}
	var request devShellCommandRequest
	m := devBubbleModel{helpVisible: true, requestCommand: func(req devShellCommandRequest) { request = req }}
	next, _ := m.Update(tea.KeyPressMsg{Code: 'u', Text: "u"})
	if !request.ShowURLs || next.(devBubbleModel).helpVisible {
		t.Fatal("Show URLs did not dismiss help and request current URLs")
	}
}

// TestViteFrontendOnly avoids advertising the default App for a separately configured SPA.
func TestViteFrontendOnly(t *testing.T) {
	t.Setenv("ADMIN_APP_URL", "")
	servers := devViteServers{urls: make(map[devFrontend]string)}
	var out bytes.Buffer
	servers.update(devFrontendEvent{devFrontend{"admin", "dashboard"}, "https://localhost:5174/ui/"}, &out)
	const want = `┏ Dev URLs · admin/dashboard
┗ Frontend → https://localhost:5174/ui/ · hot reload
`
	if got := stripANSI(out.String()); got != want {
		t.Fatalf("frontend-only URLs:\n%s", got)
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

// TestViteBanner keeps discovery independent of pipe boundaries and removes duplicate startup output.
func TestViteBanner(t *testing.T) {
	var out bytes.Buffer
	var urls []string
	writer := &devwatchWriter{out: &out, watcher: "app/frontend Vite", consumeLine: consumeViteBanner(func(url string) { urls = append(urls, url) })}
	for _, part := range []string{
		"Port 5173 is in use, trying another one...\r\n",
		"\r\n  \x1b[32mVITE v8.4.1\x1b[0m  ready in \x1b[1m207 ms\x1b[0m\r\n\r\n",
		"  ➜  Local:   http://localhost:\x1b[1m51",
		"74\x1b[0m/ui/\n  ➜  Network: http://192.0.2.1:5174/ui/  en0\n\n",
		"[vite] hmr update /src/App.vue\n\nNetwork: connection failed\n",
		"Port 5174 is in use, trying another one...\n",
		"  VITE v8.4.1  staging  ready in 90 ms\n\nLocal: http://localhost:5175/\n",
		"  ➜  Network: use --host to expose\n\n",
		"[vite] plugin warning\nLocal: http://\n",
	} {
		if _, err := io.WriteString(writer, part); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(urls, ","); got != "http://localhost:5174/ui/,http://localhost:5175/" {
		t.Fatalf("discovered URLs: %s", got)
	}
	const want = "Port 5173 is in use, trying another one...\n[vite] hmr update /src/App.vue\n\nNetwork: connection failed\nPort 5174 is in use, trying another one...\n[vite] plugin warning\nLocal: http://\n"
	if got := out.String(); got != want {
		t.Fatalf("stdout = %q, want %q", got, want)
	}
}

// TestViteProcessExit verifies the selected App owns its child, stdout discovery, and failure diagnostics.
func TestViteProcessExit(t *testing.T) {
	t.Setenv("FORJ_APP", "admin")
	bin := t.TempDir()
	script := `#!/bin/sh
echo "  VITE v8.4.1  ready in 207 ms"
echo "  ➜  Network: http://192.0.2.1:5199/  en0"
echo "runtime output"
echo "plugin error" >&2
exit 7
`
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var output, diagnostics bytes.Buffer
	controller, err := newDevWatcherController(nil, nil, &output, &diagnostics, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { controller.stop(time.Second) })
	spas := map[string]project.DevSPA{"ui": {Path: bin, Vite: true}, "embedded": {Path: bin}}
	config := &project.Config{Dev: project.DevConfig{Apps: map[string]project.DevApp{"admin": {SPAs: spas}, "app": {SPAs: spas}}}}
	r := devWatcherRuntime{session: &devWatchSession{config: config}, controller: controller}
	servers := r.startViteServers()
	close(servers.appStarted)
	for _, want := range []string{"http://192.0.2.1:5199/", ""} {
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
	if output.String() != "runtime output\n" {
		t.Fatalf("unexpected Vite stdout: %q", output.String())
	}
	if !strings.Contains(diagnostics.String(), "plugin error") || !strings.Contains(diagnostics.String(), "admin/ui Vite stopped") || !strings.Contains(diagnostics.String(), "7") {
		t.Fatal(diagnostics.String())
	}
}

// TestStarterViteExecutable protects custom npm hooks and config from the direct launcher.
func TestStarterViteExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("npm owns Windows shims")
	}
	for _, kit := range []string{"vue", "react"} {
		t.Run(kit, func(t *testing.T) {
			dir := t.TempDir()
			for _, file := range []string{"package.json", "vite.config.ts", "goforj.env.ts"} {
				data, err := templatesFS.ReadFile("starter-kits/" + kit + "/frontend/" + file)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, file), data, 0644); err != nil {
					t.Fatal(err)
				}
			}
			if starterViteExecutable(dir) != "" {
				t.Fatal("missing executable selected")
			}
			bin := filepath.Join("node_modules", ".bin", "vite")
			if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, bin)), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, bin), []byte("#!/bin/sh\n"), 0755); err != nil {
				t.Fatal(err)
			}
			if starterViteExecutable(dir) != bin {
				t.Fatal("expected local Vite")
			}
			for _, file := range []string{".npmrc", "vite.config.js", "vite.config.ts", "package.json"} {
				t.Run(file, func(t *testing.T) {
					path := filepath.Join(dir, file)
					orig, err := os.ReadFile(path)
					if err == nil {
						defer os.WriteFile(path, orig, 0644)
					} else {
						defer os.Remove(path)
					}
					if err := os.WriteFile(path, []byte(`{"scripts":{"predev":"setup","dev":"vite"}}`), 0644); err != nil {
						t.Fatal(err)
					}
					if starterViteExecutable(dir) != "" {
						t.Fatal("custom startup bypassed npm")
					}
				})
			}
		})
	}
}
