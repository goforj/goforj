package forj

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"goforj.dev/internal/compose"
	"goforj.dev/project"
)

// optionalServiceFixture keeps the real generated Compose model but replaces the container runtime.
func optionalServiceFixture(t *testing.T, script string) *project.Config {
	t.Helper()
	config, _ := devStarterFixture(t)
	components := project.Components{Docker: true, DatabaseMySQL: true, Grafana: true, Observability: true}
	config.Render.Components = components
	config.Dev.Pre = append([]project.DevTask{{Name: "Run Docker Compose", Cmd: "docker-compose up -d"}}, config.Dev.Pre...)
	t.Setenv("COMPOSE_PROFILES", "mailpit,victoriametrics,grafana,mysql")
	t.Setenv("DB_DRIVER", "mysql")
	t.Setenv("DB_DATABASE", "test")
	for _, key := range []string{"COMPOSE_FILE", "COMPOSE_ENV_FILES", "COMPOSE_DISABLE_ENV_FILE", "COMPOSE_REMOVE_ORPHANS"} {
		t.Setenv(key, "")
	}
	generated, err := compose.RenderDevelopment(components)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("docker-compose.yml", generated, 0600); err != nil {
		t.Fatal(err)
	}
	tools := filepath.SplitList(os.Getenv("PATH"))[0]
	if err := os.WriteFile(filepath.Join(tools, "docker-compose"), []byte("#!/bin/sh\nset -e\n"+script), 0755); err != nil {
		t.Fatal(err)
	}
	return config
}

