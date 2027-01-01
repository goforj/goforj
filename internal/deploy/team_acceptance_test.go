//go:build !windows

package deploy

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestDeploymentTeamWebhookAcceptance owns the real receiver process for the opt-in team script.
func TestDeploymentTeamWebhookAcceptance(t *testing.T) {
	work := os.Getenv("FORJ_TEAM_ACCEPTANCE_WORK")
	if work == "" {
		t.Skip("run scripts/test-deployment-team.sh to enable the live host acceptance")
	}
	shop := os.Getenv("FORJ_TEAM_ACCEPTANCE_SHOP")
	if !filepath.IsAbs(work) || shop == "" {
		t.Fatal("expected an absolute fixture directory and unique Project name")
	}
	checkout := filepath.Join(work, "hook-shop")
	seed := filepath.Join(work, "seed-"+shop)
	command := func(dir, program string, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, program, args...)
		cmd.Dir = dir
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s failed: %v", program, err)
		}
		return strings.TrimSpace(string(out))
	}
	revision := command(seed, "git", "rev-parse", "HEAD")
	initial := command(checkout, "git", "rev-parse", "HEAD")
	if initial == revision {
		t.Fatal("the receiver must start behind the new source revision")
	}
	if command(checkout, "git", "status", "--porcelain") != "" {
		t.Fatal("the receiver must start in a clean clone")
	}

	secretBytes := make([]byte, 32)
	if _, err := rand.Read(secretBytes); err != nil {
		t.Fatal(err)
	}
	secret := hex.EncodeToString(secretBytes)
	reservation, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := reservation.Addr().(*net.TCPAddr).Port
	if err := reservation.Close(); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(work, "webhook.log")
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	listener := exec.Command(filepath.Join(work, "forj"), "deploy:listen", "fixture/"+shop,
		"--on", "push", "--target", "production", "--port", strconv.Itoa(port))
	listener.Dir, listener.Stdout, listener.Stderr = checkout, log, log
	listener.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "FORJ_WEBHOOK_SECRET=") {
			listener.Env = append(listener.Env, entry)
		}
	}
	listener.Env = append(listener.Env, "FORJ_WEBHOOK_SECRET="+secret)
	if err := listener.Start(); err != nil {
		log.Close()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- listener.Wait() }()
	pidPath := filepath.Join(work, "webhook.pid")
	t.Cleanup(func() {
		// The receiver and any active deploy child share this private process group.
		_ = syscall.Kill(-listener.Process.Pid, syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = syscall.Kill(-listener.Process.Pid, syscall.SIGKILL)
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Error("receiver did not exit after being killed")
			}
		}
		// A terminated receiver can leave a child behind during a failed build.
		_ = syscall.Kill(-listener.Process.Pid, syscall.SIGKILL)
		if err := os.Remove(pidPath); err != nil && !os.IsNotExist(err) {
			t.Error(err)
		}
		if err := log.Close(); err != nil {
			t.Error(err)
		}
		err := filepath.WalkDir(work, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() || (filepath.Ext(path) != ".log" && filepath.Ext(path) != ".json") {
				return err
			}
			data, err := os.ReadFile(path)
			if err == nil && bytes.Contains(data, []byte(secret)) {
				t.Error("webhook secret was exposed in a fixture transcript")
			}
			return err
		})
		if err != nil {
			t.Error(err)
		}
	})
	if err := os.WriteFile(pidPath, []byte(strconv.Itoa(listener.Process.Pid)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}}
	t.Cleanup(client.CloseIdleConnections)
	url := fmt.Sprintf("http://127.0.0.1:%d/deploy", port)
	send := func(ref string, signed bool) (int, error) {
		body, err := json.Marshal(map[string]any{
			"repository": map[string]string{"full_name": "fixture/" + shop},
			"ref":        ref, "after": revision,
		})
		if err != nil {
			return 0, err
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return 0, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-GitHub-Event", "push")
		if signed {
			mac := hmac.New(sha256.New, []byte(secret))
			mac.Write(body)
			req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		}
		response, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		defer response.Body.Close()
		_, err = io.Copy(io.Discard, response.Body)
		return response.StatusCode, err
	}
	deadline := time.Now().Add(time.Minute)
	for {
		if status, err := send("refs/heads/main", false); err == nil {
			if status != http.StatusUnauthorized {
				t.Fatalf("unsigned delivery returned %d", status)
			}
			break
		}
		select {
		case err := <-done:
			// Preserve the completion for cleanup without printing private logs.
			done <- err
			t.Fatalf("receiver exited before readiness: %v; inspect webhook.log", err)
		case <-time.After(200 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("receiver did not become ready; inspect webhook.log")
		}
	}
	argv := command(work, "ps", "-p", strconv.Itoa(listener.Process.Pid), "-o", "command=")
	if strings.Contains(argv, secret) || strings.Contains(argv, "FORJ_WEBHOOK_SECRET") {
		t.Fatal("receiver arguments exposed webhook credentials")
	}
	appID := func() string {
		t.Helper()
		return command(work, "docker", "ps", "-q", "--filter", "label=com.docker.compose.project="+shop+"-production",
			"--filter", "label=com.docker.compose.service=app", "--filter", "label=com.docker.compose.oneoff=False", "--filter", "health=healthy")
	}
	before := appID()
	if before == "" || strings.Contains(before, "\n") {
		t.Fatal("expected exactly one healthy App before webhook delivery")
	}
	if status, err := send("refs/heads/ignored", true); err != nil || status != http.StatusNoContent {
		t.Fatalf("ignored delivery: status %d, error %v", status, err)
	}
	if command(checkout, "git", "rev-parse", "HEAD") != initial {
		t.Fatal("unsigned or ignored delivery changed the receiver checkout")
	}
	if appID() != before {
		t.Fatal("unsigned or ignored delivery changed the running App")
	}
	if status, err := send("refs/heads/main", true); err != nil || status != http.StatusAccepted {
		t.Fatalf("signed delivery: status %d, error %v", status, err)
	}
	if status, err := send("refs/heads/main", true); err != nil || status != http.StatusNoContent {
		t.Fatalf("replayed delivery: status %d, error %v", status, err)
	}
	deadline = time.Now().Add(20 * time.Minute)
	for {
		markers, err := filepath.Glob(filepath.Join(checkout, "_data", "forj", "hooks", "*", revision))
		if err != nil {
			t.Fatal(err)
		}
		if len(markers) != 1 {
			t.Fatal("accepted delivery lost its durable marker; inspect webhook.log")
		}
		data, err := os.ReadFile(markers[0])
		if err != nil {
			t.Fatal(err)
		}
		if string(data) == "handled\n" {
			break
		}
		select {
		case err := <-done:
			done <- err
			t.Fatalf("receiver exited while deploying: %v; inspect webhook.log", err)
		case <-time.After(time.Second):
		}
		if time.Now().After(deadline) {
			t.Fatal("signed deployment did not finish; inspect webhook.log")
		}
	}
	if command(checkout, "git", "rev-parse", "HEAD") != revision {
		t.Fatal("receiver did not fast-forward to the signed source commit")
	}
	if status, err := send("refs/heads/main", true); err != nil || status != http.StatusNoContent {
		t.Fatalf("completed replay: status %d, error %v", status, err)
	}
	id := appID()
	if id == "" || strings.Contains(id, "\n") {
		t.Fatal("expected exactly one healthy webhook-deployed App")
	}
	if body := command(work, "docker", "exec", id, "wget", "-T", "5", "-qO-", "http://127.0.0.1:3000/api/v1/hello"); body != "Webhook team release" {
		t.Fatal("signed CLI deployment did not update the real API response")
	}
}
