package forj

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDeploymentWebhook checks the raw body signature before accepting or deduplicating a release.
func TestDeploymentWebhook(t *testing.T) {
	rev := strings.Repeat("1", 40)
	body := `{"repository":{"full_name":"acme/shop"},"ref":"refs/heads/main","after":"` + rev + `"}`
	cmd := DeployListenCmd{Repository: "acme/shop", On: "push", Branch: "main"}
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
	cmd := DeployListenCmd{Repository: "acme/shop", On: "success", Branch: "main", Workflow: "CI"}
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
	cmd := DeployListenCmd{Repository: "owner/repo", Port: 9417, Branch: "main"}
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
