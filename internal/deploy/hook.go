package deploy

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
	"runtime"
	"strings"
	"time"

	"goforj.dev/command"
	"goforj.dev/internal/clioutput"
)

// ListenCmd handles signed GitHub events in a dedicated production checkout.
type ListenCmd struct {
	Repository    string
	Branch        string
	On            string
	Workflow      string
	Port          int
	Target        string
	bound         bool
	host          string
	dockerContext string
	project       string
	module        string
	daemon        string
}

// Define exposes only a loopback listener so operators can use an existing TLS endpoint.
func (c *ListenCmd) Define(cmd *command.Command) {
	cmd.Name("deploy:listen").Summary("Receive signed GitHub events and fast-forward a dedicated deployment checkout")
	cmd.Description(`Start in a clean dedicated clone on the production branch (main by default).
Commit deploy.yaml with the shared production target. Production secrets and release
history stay on the Docker host. Deploy the current commit once before listening.

  forj deploy --target production --revision "$(git rev-parse HEAD)" --no-interaction

Set FORJ_WEBHOOK_SECRET to the same random secret of at least 32 bytes used by
the GitHub webhook.

  forj deploy:listen owner/shop
  forj deploy:listen owner/shop --workflow Tests
  forj deploy:listen owner/shop --on push

Forward HTTPS POST requests to http://127.0.0.1:9417/deploy. Send JSON for
Workflow runs (after CI succeeds by default) or Pushes (with --on push).`)
	cmd.Arg(&c.Repository).Placeholder("OWNER/REPOSITORY").Help("GitHub repository in owner/name form")
	cmd.Flag(&c.Branch).Default("main").Help("Local and origin production branch")
	cmd.Flag(&c.On).Default("success").In("push", "success").Help("Deploy on push or after a successful workflow")
	cmd.Flag(&c.Workflow).Default("CI").Help("Exact workflow name for successful builds")
	cmd.Flag(&c.Target).Help("Target to pin at startup, defaulting to the selection or sole shared target")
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
func (c *ListenCmd) revision(event string, body []byte) string {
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

// handler acknowledges accepted revisions only after the marker and its directory are synced.
func (c *ListenCmd) handler(secret []byte, dir string, notify func(string)) http.Handler {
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
		created, pending, err := acceptDeliveryMarker(filepath.Join(dir, rev))
		if err != nil {
			deploymentProgress.Errorf("Could not queue deployment %s: %v", rev, err)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if pending {
			notify(rev)
		}
		if created {
			w.WriteHeader(http.StatusAccepted)
		} else {
			w.WriteHeader(http.StatusNoContent)
		}
	})
	return mux
}

// Run keeps the webhook secret out of child Git and App processes.
func (c *ListenCmd) Run(ctx context.Context) error {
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
	ctx, stop := deploymentSignals(ctx)
	defer stop()
	if err := c.verifyTarget(ctx); err != nil {
		return err
	}
	if err := c.checkBranch(ctx); err != nil {
		return err
	}
	dir := c.queueDirectory()
	if err := prepareDeliveryDirectory(dir); err != nil {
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
	deploymentProgress.Infof("Listening on http://%s/deploy for %s · %s · %s", listener.Addr(), c.Repository, c.Target, c.project)
	c.startupFeedback(ctx)
	if runtime.GOOS == "windows" {
		deploymentProgress.Warnf("Windows flushes delivery files but cannot sync queue directories. After a power loss, check %s for missed or unconfirmed deployments before redelivering", deploymentCommand(c.Target, "deploy:status"))
	}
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
		if err := retryDeploymentQueue(ctx, func() error { return c.drain(ctx, dir, revision) }); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			deploymentProgress.Errorf("Deployment queue retries exhausted: %v. Inspect %s and the markers in %s before redelivery or restart", err, deploymentCommand(c.Target, "deploy:status"), dir)
		}
	}
}

// startupFeedback makes the active gate visible without requiring local workflow files.
func (c *ListenCmd) startupFeedback(ctx context.Context) {
	if c.On == "push" {
		deploymentProgress.Infof("Deploy on pushes to %s", c.Branch)
		return
	}
	deploymentProgress.Infof("Deploy after %q succeeds on a push to %s", c.Workflow, c.Branch)
	path, _, err := deploymentWorkflowLocation(ctx, c.Target)
	var matched bool
	var example string
	if err == nil {
		matched, example, err = discoverPushWorkflow(path, c.Branch, c.Workflow)
	}
	if err != nil {
		deploymentProgress.Warnf("Could not inspect local workflows: %v. Verify that %q listens for pushes to %s", err, c.Workflow, c.Branch)
		return
	}
	if matched {
		return
	}
	if example == "" {
		deploymentProgress.Warnf("No local workflow named %q in %s listens for pushes to %q. Check the workflow name and branch in GitHub", c.Workflow, filepath.Dir(path), c.Branch)
		return
	}
	suffix := ""
	if c.Target != "" {
		suffix += " --target " + clioutput.ShellQuote(c.Target)
	}
	if c.Branch != "main" {
		suffix += " --branch " + clioutput.ShellQuote(c.Branch)
	}
	if c.Port != 9417 {
		suffix += fmt.Sprintf(" --port %d", c.Port)
	}
	deploymentProgress.Warnf("No local workflow named %q in %s listens for pushes to %q. To use the existing build, restart the listener with\n  forj deploy:listen %s --workflow %s%s", c.Workflow, filepath.Dir(path), c.Branch, clioutput.ShellQuote(c.Repository), example, suffix)
}

