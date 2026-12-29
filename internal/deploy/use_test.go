package deploy

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
)

// TestUseTargets lists bindings without loading App settings or reaching any host.
func TestUseTargets(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", "")
	t.Setenv("APP_ENV", "staging")
	var out strings.Builder
	if err := listTargets(&out); err != nil || !strings.Contains(out.String(), "forj deploy") {
		t.Fatalf("empty checkout: %s (%v)", out.String(), err)
	}
	if err := os.WriteFile("forj.deploy.yml", []byte(deploymentFixture), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := listTargets(&out); err != nil || !strings.Contains(out.String(), "forj ps") || strings.Contains(out.String(), "forj deploy") {
		t.Fatalf("bundle: %s (%v)", out.String(), err)
	}
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"qa-us", "qa-eu", "broken", "ignored_name"} {
		body := strings.Replace(deploymentFixture, "shop-prod", "shop-"+name, 1) + "host: ops@" + name + "\n"
		if name == "broken" {
			body = "apps: ["
		}
		if err := os.WriteFile("deploy/"+name+".yml", []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if name == "qa-us" {
			out.Reset()
			if err := listTargets(&out); err != nil || !strings.Contains(out.String(), "Open a console with forj use qa-us") {
				t.Fatalf("single target needs a runnable command: %s (%v)", out.String(), err)
			}
		}
	}
	out.Reset()
	if err := listTargets(&out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Check deploy/broken.yml", "shop-qa-eu", "ops@qa-eu", "shop-qa-us", "ops@qa-us", "forj use TARGET"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "ignored_name") || strings.Index(out.String(), "qa-eu") > strings.Index(out.String(), "qa-us") {
		t.Fatalf("unexpected targets: %s", out.String())
	}
	t.Setenv("CI", "true")
	if err := (&UseCmd{Target: "qa-eu"}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "forj use qa-eu ps") {
		t.Fatalf("expected noninteractive guidance: %v", err)
	}
	if os.Getenv("APP_ENV") != "staging" {
		t.Fatal("selecting a target changed the App environment")
	}
	if _, err := selectTarget("../qa-us", nil); err == nil {
		t.Fatal("accepted a path outside the target directory")
	}
}

// TestUsePinsDocker refuses a renamed SSH destination or a changed daemon before running Compose.
func TestUsePinsDocker(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	if err := os.WriteFile("docker", []byte("#!/bin/sh\ntest \"$1\" = info || exit 42\necho \"$DAEMON\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	d := selectedDeployment{composeDeployment: composeDeployment{Binding: compose.Binding{Project: "shop", Files: []string{"compose.yml"}}}, prefix: "forj use qa-eu", args: []string{"ps"}}
	t.Setenv("DAEMON", "")
	if _, err := d.pinTarget(t.Context()); err == nil || !strings.Contains(err.Error(), "cannot verify") {
		t.Fatalf("accepted an empty Docker ID: %v", err)
	}
	t.Setenv("DAEMON", "first")
	pinned, err := d.pinTarget(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DAEMON", "second")
	if cmd, err := d.dispatch(t.Context(), io.Discard, pinned, nil); cmd != nil || err == nil || !strings.Contains(err.Error(), "daemon differs") {
		t.Fatalf("changed daemon: %v, %v", cmd, err)
	}
}

// TestUsePinsRelease prevents the console from adopting a new release during confirmation.
func TestUsePinsRelease(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", "")
	if err := os.MkdirAll(filepath.Dir(releaseHistoryPath), 0700); err != nil {
		t.Fatal(err)
	}
	binding, err := compose.ParseBinding([]byte(deploymentFixture))
	if err != nil {
		t.Fatal(err)
	}
	d := selectedDeployment{composeDeployment: composeDeployment{Binding: binding, generated: true}, saved: true, prefix: "forj use production"}
	if _, err := d.pinTarget(t.Context()); err == nil || !strings.Contains(err.Error(), "forj deploy first") {
		t.Fatalf("console accepted missing history: %v", err)
	}
	release := deploymentRelease{Project: binding.Project, Daemon: "same", Revision: "new"}
	if err := (deploymentHistory{}).record(release); err != nil {
		t.Fatal(err)
	}
	release.Revision = "old"
	for _, op := range []string{"ps", "restart", "down", "about"} {
		d.args = []string{op}
		if cmd, err := d.dispatch(t.Context(), io.Discard, &release, nil); cmd != nil || err == nil || !strings.Contains(err.Error(), "saved release changed") {
			t.Errorf("%s ignored changed history: %v, %v", op, cmd, err)
		}
	}
	d.args = []string{"deploy"}
	if cmd, err := d.dispatch(t.Context(), io.Discard, nil, nil); cmd != nil || err == nil || !strings.Contains(err.Error(), "Run forj deploy from the Project root") {
		t.Errorf("rebuilding from a generated source target should be rejected: %v, %v", cmd, err)
	}
}

// TestConsoleCommands limits prompt-free App calls to explicit inspection forms.
func TestConsoleCommands(t *testing.T) {
	binding, err := compose.ParseBinding([]byte(deploymentFixture + "  down: {service: reports, binary: /reports}\n"))
	if err != nil {
		t.Fatal(err)
	}
	s := consoleSession{selectedDeployment: selectedDeployment{composeDeployment: composeDeployment{Binding: binding}, saved: true}, target: "production", host: "ops@host"}
	for _, tc := range []struct {
		line string
		safe bool
	}{
		{"about", true}, {"app about --json", true}, {"admin about", true}, {"admin --help", true},
		{"help admin about", true}, {"app route:list -h", true}, {"migrate --help", true},
		{"-- down route:list", true}, {"migrate --dry-run", true}, {"admin migrate", false}, {"migrate --dry-run --force", false},
		{"app about --change", false}, {"purge --help", false}, {"-- down destroy", false}, {"admin ps", false},
	} {
		app, args, err := s.invocation(strings.Fields(tc.line))
		if err != nil || app == "" || appInspection(args) != tc.safe {
			t.Errorf("unexpected inspection policy for %q: %s %v (%v)", tc.line, app, args, err)
		}
	}
	for _, line := range []string{"use qa-us", "forj deploy", "deploy:rollback", "-- missing about", "down && ps", "app"} {
		if err := s.execute(t.Context(), line); err == nil || errors.Is(err, errConsoleExit) {
			t.Errorf("accepted %q: %v", line, err)
		}
	}
	if err := s.execute(t.Context(), "exit"); !errors.Is(err, errConsoleExit) {
		t.Fatalf("exit: %v", err)
	}
}

// TestConsolePromptAndCompletion keeps the target visible and completion independent of Docker.
func TestConsolePromptAndCompletion(t *testing.T) {
	t.Setenv("PATH", "")
	t.Setenv("NO_COLOR", "1")
	binding, err := compose.ParseBinding([]byte(deploymentFixture))
	if err != nil {
		t.Fatal(err)
	}
	s := consoleSession{selectedDeployment: selectedDeployment{composeDeployment: composeDeployment{Binding: binding}, saved: true}, target: "production", host: "ops@host"}
	if got := s.prompt(); got != "[production] shop-prod · ops@host > " {
		t.Fatal(got)
	}
	s.Project = "shop-production"
	if got := s.prompt(); got != "[production] shop · ops@host > " || s.Project != "shop-production" {
		t.Fatalf("generated prompt %q, Compose project %q", got, s.Project)
	}
	s.saved = false
	if got := s.prompt(); got != "[production] shop-production · ops@host > " {
		t.Fatalf("custom Compose project was shortened: %q", got)
	}
	s.saved = true
	t.Setenv("TERM", "xterm")
	t.Setenv("NO_COLOR", "")
	if !strings.Contains(s.prompt(), "\x1b[1;31m[production]\x1b[0m") {
		t.Fatal(s.prompt())
	}
	s.target = "qa-eu"
	if !strings.Contains(s.prompt(), "\x1b[1;33m[qa-eu]\x1b[0m") {
		t.Fatal(s.prompt())
	}
	for input, want := range map[string]string{
		"ex":                "exit ",
		"forj ab":           "forj about ",
		"admin ab":          "admin about ",
		"logs st":           "logs staff ",
		"deploy":            "deploy",
		"logs --fo":         "logs --follow ",
		"logs -f st":        "logs -f staff ",
		"forj logs -f st":   "forj logs -f staff ",
		"logs api st":       "logs api staff ",
		"logs --tail 10 st": "logs --tail 10 staff ",
		"logs --tail=10 st": "logs --tail=10 staff ",
		"logs --tail st":    "logs --tail st",
		"logs --since st":   "logs --since st",
		"up --scale st":     "up --scale st",
		"logs staff st":     "logs staff st",
		"logs --invalid st": "logs --invalid st",
		"unknown st":        "unknown st",
	} {
		got, pos, ok := s.complete(input, len(input), '\t')
		if !ok || got != want || pos != len(want) {
			t.Errorf("%q completed to %q, position %d, handled %t", input, got, pos, ok)
		}
	}
	if _, _, ok := s.complete("about", 1, '\t'); ok {
		t.Fatal("completed in the middle of a word")
	}
}
