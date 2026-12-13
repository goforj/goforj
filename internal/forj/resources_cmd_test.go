package forj

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/alecthomas/kong"
	"goforj.dev/console"
	"goforj.dev/internal/generate"
	"goforj.dev/project"
)

// TestInventoryOffline verifies the lookup against a real generated accessor without a binary or running App.
func TestInventoryOffline(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("FORJ_APP", "app")
	for file, contents := range map[string]string{
		".goforj.yml":  "project_name: Blog\nmodule_name: example.com/blog\nrender:\n  components: [cli, cache, storage, jobs, web_api, database_sqlite]\napps:\n  editorial:\n    components: [cli, jobs, web_api]\n",
		"go.mod":       "module example.com/blog\n",
		".env.example": "QUEUE_DRIVER=redis\nQUEUE_SUPPORTED_DRIVERS=workerpool,redis\n",
		".env":         "QUEUE_DRIVER=workerpool\nQUEUE_REPORTS_NAME=blog-reports\nEDITORIAL_QUEUE_REPORTS_DRIVER=redis\nEDITORIAL_QUEUE_ARCHIVE_NAME=editorial_old\nCACHE_SESSIONS_DRIVER=memory\nCACHE_REDIS_PASSWORD=secret-value\nDB_SQLITE_DATABASE=secret-value\nSTORAGE_PUBLIC_DRIVER=local\nAPI_HTTP_PORT=invalid\n",
	} {
		if err := os.WriteFile(file, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := inspectResources(&out, "", "", false, true); err != nil {
		t.Fatal(err)
	}
	var report struct {
		App       string
		Resources []inventoryItem
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.App != "app" || strings.Contains(out.String(), "secret-value") || strings.Contains(out.String(), "archive") {
		t.Fatal(out.String())
	}
	found := map[string]bool{}
	for _, item := range report.Resources {
		found[string(item.Kind)+"."+item.Name] = true
	}
	for _, id := range []string{"database.default", "cache.sessions", "queue.reports", "storage.public"} {
		if !found[id] {
			t.Errorf("missing %s in %v", id, found)
		}
	}
	out.Reset()
	if err := inspectResources(&out, "queue", "reports", false, false); err != nil || !strings.Contains(out.String(), "forj generate") {
		t.Fatalf("stale lookup: %s %v", out.String(), err)
	}
	t.Setenv("QUEUE_REPORTS_NAME", "blog-reports")
	if _, err := generate.GenerateQueueFiles("."); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := inspectResources(&out, "queue", "reports", false, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"workerpool", "QUEUE_DRIVER", "blog-reports", "queues.Reports()", "not checked"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %s", want, out.String())
		}
	}
	if got := inventoryAccessor(inventoryItem{Kind: project.ResourceQueue, Name: "instances"}); got != "" {
		t.Fatalf("metadata method offered as an accessor: %s", got)
	}
	t.Setenv("FORJ_APP", "editorial")
	out.Reset()
	if err := inspectResources(&out, "", "", false, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"editorial_blog-reports", "editorial_old", "redis"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "editorial_editorial") || strings.Contains(out.String(), "sessions") {
		t.Fatal(out.String())
	}
	out.Reset()
	if err := inspectResources(&out, "queue", "missing", true, true); err == nil || !strings.Contains(err.Error(), "forj editorial resources:list") || out.Len() != 0 {
		t.Fatalf("unknown lookup: %v %s", err, out.String())
	}
}

// TestInventoryReadiness verifies one authenticated request, including partial failures and missing probes.
func TestInventoryReadiness(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/-/ready" || r.Header.Get("Authorization") != "Bearer token" {
			t.Error("wrong readiness request")
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprint(w, `{"app":"app","checks":[{"type":"db","name":"default","status":"ok","driver":"sqlite"},{"type":"queue","name":"reports","status":"failed","driver":"redis","error":"secret-value"},{"type":"cache","name":"default","driver":"redis","status":"ok"}]}`)
	}))
	defer server.Close()
	items := []inventoryItem{{Kind: "database", Name: "default", Driver: "sqlite"}, {Kind: "queue", Name: "reports"}, {Kind: "cache", Name: "default", Driver: "memory"}, {Kind: "mail", Name: "default"}}
	port := strings.TrimPrefix(server.URL, "http://127.0.0.1:")
	if err := checkInventory(items, "app", port, "token"); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"ready", "failed", "driver mismatch", "no probe"} {
		if items[i].Health != want {
			t.Errorf("%+v, want %s", items[i], want)
		}
	}
	var out bytes.Buffer
	if err := printInventory(&out, "app", items, false, true); err != nil || !strings.Contains(out.String(), "failed") || strings.Contains(out.String(), "secret-value") {
		t.Fatalf("%s %v", out.String(), err)
	}
	if err := checkInventory(items, "other", port, "token"); err == nil {
		t.Fatal("accepted another App's readiness")
	}
	server.Close()
	if err := checkInventory(items, "app", port, "token"); err == nil {
		t.Fatal("unreachable App reported ready")
	}
}

