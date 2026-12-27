package deploy

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	for _, want := range []string{`forj deploy --host USER@HOST --revision "$(git rev-parse HEAD)"`, "clean dedicated clone", "original deploy/production/.env", "--workflow Tests", "--on push"} {
		if !strings.Contains(out.String(), want) {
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
	if len(queue.pending) != 1 || <-queue.pending != rev {
		t.Fatal("expected one deployment")
	}
	if err := os.WriteFile(filepath.Join(dir, rev), []byte("handled\n"), 0600); err != nil {
		t.Fatal(err)
	}
	send(body, sig, 204)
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
	cmd := ListenCmd{Repository: "owner/repo", Port: 9417, Branch: "main"}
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
		{"owner/repo", 9417, "run forj deploy"},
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