// TestOptionalComposeStartup proves a blocked Loki cannot hold the app ready stamp or outlive dev.
func TestOptionalComposeStartup(t *testing.T) {
	config := optionalServiceFixture(t, `
test "$COMPOSE_PROFILES" = mailpit,victoriametrics,grafana,mysql
case "$1" in
 up) echo up >> calls; echo $$ > loki; exec sleep 30 ;;
 ps) test "$*" = "ps --status running -q mysql"
     test -f loki || exit 0
     if [ ! -f creating ]; then touch creating; exit 0; fi
     touch running; echo db-container ;;
 exec) test -f running; echo exec >> calls; cat >/dev/null ;;
 *) exit 1 ;;
esac`)
	tools := filepath.SplitList(os.Getenv("PATH"))[0]
	if err := os.WriteFile(filepath.Join(tools, "forj"), []byte("#!/bin/sh\nmkdir -p bin && echo app > bin/app\n"), 0755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	prep := newDevDatabasePreparation(ctx, config)
	prep.initial = &devInitialLaunch{}
	services := &prep.initial.services
	defer services.stop()
	var output strings.Builder
	built, err := prepareDevStartup(prep, config.Dev.Pre, &output, io.Discard, nil)
	if !built || err != nil {
		t.Fatalf("startup built=%v err=%v", built, err)
	}
	plain := stripANSI(output.String())
	if strings.Count(plain, "┏ Run Docker Compose") != 1 || !strings.Contains(plain, "┗ ↗ 9 services starting in the background") {
		t.Fatalf("missing or repeated background service summary: %q", output.String())
	}
	if _, err := os.Stat("bin/.app.ready"); err != nil {
		t.Fatal(err)
	}
	if err := prep.prepare(io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile("calls"); err != nil || string(got) != "up\nexec\n" {
		t.Fatalf("Compose commands %q, err=%v", got, err)
	}
	data, err := os.ReadFile("loki")
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || !isProcessRunning(pid) {
		t.Fatal("Compose did not remain in flight during database setup")
	}
	cancel()
	services.stop()
	if isProcessRunning(pid) {
		t.Fatal("Compose process survived shutdown")
	}
	if services.err != nil {
		t.Fatal("cancellation reported as a service failure")
	}
}

// TestComposeFailurePolicy lets a running database survive an unrelated service failure.
func TestComposeFailurePolicy(t *testing.T) {
	config := optionalServiceFixture(t, `
if [ "$1" = ps ]; then
 if [ -f started ] && [ "$DB_RUNNING" = yes ]; then echo db-container; fi
 exit 0
fi
touch started
echo "port in use" >&2
exit 1`)
	for _, running := range []string{"yes", "no"} {
		t.Setenv("DB_RUNNING", running)
		var services devBackgroundServices
		defer services.stop()
		if err := services.run(t.Context(), config, config.Dev.Pre[:1], io.Discard, nil); err != nil {
			t.Fatal(err)
		}
		select {
		case <-services.done:
		case <-time.After(5 * time.Second):
			t.Fatal("missing Compose completion")
		}
		if services.err == nil || !strings.Contains(services.err.Error(), "port in use") {
			t.Fatalf("lost Compose failure: %v", services.err)
		}
		if err := services.waitForDatabase(t.Context(), "mysql"); (err == nil) != (running == "yes") || (err != nil && err != services.err) {
			t.Fatalf("running=%s, err=%v", running, err)
		}
	}
}

// TestComposeGroupSelection prevents custom Compose models from inheriting generated dependency assumptions.
func TestComposeGroupSelection(t *testing.T) {
	config := optionalServiceFixture(t, `if [ -f existing ]; then echo old-container; fi`)
	check := func(profiles, wantRequired, wantOptional string) {
		t.Helper()
		t.Setenv("COMPOSE_PROFILES", profiles)
		required, optional := devComposeGroups(t.Context(), config)
		if required != wantRequired || optional != wantOptional {
			t.Fatalf("%s selected %q and %q", profiles, required, optional)
		}
	}
	check("redis,mysql,grafana", "redis,mysql", "grafana")
	check("mailpit", "", "mailpit")
	check("mysql", "", "mysql")
	check("mysql,grafana", "", "mysql,grafana")
	if err := os.WriteFile("existing", nil, 0600); err != nil {
		t.Fatal(err)
	}
	check("mysql,grafana", "mysql", "grafana")
	if err := os.Remove("existing"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DB_DRIVER", "sqlite")
	check("mysql,grafana", "mysql", "grafana")
	t.Setenv("DB_DRIVER", "mysql")
	check("*,grafana", "", "")
	check("stale,mailpit", "", "")
	check("postgres,mailpit", "", "")
	t.Setenv("COMPOSE_REMOVE_ORPHANS", "true")
	check("mysql,grafana", "", "")
	t.Setenv("COMPOSE_REMOVE_ORPHANS", "")
	t.Setenv("COMPOSE_FILE", "custom.yml")
	check("grafana", "", "")
	t.Setenv("COMPOSE_FILE", "")
	for _, file := range []string{"docker-compose.override.yaml", "docker-compose.yml"} {
		if err := os.WriteFile(file, []byte("services: {}"), 0600); err != nil {
			t.Fatal(err)
		}
		check("grafana", "", "")
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
}

// TestComposeBeforeGenerator preserves the full service set for custom post-migration tasks.
func TestComposeBeforeGenerator(t *testing.T) {
	config := optionalServiceFixture(t, `echo "$COMPOSE_PROFILES" > selected; exit 1`)
	config.Dev.AutoMigrate = true
	config.Dev.Pre = []project.DevTask{config.Dev.Pre[0], {Name: "Generate reports", Cmd: "./bin/app reports:generate"}}
	initial := &devInitialLaunch{}
	defer initial.services.stop()
	if err := runDevInitialLifecycle(t.Context(), config, io.Discard, io.Discard, initial, nil); err == nil {
		t.Fatal("expected Compose failure before migration")
	}
	if got, err := os.ReadFile("selected"); err != nil || strings.TrimSpace(string(got)) != os.Getenv("COMPOSE_PROFILES") {
		t.Fatalf("generator setup received profiles %q, err=%v", got, err)
	}
}

// TestOptionalComposeMessage keeps single-service and unavailable counts readable.
func TestOptionalComposeMessage(t *testing.T) {
	optionalServiceFixture(t, "exit 0")
	if got := stripANSI(backgroundComposeMessage("mailpit")); got != "↗ 1 service starting in the background" {
		t.Fatal(got)
	}
	if err := os.Remove("docker-compose.yml"); err != nil {
		t.Fatal(err)
	}
	if got := stripANSI(backgroundComposeMessage("mailpit")); got != "↗ Services starting in the background" {
		t.Fatal(got)
	}
}

// TestBackgroundOnlyComposeBlock avoids a foreground completion time when no services block startup.
func TestBackgroundOnlyComposeBlock(t *testing.T) {
	config := optionalServiceFixture(t, "exit 0")
	t.Setenv("COMPOSE_PROFILES", "mailpit")
	var services devBackgroundServices
	defer services.stop()
	var out strings.Builder
	file, err := os.CreateTemp(t.TempDir(), "progress")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	progress := &devStartupProgress{file: file, session: "test"}
	if err := services.run(t.Context(), config, config.Dev.Pre[:1], &out, progress); err != nil {
		t.Fatal(err)
	}
	if got := stripANSI(out.String()); got != "┏ Run Docker Compose\n┗ ↗ 1 service starting in the background\n\n" {
		t.Fatalf("unexpected Compose block %q", got)
	}
	select {
	case <-services.done:
	case <-time.After(5 * time.Second):
		t.Fatal("missing Compose completion")
	}
	data, err := os.ReadFile(file.Name())
	if err != nil || strings.Count(string(data), `"label":"Run Docker Compose"`) != 2 || !strings.Contains(string(data), `"status":"completed"`) {
		t.Fatalf("missing Compose diagnostics %q, err=%v", data, err)
	}
}

// TestDatabaseContainerGate avoids extra Docker calls once startup completes or the session is canceled.
func TestDatabaseContainerGate(t *testing.T) {
	optionalServiceFixture(t, "touch probed")
	services := devBackgroundServices{profiles: "postgres", done: make(chan struct{})}
	if err := services.waitForDatabase(t.Context(), "mysql"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := services.waitForDatabase(ctx, "postgres"); err != context.Canceled {
		t.Fatalf("canceled wait: %v", err)
	}
	close(services.done)
	if err := services.waitForDatabase(t.Context(), "postgres"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("probed"); !os.IsNotExist(err) {
		t.Fatalf("unexpected Docker probe: %v", err)
	}
}

// TestUnprobedServiceFailure keeps the original startup barrier for services without readiness checks.
func TestUnprobedServiceFailure(t *testing.T) {
	config := optionalServiceFixture(t, `echo "$COMPOSE_PROFILES" > selected; exit 1`)
	t.Setenv("COMPOSE_PROFILES", "redis,mysql,grafana")
	var services devBackgroundServices
	defer services.stop()
	err := services.run(t.Context(), config, config.Dev.Pre[:1], io.Discard, nil)
	if err == nil || services.done != nil {
		t.Fatalf("required service failure ignored: %v", err)
	}
	if got, err := os.ReadFile("selected"); err != nil || strings.TrimSpace(string(got)) != "redis,mysql" {
		t.Fatalf("foreground group %q, err=%v", got, err)
	}
}

// TestComposeStatusTimeout keeps a stalled plugin from blocking the foreground fallback.
func TestComposeStatusTimeout(t *testing.T) {
	config := optionalServiceFixture(t, "sleep 30 & wait")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	required, background := devComposeGroups(ctx, config)
	if ctx.Err() != nil || required != "mysql" || background != "mailpit,victoriametrics,grafana" {
		t.Fatalf("status timeout selected %q and %q, err=%v", required, background, ctx.Err())
	}
}

// TestComposeStatusRecovery lets a transient query failure recover after an optional service fails.
func TestComposeStatusRecovery(t *testing.T) {
	config := optionalServiceFixture(t, `
case "$1" in
 up) # A foreground fallback cannot wait for a query made after run returns.
     test "$COMPOSE_PROFILES" = mailpit,victoriametrics,grafana,mysql
     while [ ! -f queried ]; do sleep 0.02; done
     echo "Mailpit failed" >&2
     exit 1 ;;
 ps) if [ -f queried ]; then echo db-container; exit 0; fi
     if [ -f preparing ]; then touch queried; exit 1; fi ;;
esac`)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var services devBackgroundServices
	defer services.stop()
	if err := services.run(ctx, config, config.Dev.Pre[:1], io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("preparing", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := services.waitForDatabase(ctx, "mysql"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-services.done:
	case <-ctx.Done():
		t.Fatalf("waiting for optional failure: %v", ctx.Err())
	}
	if services.err == nil || !strings.Contains(services.err.Error(), "Mailpit failed") {
		t.Fatalf("lost optional failure: %v", services.err)
	}
}