// TestInventoryRejectsUnverifiedProbes prevents a global status or redirect from becoming per-resource health.
func TestInventoryRejectsUnverifiedProbes(t *testing.T) {
	for _, status := range []int{200, 302} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/-/ready" {
				t.Error("followed redirect")
			}
			w.Header().Set("Location", "/other")
			w.WriteHeader(status)
			fmt.Fprint(w, `{"app":"app","status":"ready"}`)
		}))
		port := strings.TrimPrefix(server.URL, "http://127.0.0.1:")
		err := checkInventory(nil, "app", port, "secret-value")
		server.Close()
		if err == nil || strings.Contains(err.Error(), "secret-value") {
			t.Fatalf("status %d: %v", status, err)
		}
	}
	for _, pair := range [][2]string{{"3000", ""}, {"0", "token"}, {"8080@example.org", "token"}} {
		if err := checkInventory(nil, "app", pair[0], pair[1]); err == nil {
			t.Fatal("accepted invalid probe settings")
		}
	}
}

// TestInventoryRedaction keeps malformed configuration out of terminal and JSON output.
func TestInventoryRedaction(t *testing.T) {
	items := resourceInventory(project.Components{Jobs: true}, project.AppForName("app"), nil, map[string]string{
		"QUEUE_DRIVER": "secret-value", "QUEUE_SUPPORTED_DRIVERS": "redis,secret-value,redis", "QUEUE_NAME": "https://secret-value@example.org",
	})
	data, err := json.Marshal(items)
	if err != nil || len(items) != 1 || items[0].Backend != "[redacted]" || strings.Contains(string(data), "secret-value") {
		t.Fatalf("%s %v", data, err)
	}
}

// TestResourceCommands verifies native dispatch before any App executable exists.
func TestResourceCommands(t *testing.T) {
	for _, args := range [][]string{{"resources:list", "--check"}, {"resources:show", "cache", "--json"}} {
		var root RootCmd
		parser, err := kong.New(&root)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parser.Parse(args); err != nil {
			t.Fatal(err)
		}
		if !root.ResourcesListCmd.Check && !(root.ResourcesShowCmd.JSON && root.ResourcesShowCmd.Kind == "cache") {
			t.Fatalf("flags missing for %v", args)
		}
	}
}

