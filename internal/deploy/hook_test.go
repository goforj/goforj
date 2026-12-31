package deploy

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/internal/commandtest"
)

// TestDeploymentHookHelp gives clean clones a revision-bound first deployment and preserves existing credentials.
func TestDeploymentHookHelp(t *testing.T) {
	var out strings.Builder
	app := command.New("forj")
	app.Add(&ListenCmd{})
	app.Streams(nil, &out, &out)
	if err := app.Run(t.Context(), []string{"deploy:listen", "--help"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`forj deploy --target production --revision "$(git rev-parse HEAD)" --no-interaction`, "clean dedicated clone", "secrets and release", "--workflow Tests", "--on push"} {
		if !strings.Contains(strings.Join(strings.Fields(out.String()), " "), want) {
			t.Errorf("missing %q in %s", want, out.String())
		}
	}
}

// TestDeploymentHookFeedback keeps local workflow checks advisory and the configured trigger visible.
func TestDeploymentHookFeedback(t *testing.T) {
	for _, tc := range []struct {
		name, on, branch, workflow, local string
		want, absent                      []string
	}{
		{"missing", "success", "main", "CI", "", []string{`after "CI" succeeds on a push to main`, "No local workflow", "Check the workflow name"}, []string{"--workflow Tests"}},
		{"nonliteral", "success", "main", "CI", "name: '${{ github.ref }}'\non: push\n", []string{"Check the workflow name"}, []string{"--workflow"}},
		{"blank", "success", "main", "CI", "name: '   '\non: push\n", []string{"Check the workflow name"}, []string{"--workflow"}},
		{"custom branch", "success", "stable", "CI", "name: Tests\non: push\n", []string{"--workflow 'Tests' --branch 'stable'"}, nil},
		{"mismatch", "success", "main", "CI", "name: Tests\non: push\n", []string{"No local workflow", "--workflow 'Tests'"}, nil},
		{"matched", "success", "stable", "Tests", "name: Tests\non: {push: {branches: [stable]}}\n", []string{`after "Tests" succeeds on a push to stable`}, []string{"No local workflow"}},
		{"wrong branch", "success", "stable", "CI", "name: CI\non: {push: {branches: [main]}}\n", []string{"No local workflow", `pushes to "stable"`, "Check the workflow name"}, []string{"--workflow Tests"}},
		{"branch pattern", "success", "release/stable", "Tests", "name: Tests\non: {push: {branches: ['release/*']}}\n", []string{`after "Tests" succeeds on a push to release/stable`}, []string{"No local workflow"}},
		{"unrelated pattern", "success", "main", "CI", "name: CI\non: {push: {branches: ['release/*']}}\n", []string{"No local workflow"}, nil},
		{"excluded main", "success", "main", "CI", "name: CI\non: {push: {branches: ['**', '!main']}}\n", []string{"No local workflow"}, nil},
		{"ignored main", "success", "main", "CI", "name: CI\non: {push: {branches-ignore: ['**']}}\n", []string{"No local workflow"}, nil},
		{"reincluded main", "success", "main", "CI", "name: CI\non: {push: {branches: ['**', '!main', main]}}\n", nil, []string{"No local workflow", "Could not inspect"}},
		{"nested branch", "success", "release/nested/stable", "CI", "name: CI\non: {push: {branches: ['release/*']}}\n", []string{"No local workflow"}, nil},
		{"nested wildcard", "success", "release/nested/stable", "CI", "name: CI\non: {push: {branches: ['release/**']}}\n", nil, []string{"No local workflow", "Could not inspect"}},
		{"unsupported pattern", "success", "main", "CI", "name: CI\non: {push: {branches: ['@(main|stable)']}}\n", []string{"Could not inspect local workflows", "unsupported pattern syntax"}, []string{"No local workflow"}},
		{"push", "push", "stable", "CI", "", []string{"Deploy on pushes to stable"}, []string{"workflow", "CI"}},
		{"unreadable", "success", "main", "CI", "unreadable", []string{"Could not inspect local workflows", `Verify that "CI" listens for pushes to main`}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			var out strings.Builder
			original := deploymentProgress
			t.Cleanup(func() { deploymentProgress = original })
			deploymentProgress = console.New(console.Config{Stdout: &out, Stderr: &out})
			if tc.local != "" {
				if err := os.MkdirAll(".github", 0755); err != nil {
					t.Fatal(err)
				}
				if tc.local == "unreadable" {
					if err := os.WriteFile(".github/workflows", nil, 0644); err != nil {
						t.Fatal(err)
					}
				} else {
					if err := os.MkdirAll(".github/workflows", 0755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(".github/workflows/tests.yml", []byte(tc.local), 0644); err != nil {
						t.Fatal(err)
					}
				}
			}
			cmd := ListenCmd{}
			if _, err := commandtest.Parse(t.Context(), []string{"deploy:listen", "owner/shop", "--on", tc.on, "--branch", tc.branch, "--workflow", tc.workflow}, &cmd); err != nil {
				t.Fatal(err)
			}
			cmd.startupFeedback(t.Context())
			if tc.name == "mismatch" {
				out.Reset()
				cmd.Port = 9420
				cmd.startupFeedback(t.Context())
				if !strings.Contains(out.String(), "--workflow 'Tests' --port 9420") {
					t.Errorf("lost the configured listener port: %s", out.String())
				}
			}
			for _, want := range tc.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("missing %q in %s", want, out.String())
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(out.String(), absent) {
					t.Errorf("unexpected %q in %s", absent, out.String())
				}
			}
		})
	}
}

