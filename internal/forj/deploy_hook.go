package forj

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/rogpeppe/go-internal/lockedfile"
	"goforj.dev/command"
)

// DeployListenCmd handles signed GitHub events in a dedicated production checkout.
type DeployListenCmd struct {
	Repository string
	Branch     string
	On         string
	Workflow   string
	Port       int
}

// Define exposes only a loopback listener so operators can use an existing TLS endpoint.
func (c *DeployListenCmd) Define(cmd *command.Command) {
	cmd.Name("deploy:listen").Summary("Receive signed GitHub events and fast-forward a dedicated deployment checkout")
	cmd.Description(`Deploy once from a dedicated clone on main. Set FORJ_WEBHOOK_SECRET to the same
random secret of at least 32 bytes used by the GitHub webhook.

  forj deploy:listen owner/shop
  forj deploy:listen owner/shop --on push

Forward HTTPS POST requests to http://127.0.0.1:9417/deploy. Send JSON for
Workflow runs (default, after CI succeeds) or Pushes (with --on push).`)
	cmd.Arg(&c.Repository).Help("GitHub repository in owner/name form")
	cmd.Flag(&c.Branch).Default("main").Help("Local and origin production branch")
	cmd.Flag(&c.On).Default("success").In("push", "success").Help("Deploy on push or after a successful workflow")
	cmd.Flag(&c.Workflow).Default("CI").Help("Exact workflow name for successful builds")
	cmd.Flag(&c.Port).Default(9417).Help("Loopback listener port")
}

type githubDeployEvent struct {
	Repository struct {
		FullName string `json:"full_name"`
	}
	Ref         string
	After       string
	Action      string
	WorkflowRun struct {
		Name           string
		Event          string
		Conclusion     string
		HeadBranch     string `json:"head_branch"`
		HeadSHA        string `json:"head_sha"`
		HeadRepository struct {
			FullName string `json:"full_name"`
		} `json:"head_repository"`
	} `json:"workflow_run"`
}

// revision authorizes a single event type per receiver so a push cannot bypass the build gate.
func (c *DeployListenCmd) revision(event string, body []byte) string {
	var payload githubDeployEvent
	if json.Unmarshal(body, &payload) != nil || payload.Repository.FullName != c.Repository {
		return ""
	}
	if c.On == "push" && event == "push" && payload.Ref == "refs/heads/"+c.Branch && deploymentCommit.MatchString(payload.After) && strings.Trim(payload.After, "0") != "" {
		return payload.After
	}
	run := payload.WorkflowRun
	if c.On == "success" && event == "workflow_run" && payload.Action == "completed" && run.Name == c.Workflow && run.Event == "push" && run.Conclusion == "success" && run.HeadRepository.FullName == c.Repository && run.HeadBranch == c.Branch && deploymentCommit.MatchString(run.HeadSHA) {
		return run.HeadSHA
	}
	return ""
}

// handler acknowledges accepted revisions only after the durable queue file is closed.
func (c *DeployListenCmd) handler(secret []byte, dir string, notify func(string)) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /deploy", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
		if err != nil {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		mac := hmac.New(sha256.New, secret)
		mac.Write(body)
		sig, ok := strings.CutPrefix(r.Header.Get("X-Hub-Signature-256"), "sha256=")
		digest, err := hex.DecodeString(sig)
		if !ok || err != nil || !hmac.Equal(mac.Sum(nil), digest) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		rev := c.revision(r.Header.Get("X-GitHub-Event"), body)
		if rev == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		file, err := os.OpenFile(filepath.Join(dir, rev), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if os.IsExist(err) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if err != nil || file.Close() != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		notify(rev)
		w.WriteHeader(http.StatusAccepted)
	})
	return mux
}