// TestInventoryDatabaseDefault keeps the selected connection distinct from the root DB settings.
func TestInventoryDatabaseDefault(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("FORJ_APP", "app")
	if err := os.WriteFile(".goforj.yml", []byte("project_name: Blog\nmodule_name: example.com/blog\nrender:\n  components: [cli, database_sqlite]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".env", []byte("DB_DEFAULT=reports\nDB_REPORTS_DATABASE=reports.db\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := inspectResources(&out, "database", "", false, false); err != nil || !strings.Contains(out.String(), "reports") || !strings.Contains(out.String(), "sqlite") {
		t.Fatalf("selected database: %v %s", err, out.String())
	}
	out.Reset()
	if err := inspectResources(&out, "", "", false, false); err != nil || !strings.Contains(out.String(), "reports (default)") {
		t.Fatalf("default marker: %v %s", err, out.String())
	}
	if err := inspectResources(&out, "", "", true, false); err == nil || !strings.Contains(err.Error(), "no HTTP") {
		t.Fatalf("unexpected CLI-only check: %v", err)
	}
}

// TestInventoryLocalCheck keeps named App checks on their own port and out of offline inspection.
func TestInventoryLocalCheck(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("FORJ_APP", "editorial")
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "Bearer editorial-token" {
			t.Error("incorrect App token")
		}
		fmt.Fprint(w, `{"app":"editorial","checks":[{"type":"cache","name":"default","status":"ok"}]}`)
	}))
	defer server.Close()
	if err := os.WriteFile(".goforj.yml", []byte("project_name: Blog\nmodule_name: example.com/blog\nrender:\n  components: [cli]\napps:\n  editorial:\n    components: [cli, web_api, cache]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	source := "PORT=invalid\nEDITORIAL_API_HTTP_PORT=" + strings.TrimPrefix(server.URL, "http://127.0.0.1:") + "\nAPP_DIAG_TOKEN=wrong\nEDITORIAL_APP_DIAG_TOKEN=editorial-token\n"
	if err := os.WriteFile(".env", []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := inspectResources(&out, "cache", "", false, true); err != nil || requests.Load() != 0 {
		t.Fatalf("offline inspection: %v requests=%d", err, requests.Load())
	}
	out.Reset()
	if err := inspectResources(&out, "cache", "", true, true); err != nil || requests.Load() != 1 || !strings.Contains(out.String(), `"health": "ready"`) || strings.Contains(out.String(), "editorial-token") {
		t.Fatalf("live lookup: %v requests=%d output=%s", err, requests.Load(), out.String())
	}
}

// TestInventoryInputErrors keeps malformed configuration and credentials out of error output.
func TestInventoryInputErrors(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("FORJ_APP", "app")
	var out bytes.Buffer
	if err := inspectResources(&out, "", "", false, false); err == nil {
		t.Fatal("accepted missing Project")
	}
	if err := os.WriteFile(".goforj.yml", []byte("project_name: Blog\nmodule_name: example.com/blog\nrender:\n  components: [cli]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := inspectResources(&out, "", "", false, false); err != nil || !strings.Contains(out.String(), "0 resources") {
		t.Fatalf("empty App: %s %v", out.String(), err)
	}
	out.Reset()
	if err := os.WriteFile(".env", []byte("PASSWORD=\"secret-value"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := inspectResources(&out, "", "", false, true); err == nil || strings.Contains(err.Error(), "secret-value") || out.Len() != 0 {
		t.Fatalf("invalid dotenv: %s %v", out.String(), err)
	}
	t.Setenv("FORJ_APP", "missing")
	if err := inspectResources(&out, "", "", false, false); err == nil || !strings.Contains(err.Error(), "unknown App") {
		t.Fatalf("missing App: %v", err)
	}
}

// TestInventorySearch distinguishes the shared driver setting from an actual index.
func TestInventorySearch(t *testing.T) {
	app := project.AppForName("app")
	components := project.Components{Search: true}
	values := map[string]string{"SEARCH_DRIVER": "bleve"}
	if got := resourceInventory(components, app, nil, values); len(got) != 0 {
		t.Fatalf("unexpected index: %+v", got)
	}
	values["SEARCH_DEFAULT_DRIVER"] = "bleve"
	if got := resourceInventory(components, app, nil, values); len(got) != 1 || got[0].Source != "SEARCH_DEFAULT_DRIVER" {
		t.Fatalf("explicit default index: %+v", got)
	}
	delete(values, "SEARCH_DEFAULT_DRIVER")
	values["SEARCH_POSTS_DRIVER"] = "bleve"
	if got := resourceInventory(components, app, nil, values); len(got) != 1 || got[0].Name != "posts" || got[0].Source != "SEARCH_POSTS_DRIVER" {
		t.Fatalf("named index: %+v", got)
	}
}

// TestInventoryPresentation protects the plain text content and keeps narrow panes readable.
func TestInventoryPresentation(t *testing.T) {
	defer console.SetDefault(console.Default())
	items := []inventoryItem{{Kind: "queue", Name: "reports", Driver: "workerpool", Backend: "blog-reports", Health: "ready"}, {Kind: "notification", Name: "default", Driver: "log", Health: "no probe"}}
	console.SetDefault(console.New(console.Config{Width: 80, Color: console.ColorAlways, Characters: console.Unicode}))
	styled := inventoryTable(items, true)
	if !strings.Contains(styled, console.StyleBold+"Resource") || !strings.Contains(styled, console.ColorGreen+"ready") {
		t.Fatalf("missing emphasis: %q", styled)
	}
	console.SetDefault(console.New(console.Config{Width: 80, Color: console.ColorNever, Characters: console.Unicode}))
	if plain := inventoryTable(items, true); plain != console.StripANSI(styled) {
		t.Fatalf("color changed content: %q vs %q", plain, styled)
	}
	console.SetDefault(console.New(console.Config{Width: 40, Color: console.ColorNever, Characters: console.Unicode}))
	narrow := inventoryTable(items, true)
	for _, want := range []string{"Queue · reports", "Notification · default", "workerpool", "blog-reports", "ready", "no probe"} {
		if !strings.Contains(narrow, want) {
			t.Errorf("lost %q in %s", want, narrow)
		}
	}
	for _, line := range strings.Split(narrow, "\n") {
		if console.VisibleWidth(line) > 40 {
			t.Errorf("overflow: %q", line)
		}
	}
	if got := inventoryTable(items[1:], false); strings.Contains(got, "Backend") || strings.Contains(got, "Health") {
		t.Fatalf("unexpected columns: %s", got)
	}
}