// TestDeploymentWebhook checks the raw body signature before accepting or deduplicating a release.
func TestDeploymentWebhook(t *testing.T) {
	rev := strings.Repeat("1", 40)
	body := `{"repository":{"full_name":"acme/shop"},"ref":"refs/heads/main","after":"` + rev + `"}`
	cmd := ListenCmd{Repository: "acme/shop", On: "push", Branch: "main"}
	dir := t.TempDir()
	key := []byte("synthetic receiver test")
	queue := newDeploymentQueue()
	send := func(payload, signature string, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/deploy", strings.NewReader(payload))
		req.Header.Set("X-GitHub-Event", "push")
		req.Header.Set("X-Hub-Signature-256", signature)
		res := httptest.NewRecorder()
		cmd.handler(key, dir, queue.notify).ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("status %d, want %d", res.Code, want)
		}
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(body))
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	send(body, "", 401)
	send(body, "sha256=bad", 401)
	send(body+" ", sig, 401)
	send(strings.Repeat("x", (2<<20)+1), sig, 413)
	cmd.On = "success"
	send(body, sig, 204)
	if len(queue.pending) != 0 {
		t.Fatal("ignored event triggered deployment")
	}
	cmd.On = "push"
	send(body, sig, 202)
	send(body, sig, 204)
	if len(queue.pending) != 2 || <-queue.pending != rev || <-queue.pending != rev {
		t.Fatal("pending redelivery must wake the same revision")
	}
	if err := os.WriteFile(filepath.Join(dir, rev), []byte("handled\n"), 0600); err != nil {
		t.Fatal(err)
	}
	send(body, sig, 204)
	if len(queue.pending) != 0 {
		t.Fatal("handled revision triggered deployment")
	}
	dir = filepath.Join(dir, "missing")
	send(body, sig, 503)
}

// TestDeploymentHookWorkflow prevents fork, failure and unrelated workflow events from deploying.
func TestDeploymentHookWorkflow(t *testing.T) {
	rev := strings.Repeat("f", 40)
	cmd := ListenCmd{Repository: "acme/shop", On: "success", Branch: "main", Workflow: "CI"}
	body := `{"repository":{"full_name":"acme/shop"},"action":"completed","workflow_run":{"name":"CI","event":"push","conclusion":"success","head_branch":"main","head_repository":{"full_name":"acme/shop"},"head_sha":"` + rev + `"}}`
	if cmd.revision("workflow_run", []byte(body)) != rev {
		t.Fatal("missing successful workflow")
	}
	for _, field := range []string{"completed", "CI", "push", "success", "main", "acme/shop", rev} {
		mutated := strings.Replace(body, field, "ignored", 1)
		if cmd.revision("workflow_run", []byte(mutated)) != "" {
			t.Fatalf("accepted modified %s", field)
		}
	}
	fork := strings.Replace(body, `"head_repository":{"full_name":"acme/shop"}`, `"head_repository":{"full_name":"fork/shop"}`, 1)
	if cmd.revision("workflow_run", []byte(fork)) != "" {
		t.Fatal("accepted fork build")
	}
}

// TestDeploymentHookStartup requires explicit credentials and a dedicated checkout.
func TestDeploymentHookStartup(t *testing.T) {
	t.Chdir(t.TempDir())
	cmd := ListenCmd{Repository: "owner/repo", Port: 9417, Branch: "main", Target: "production"}
	t.Setenv("FORJ_WEBHOOK_SECRET", "")
	if err := cmd.Run(t.Context()); err == nil {
		t.Fatal("accepted missing secret")
	}
	for _, tc := range []struct {
		repo string
		port int
		msg  string
	}{
		{"owner", 9417, "owner/name"},
		{"owner/repo", 0, "port"},
		{"owner/repo", 9417, "Project root"},
	} {
		t.Setenv("FORJ_WEBHOOK_SECRET", strings.Repeat("z", 32))
		cmd.Repository, cmd.Port = tc.repo, tc.port
		if err := cmd.Run(t.Context()); err == nil || !strings.Contains(err.Error(), tc.msg) {
			t.Fatalf("expected %s: %v", tc.msg, err)
		}
	}
	if err := cmd.checkBranch(t.Context()); err == nil {
		t.Fatal("accepted a non-Git directory")
	}
}

