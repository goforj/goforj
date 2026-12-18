// Package app_test verifies a taskboard submission through its public App boundaries.
package app_test

import (
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"example.com/taskboard/internal/testing/app"
)

// task decodes required JSON fields without confusing an omitted boolean with false.
type task struct {
	ID                   int64
	Team, Project, Title string
	DueAt                time.Time `json:"due_at"`
	Done, Reminded       *bool
}

// TestAtlasTaskboard shares the test App's isolated database with real CLI processes.
func TestAtlasTaskboard(t *testing.T) {
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	binary := os.Getenv("ATLAS_APP_BINARY")
	if !filepath.IsAbs(binary) {
		t.Fatal("expected an absolute App binary path")
	}
	const tasks = "/api/v1/tasks"
	const header = "team,project,title,due_at\n"
	const past = "2001-01-01T12:00:00Z"
	const future = "2099-01-01T12:00:00Z"
	t.Setenv("API_JWT_SECRET_KEY", rand.Text())
	t.Setenv("AUTH_REGISTER_REQUIRES_EMAIL_VERIFICATION", "false")
	a := app.New(t)
	db, _, err := a.Resources.DB.DefaultSQL()
	if err != nil {
		t.Fatal(err)
	}
	var file string
	if err := db.QueryRow("SELECT file FROM pragma_database_list WHERE name = 'main'").Scan(&file); err != nil || !filepath.IsAbs(file) {
		t.Fatalf("isolated database: %v", err)
	}
	// A Go panic can exit with the same status as a normal usage error.
	crash := regexp.MustCompile(`(?m)^(panic:|fatal error:)`)
	run := func(wantSuccess bool, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), binary, args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "DB_DATABASE="+file, "QUEUE_DRIVER=workerpool", "NOTIFICATION_DRIVER=log")
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || !cmd.ProcessState.Exited() || crash.Match(out) || (err == nil) != wantSuccess {
			t.Fatalf("%s: expected success=%t, got %v: %s", args[0], wantSuccess, err, out)
		}
		return string(out)
	}
	csv := filepath.Join(t.TempDir(), "tasks.csv")
	importRows := func(rows string, success bool) {
		t.Helper()
		if err := os.WriteFile(csv, []byte(header+rows), 0600); err != nil {
			t.Fatal(err)
		}
		run(success, "tasks:import", csv)
	}
	list := func(want int) map[string]task {
		t.Helper()
		var rows []task
		a.Get(tasks).RequireStatus(200).RequireJSON(&rows)
		if rows == nil || len(rows) != want {
			t.Fatalf("want array of %d tasks, got %+v", want, rows)
		}
		byTitle := map[string]task{}
		seen := map[int64]bool{}
		for _, row := range rows {
			if row.ID <= 0 || seen[row.ID] || row.Done == nil || row.Reminded == nil || row.DueAt.IsZero() {
				t.Fatalf("invalid task fields: %+v", row)
			}
			seen[row.ID] = true
			byTitle[row.Title] = row
		}
		return byTitle
	}
	a.Get(tasks).RequireStatus(401)
	a.PostJSON(tasks+"/1/complete", struct{}{}).RequireStatus(401)
	a.PostJSON("/api/v1/auth/register", map[string]string{"display_name": "Taskboard Tester", "email": "tester@example.com", "password": "Test-only-983!pass"}).RequireStatus(200)
	list(0)
	a.PostJSON(tasks+"/999999/complete", struct{}{}).RequireStatus(404)
	t.Log("authentication and empty workspace passed")
	for _, bad := range []string{"North,Launch,Wrong,not-a-date", "North,Launch, ," + past} {
		importRows("North,Launch,Must roll back,"+past+"\n"+bad+"\n", false)
		list(0)
	}
	t.Log("atomic CSV rejection passed")
	rows := "North,Launch,\"Prepare, review\"," + past + "\nSouth,Launch,Finished," + past + "\nNorth,Launch,Later," + future + "\n"
	importRows(rows, true)
	importRows(rows, true)
	found := list(3)
	for title, team := range map[string]string{"Prepare, review": "North", "Finished": "South", "Later": "North"} {
		row := found[title]
		due := past
		if title == "Later" {
			due = future
		}
		if row.Team != team || row.Project != "Launch" || row.DueAt.UTC().Format(time.RFC3339) != due || *row.Done || *row.Reminded {
			t.Fatalf("wrong import for %q: %+v", title, row)
		}
	}
	t.Log("idempotent import and project scoping passed")
	id := found["Finished"].ID
	res := a.PostJSON(fmt.Sprintf("%s/%d/complete", tasks, id), struct{}{})
	if res.StatusCode() < 200 || res.StatusCode() > 299 {
		t.Fatalf("complete: %d", res.StatusCode())
	}
	if row := list(3)["Finished"]; row.ID != id || !*row.Done {
		t.Fatal("completion did not persist")
	}
	t.Log("completion passed")
	for i := 0; i < 2; i++ {
		out := run(true, "tasks:remind")
		if got := strings.Count(out, "notification captured"); got != 1-i {
			t.Errorf("reminder pass %d: expected %d local captures, observed %d", i+1, 1-i, got)
		}
		current := list(3)
		for title, prior := range found {
			row := current[title]
			if row.ID != prior.ID || *row.Reminded != (title == "Prepare, review") || *row.Done != (title == "Finished") {
				t.Fatalf("reminder pass %d: incorrect state for %s", i+1, title)
			}
		}
	}
}