// checkBranch rejects detached, unrelated or dirty checkouts before accepting or merging events.
func (c *ListenCmd) checkBranch(ctx context.Context) error {
	branch, err := exec.CommandContext(ctx, "git", "symbolic-ref", "--short", "HEAD").Output()
	if err != nil || strings.TrimSpace(string(branch)) != c.Branch {
		return fmt.Errorf("check out branch %s in a dedicated deployment clone", c.Branch)
	}
	if err := checkDeploymentChanges(ctx); err != nil {
		return fmt.Errorf("%w. Inspect git status and use a clean dedicated clone before starting the listener", err)
	}
	return nil
}

// deliver verifies the branch tip with origin instead of trusting event order or fetching arbitrary objects.
func (c *ListenCmd) deliver(ctx context.Context, rev string) (runErr error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	defer func() {
		if runErr != nil && ctx.Err() != nil {
			runErr = errors.Join(runErr, ctx.Err())
		}
	}()
	current, err := c.checkoutDelivery(ctx, rev)
	if err != nil || !current {
		return err
	}
	d, err := c.destination()
	if err != nil {
		return err
	}
	cmd := Cmd{Target: d.name, Revision: rev, NoInteraction: true}
	return cmd.deployTo(ctx, d)
}

// checkoutDelivery advances the dedicated listener clone only to the signed
// branch tip. Resolve submodule commits after the tip check so an older event
// cannot fetch its own dependencies or change the working tree.
func (c *ListenCmd) checkoutDelivery(ctx context.Context, rev string) (bool, error) {
	if err := c.checkBranch(ctx); err != nil {
		return false, err
	}
	git := func(args ...string) error {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		cmd.Stderr, cmd.Stdout = os.Stderr, os.Stderr
		return cmd.Run()
	}
	if err := git("fetch", "--no-tags", "--no-recurse-submodules", "origin", "refs/heads/"+c.Branch); err != nil {
		return false, err
	}
	tip, err := exec.CommandContext(ctx, "git", "rev-parse", "--verify", "FETCH_HEAD").Output()
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(string(tip)) != rev {
		deploymentProgress.Infof("Ignoring superseded revision %s", rev)
		return false, nil
	}
	if err := git("merge", "--ff-only", "--no-overwrite-ignore", rev); err != nil {
		return false, err
	}
	// Match the recursive CI checkout, including dependencies of nested Projects.
	if err := git("submodule", "sync", "--recursive"); err != nil {
		return false, fmt.Errorf("sync the listener's dependency URLs with git submodule sync --recursive before redelivering: %w", err)
	}
	if err := git("submodule", "update", "--init", "--recursive", "--checkout"); err != nil {
		return false, fmt.Errorf("update the listener checkout with git submodule update --init --recursive before redelivering: %w", err)
	}
	return true, nil
}

// destination rejects branch changes that redirect subsequent webhook events.
func (c *ListenCmd) destination() (destination, error) {
	d, err := resolveDestination(c.Target, existingTarget)
	if err != nil {
		return destination{}, err
	}
	if !c.bound {
		return d, nil
	}
	if d.shared.Host != c.host || d.shared.Context != c.dockerContext {
		return destination{}, fmt.Errorf("deployment target %q changed host or Docker context. Review deploy.yaml and restart the listener", c.Target)
	}
	if c.project != d.project || c.module != d.module {
		return destination{}, fmt.Errorf("deployment target %q changed Compose project or Go module. Review .goforj.yml and restart the listener", c.Target)
	}
	d.selected.Daemon = c.daemon
	return d, nil
}

// verifyTarget records the selected target once so a running receiver cannot follow a later selection.
func (c *ListenCmd) verifyTarget(ctx context.Context) error {
	d, err := c.destination()
	if err != nil {
		return err
	}
	_, h, err := d.open(ctx)
	if err != nil {
		return err
	}
	if h.record.History.Active.Project == "" {
		return errors.New("deploy the first release before starting the listener")
	}
	c.Target, c.host, c.dockerContext = d.name, d.shared.Host, d.shared.Context
	c.project, c.module, c.daemon, c.bound = d.project, d.module, h.engine.id, true
	return nil
}
