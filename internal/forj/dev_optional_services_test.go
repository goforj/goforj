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
	for _, key := range []string{"COMPOSE_FILE", "COMPOSE_ENV_FILES", "COMPOSE_DISABLE_ENV_FILE", "COMPOSE_REMOVE_ORPHANS"} {
		t.Setenv(key, "")
	}
	if err := os.WriteFile("docker-compose.yml", generatedDevCompose(components), 0600); err != nil {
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
case "$COMPOSE_PROFILES" in
 mysql) touch mysql; echo "mysql Started" ;;
 mailpit,victoriametrics,grafana) test -f mysql; echo $$ > loki; exec sleep 30 ;;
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
	if strings.Count(plain, "┏ Run Docker Compose") != 1 || !strings.Contains(plain, "┃  ↗ 8 services starting in the background\n┗ ✔ Done") {
		t.Fatalf("missing or repeated background service summary: %q", output.String())
	}
	if _, err := os.Stat("bin/.app.ready"); err != nil {
		t.Fatal(err)
	}
	var pid int
	for {
		data, _ := os.ReadFile("loki")
		pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		if pid > 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("optional startup was not scheduled")
		case <-services.done:
			t.Fatal("optional startup exited early")
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	services.stop()
	if isProcessRunning(pid) {
		t.Fatal("Compose process survived shutdown")
	}
	if len(services.failures) != 0 {
		t.Fatal("cancellation reported as a service failure")
	}
}

// TestComposeFailurePolicy keeps required failures fatal and optional diagnostics available to the watcher.
func TestComposeFailurePolicy(t *testing.T) {
	config := optionalServiceFixture(t, `
if [ "$COMPOSE_PROFILES" = mysql ]; then exit "$MYSQL_EXIT"; fi
echo "loki failed" >&2
exit 1`)
	for _, code := range []string{"1", "0"} {
		t.Setenv("MYSQL_EXIT", code)
		var services devOptionalServices
		defer services.stop()
		var output strings.Builder
		err := services.run(t.Context(), config.Render.Components, config.Dev.Pre[:1], &output, nil)
		if code == "1" {
			if err == nil || services.done != nil || strings.Contains(output.String(), "background") {
				t.Fatalf("failed MySQL allowed startup: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-services.failures:
			if !strings.Contains(err.Error(), "loki failed") {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("missing optional failure")
		}
	}
}

// TestComposeGroupSelection prevents custom Compose models from inheriting generated dependency assumptions.
func TestComposeGroupSelection(t *testing.T) {
	config := optionalServiceFixture(t, "exit 0")
	check := func(profiles, wantRequired, wantOptional string) {
		t.Helper()
		t.Setenv("COMPOSE_PROFILES", profiles)
		required, optional := devComposeGroups(config.Render.Components)
		if required != wantRequired || optional != wantOptional {
			t.Fatalf("%s selected %q and %q", profiles, required, optional)
		}
	}
	check("redis,mysql,grafana", "redis,mysql", "grafana")
	check("mailpit", "", "mailpit")
	check("mysql", "", "")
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
	if got := stripANSI(optionalComposeMessage("mailpit")); got != "↗ 1 service starting in the background" {
		t.Fatal(got)
	}
	if err := os.Remove("docker-compose.yml"); err != nil {
		t.Fatal(err)
	}
	if got := stripANSI(optionalComposeMessage("mailpit")); got != "↗ Services starting in the background" {
		t.Fatal(got)
	}
}

// TestBackgroundOnlyComposeBlock avoids a foreground completion time when no services block startup.
func TestBackgroundOnlyComposeBlock(t *testing.T) {
	config := optionalServiceFixture(t, "exit 0")
	t.Setenv("COMPOSE_PROFILES", "mailpit")
	var services devOptionalServices
	defer services.stop()
	var out strings.Builder
	if err := services.run(t.Context(), config.Render.Components, config.Dev.Pre[:1], &out, nil); err != nil {
		t.Fatal(err)
	}
	if got := stripANSI(out.String()); got != "┏ Run Docker Compose\n┗ ↗ 1 service starting in the background\n\n" {
		t.Fatalf("unexpected Compose block %q", got)
	}
}