// TestDeploymentHookTarget rejects missing shared targets and destination changes before Docker access.
func TestDeploymentHookTarget(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".goforj.yml", []byte("project_name: shop\nmodule_name: example.com/shop\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c := ListenCmd{Target: "production"}
	if err := c.verifyTarget(t.Context()); err == nil || !strings.Contains(err.Error(), "deploy.yaml") {
		t.Fatalf("missing target accepted: %v", err)
	}
	for _, destination := range []string{"host: other@host", "context: other-context"} {
		data := "targets:\n  production:\n    " + destination + "\n"
		if err := os.WriteFile("deploy.yaml", []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
		c.bound, c.host, c.dockerContext = true, "ops@host", "production-context"
		if err := c.verifyTarget(t.Context()); err == nil || !strings.Contains(err.Error(), "changed host or Docker context") {
			t.Fatalf("destination change accepted: %v", err)
		}
	}

	if err := os.WriteFile("deploy.yaml", []byte("targets: [invalid]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := c.verifyTarget(t.Context()); err == nil {
		t.Fatal("malformed targets accepted")
	}
	if err := os.WriteFile("deploy.yaml", []byte("targets:\n  production:\n    host: ops@host\n"), 0644); err != nil {
		t.Fatal(err)
	}
	c.bound = false
	t.Setenv("PATH", t.TempDir())
	if err := c.verifyTarget(t.Context()); err == nil || c.bound {
		t.Fatalf("unverified target bound: %v", err)
	}
	c.Target = ""
	if err := os.WriteFile("deploy.yaml", []byte("targets:\n  staging: {host: ops@stage}\n  production: {host: ops@prod}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := c.verifyTarget(t.Context()); err == nil || !strings.Contains(err.Error(), "--target") {
		t.Fatalf("ambiguous target accepted: %v", err)
	}
}

// TestDeploymentHookQueueTarget keeps pending deliveries attached to their original destination.
func TestDeploymentHookQueueTarget(t *testing.T) {
	c := ListenCmd{Target: "production", host: "ops@host", dockerContext: "production"}
	original := c.queueDirectory()
	for _, change := range []func(*ListenCmd){
		func(c *ListenCmd) { c.Target = "staging" },
		func(c *ListenCmd) { c.host = "other@host" },
		func(c *ListenCmd) { c.dockerContext = "other" },
		func(c *ListenCmd) { c.module = "example.com/other" },
	} {
		changed := c
		change(&changed)
		if changed.queueDirectory() == original {
			t.Fatal("pending deliveries shared across target changes")
		}
	}
}

// TestListenerPinsObservedDestination keeps the trusted receiver on one daemon
// and Compose project across branch updates and Docker context changes.
func TestListenerPinsObservedDestination(t *testing.T) {
	for _, kind := range []string{"daemon", "project", "module"} {
		t.Run(kind, func(t *testing.T) {
			h := fakeHost(t, "")
			c := ListenCmd{}
			if err := c.verifyTarget(t.Context()); err != nil {
				t.Fatal(err)
			}
			if !c.bound || c.Target != h.name || c.module != h.module || c.daemon != h.engine.id || c.project != h.project {
				t.Fatal("unbound receiver")
			}
			if err := os.Remove("docker.log"); err != nil {
				t.Fatal(err)
			}
			if kind == "daemon" {
				t.Setenv("FORJ_FAKE_DAEMON", "another")
			} else if kind == "module" {
				if err := os.WriteFile(".goforj.yml", []byte("project_name: shop\nmodule_name: example.com/another\n"), 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(".goforj.yml", []byte("project_name: billing\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := c.verifyTarget(t.Context()); err == nil || !strings.Contains(err.Error(), "changed") {
				t.Fatalf("receiver accepted changed %s: %v", kind, err)
			}
			calls, _ := os.ReadFile("docker.log")
			if strings.Contains(string(calls), "volume") || strings.Contains(string(calls), "compose") {
				t.Fatal("receiver accessed another deployment")
			}
		})
	}
}

// TestDeploymentWebhookPendingRedelivery recovers the review's failed queue lock
// without a restart, while completed revisions remain quiet.
func TestDeploymentWebhookPendingRedelivery(t *testing.T) {
	t.Chdir(t.TempDir())
	c := ListenCmd{Repository: "demo/shop", Branch: "main", On: "push", Target: "staging"}
	dir := c.queueDirectory()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(filepath.Dir(dir), "queue.lock")
	if err := os.Mkdir(lock, 0700); err != nil {
		t.Fatal(err)
	}
	q := newDeploymentQueue()
	key := []byte(strings.Repeat("t", 32))
	rev := strings.Repeat("1", 40)
	body := `{"ref":"refs/heads/main","repository":{"full_name":"demo/shop"},"after":"` + rev + `"}`
	handler := c.handler(key, dir, q.notify)
	post := func() int {
		req := httptest.NewRequest("POST", "/deploy", strings.NewReader(body))
		req.Header.Set("X-GitHub-Event", "push")
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(body))
		req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		return out.Code
	}
	if status := post(); status != 202 || len(q.pending) != 1 {
		t.Fatalf("initial status %d", status)
	}
	if err := c.drain(t.Context(), dir, <-q.pending); err == nil {
		t.Fatal("expected lock I/O failure")
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if status := post(); status != 204 || len(q.pending) != 1 {
		t.Fatalf("pending redelivery status=%d, notifications=%d", status, len(q.pending))
	}
	if got := <-q.pending; got != rev {
		t.Fatalf("woke %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, rev), []byte("handled\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if status := post(); status != 204 || len(q.pending) != 0 {
		t.Fatalf("handled redelivery status=%d, notifications=%d", status, len(q.pending))
	}
	if err := os.Remove(filepath.Join(dir, rev)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, rev), 0700); err != nil {
		t.Fatal(err)
	}
	if status := post(); status != 503 {
		t.Fatalf("invalid marker status %d", status)
	}
	if err := os.Remove(filepath.Join(dir, rev)); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	if err := os.Symlink("missing-marker", filepath.Join(dir, rev)); err != nil {
		t.Fatal(err)
	}
	if status := post(); status != 503 {
		t.Fatalf("unreadable marker status %d", status)
	}
}

// TestDeliverySubmoduleUpdate exercises two successive tips of a local origin.
// Only the accepted tip can move the listener and its pinned dependency.
func TestDeliverySubmoduleUpdate(t *testing.T) {
	for _, link := range []string{"apps/shop/library", "libraries/shared"} {
		t.Run(link, func(t *testing.T) {
			testDeliverySubmoduleUpdate(t, link)
		})
	}
}

// testDeliverySubmoduleUpdate checks both the accepted commit and a later
// local edit so a listener cannot silently overwrite an operator's changes.
func testDeliverySubmoduleUpdate(t *testing.T, link string) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	git := revisionGit(t)
	commit := func(dir string) string {
		t.Helper()
		git("-C", dir, "add", ".")
		git("-C", dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "-qm", "test: update fixture")
		return git("-C", dir, "rev-parse", "HEAD")
	}
	git("init", "-qb", "main", "library")
	writeOverrideInput(t, "library", "dependency.go", "package first\n")
	firstModule := commit("library")
	git("init", "-qb", "main", "origin")
	relative, err := filepath.Rel("apps/shop", link)
	if err != nil {
		t.Fatal(err)
	}
	writeOverrideInput(t, "origin/apps/shop", "go.mod", "module example.com/shop\nreplace example.com/shared => ./"+filepath.ToSlash(relative)+"\n")
	git("-C", "origin", "submodule", "add", "-q", "../library", link)
	first := commit("origin")
	git("clone", "-q", "--recurse-submodules", "origin", "listener")
	// Only the new origin knows the updated dependency commit.
	git("clone", "-q", "library", "moved")
	writeOverrideInput(t, "moved", "dependency.go", "package second\n")
	secondModule := commit("moved")
	git("-C", "origin", "submodule", "set-url", link, "../moved")
	git("-C", filepath.Join("origin", link), "fetch", "-q", "origin")
	git("-C", filepath.Join("origin", link), "checkout", "-q", secondModule)
	second := commit("origin")
	t.Chdir("listener/apps/shop")
	listener := ListenCmd{Branch: "main"}
	if ok, err := listener.checkoutDelivery(t.Context(), first); err != nil || ok || git("-C", relative, "rev-parse", "HEAD") != firstModule {
		t.Fatalf("superseded event changed the checkout: %v, %v", ok, err)
	}
	if ok, err := listener.checkoutDelivery(t.Context(), second); err != nil || !ok || git("-C", relative, "rev-parse", "HEAD") != secondModule {
		t.Fatalf("listener failed to follow the pinned dependency: %v, %v", ok, err)
	}
	if err := verifyDeploymentRevision(t.Context(), second); err != nil {
		t.Fatal(err)
	}
	writeOverrideInput(t, relative, "dependency.go", "package local\n")
	if ok, err := listener.checkoutDelivery(t.Context(), second); ok || err == nil || !strings.Contains(err.Error(), "local changes") {
		t.Fatalf("listener accepted a dirty submodule: %v, %v", ok, err)
	}
}