// Run keeps the webhook secret out of child Git and App processes.
func (c *DeployListenCmd) Run(ctx context.Context) error {
	secret := os.Getenv("FORJ_WEBHOOK_SECRET")
	if len(secret) < 32 {
		return errors.New("set FORJ_WEBHOOK_SECRET to a dedicated random secret of at least 32 bytes")
	}
	if err := os.Unsetenv("FORJ_WEBHOOK_SECRET"); err != nil {
		return err
	}
	if owner, repo, ok := strings.Cut(c.Repository, "/"); !ok || owner == "" || repo == "" || strings.Contains(repo, "/") {
		return errors.New("expected a GitHub repository in owner/name form")
	}
	if c.Port < 1 || c.Port > 65535 {
		return errors.New("expected a port between 1 and 65535")
	}
	if err := verifyListenerTarget(ctx); err != nil {
		return fmt.Errorf("%w\nFor a new clone, run forj deploy --host USER@HOST --revision \"$(git rev-parse HEAD)\"", err)
	}
	if err := c.checkBranch(ctx); err != nil {
		return err
	}
	dir := filepath.Join("_data", "forj", "hooks")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", c.Port))
	if err != nil {
		return err
	}
	queue := newDeploymentQueue()
	queue.rescan <- struct{}{}
	server := &http.Server{Handler: c.handler([]byte(secret), dir, queue.notify), ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second}
	defer server.Close()
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	deploymentProgress.Infof("Listening on http://%s/deploy for %s", listener.Addr(), c.Repository)
	for {
		var revision string
		select {
		case <-ctx.Done():
			return nil
		case err := <-done:
			return err
		case revision = <-queue.pending:
		case <-queue.rescan:
		}
		if err := c.drain(ctx, dir, revision); err != nil {
			deploymentProgress.Errorf("Deployment queue: %v", err)
		}
	}
}

// deploymentQueue uses the durable markers as its fallback when bursts outpace the worker.
type deploymentQueue struct {
	pending chan string
	rescan  chan struct{}
}

// newDeploymentQueue bounds memory independently of the number of deliveries.
func newDeploymentQueue() deploymentQueue {
	return deploymentQueue{pending: make(chan string, 64), rescan: make(chan struct{}, 1)}
}

// notify never blocks GitHub on a running build. One scan covers all overflow markers.
func (q deploymentQueue) notify(revision string) {
	select {
	case q.pending <- revision:
	default:
		select {
		case q.rescan <- struct{}{}:
		default:
		}
	}
}

// checkBranch rejects detached, unrelated or dirty checkouts before accepting or merging events.
func (c *DeployListenCmd) checkBranch(ctx context.Context) error {
	branch, err := exec.CommandContext(ctx, "git", "symbolic-ref", "--short", "HEAD").Output()
	if err != nil || strings.TrimSpace(string(branch)) != c.Branch {
		return fmt.Errorf("check out branch %s in a dedicated deployment clone", c.Branch)
	}
	if err := checkDeploymentChanges(ctx); err != nil {
		return fmt.Errorf("%w. Inspect git status before starting the listener. Use forj deploy --host USER@HOST --revision \"$(git rev-parse HEAD)\" in a clean clone to isolate generated files", err)
	}
	return nil
}

// drain serializes accepted deliveries and keeps successful markers across receiver restarts.
func (c *DeployListenCmd) drain(ctx context.Context, dir, revision string) error {
	unlock, err := lockedfile.MutexAt(filepath.Join(dir, "queue.lock")).Lock()
	if err != nil {
		return err
	}
	defer unlock()
	revisions := []string{revision}
	if revision == "" {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		revisions = make([]string, 0, len(entries))
		for _, entry := range entries {
			revisions = append(revisions, entry.Name())
		}
	}
	for _, rev := range revisions {
		if !deploymentCommit.MatchString(rev) {
			continue
		}
		path := filepath.Join(dir, rev)
		info, err := os.Stat(path)
		if os.IsNotExist(err) {
			// A recovery scan may have already processed and removed a failed delivery.
			continue
		}
		if err != nil {
			return err
		}
		if info.Size() != 0 {
			continue
		}
		if err := c.deliver(ctx, rev); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			deploymentProgress.Errorf("Deployment %s failed, redeliver the event to retry: %v", rev, err)
			if err := os.Remove(path); err != nil {
				return err
			}
			continue
		}
		if err := writeFileAtomically(path, []byte("handled\n"), 0600); err != nil {
			return err
		}
	}
	return nil
}

// deliver verifies the branch tip with origin instead of trusting event order or fetching arbitrary objects.
func (c *DeployListenCmd) deliver(ctx context.Context, rev string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	if err := c.checkBranch(ctx); err != nil {
		return err
	}
	run := func(program string, args ...string) error {
		cmd := exec.CommandContext(ctx, program, args...)
		cmd.Stderr, cmd.Stdout = os.Stderr, os.Stderr
		return cmd.Run()
	}
	if err := run("git", "fetch", "--no-tags", "origin", "refs/heads/"+c.Branch); err != nil {
		return err
	}
	tip, err := exec.CommandContext(ctx, "git", "rev-parse", "--verify", "FETCH_HEAD").Output()
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(tip)) != rev {
		deploymentProgress.Infof("Ignoring superseded revision %s", rev)
		return nil
	}
	if err := run("git", "merge", "--ff-only", "--no-overwrite-ignore", rev); err != nil {
		return err
	}
	if err := verifyListenerTarget(ctx); err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	return run(executable, "deploy", "--revision", rev)
}
