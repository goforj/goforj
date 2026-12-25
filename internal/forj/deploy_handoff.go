package forj

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"goforj.dev/internal/compose"
	"goforj.dev/project"
)

// canOverlap limits duplicate processes to a generated HTTP service with no background roles.
func (s deploymentStack) canOverlap() bool {
	return s.Domain != "" && !s.legacyProxy && len(s.Migrations) == 0 &&
		slices.Equal(s.Roles[project.DefaultAppName].Roles, []string{"http"}) &&
		len(s.Name+"-handoff") <= 128
}

// activateRouted keeps the public route independent of Compose's stop-before-start replacement.
func (s deploymentStack) activateRouted(ctx context.Context, args []string, previous, next deploymentRelease, activate func(action string) error) error {
	regular := func() error {
		if err := activate("deploy"); err != nil {
			return err
		}
		return s.proxyRoute(ctx, args, "publish")
	}
	if !s.canOverlap() {
		return regular()
	}
	if _, err := os.Stat(filepath.Join(deploymentDir, "compose.override.yaml")); err == nil {
		return regular()
	} else if !os.IsNotExist(err) {
		return err
	}
	upstream, err := s.activeUpstream(ctx, args)
	if err != nil {
		return err
	}
	if upstream == "" {
		return regular()
	}
	name := s.Name + "-handoff"
	port := s.Services[project.DefaultAppName]["environment"].(map[string]string)["API_HTTP_PORT"]
	label := "dev.goforj.handoff=" + s.Name
	find := func() (string, error) {
		return proxyDocker(ctx, args, "ps", "-aq", "--no-trunc", "--filter", "name=^/"+name+"$", "--filter", "label="+label)
	}
	id, err := find()
	if err != nil {
		return err
	}
	if id != "" && upstream != name+":"+port {
		// A previous client can stop after switching back but before retiring its candidate.
		if err := s.drainIngress(ctx, args); err != nil {
			return err
		}
		if err := retireHandoff(ctx, args, id); err != nil {
			return err
		}
		id = ""
	}
	if id == "" && previous.compatible(next) && previous.Manifest == next.Manifest {
		return regular()
	}
	action := "deploy"
	if id == "" {
		if err := s.startHandoff(ctx, args, name, label); err != nil {
			return err
		}
		id, err = find()
		if err != nil {
			return err
		}
		if !validHandoffID(id) {
			return errors.New("expected one handoff container")
		}
		if err := waitHandoff(ctx, args, id, port); err != nil {
			return errors.Join(err, retireHandoff(ctx, args, id))
		}
		if _, err := proxyDocker(ctx, args, "exec", proxyContainer, "ingress", "register", "--project", s.Name, "--domain", s.Domain, "--upstream", name+":"+port); err != nil {
			return fmt.Errorf("switch HTTPS to %s, retry deployment to reconcile the route: %w", name, err)
		}
		// Compose run --build just built the default service. Other services and
		// candidates left by an interrupted deployment still require a full build.
		if len(s.Services) == 1 {
			action = "up"
		}
	} else if !validHandoffID(id) {
		return errors.New("expected one handoff container")
	}
	return s.replaceBehindHandoff(ctx, args, id, name, func() error { return activate(action) })
}

// replaceBehindHandoff keeps the candidate alive until both the replacement and route are confirmed.
func (s deploymentStack) replaceBehindHandoff(ctx context.Context, args []string, id, name string, activate func() error) error {
	if err := s.drainIngress(ctx, args); err != nil {
		return err
	}
	activationErr := activate()
	if activationErr != nil {
		// A failed activation may have restored the old release. A TCP listener alone is not readiness.
		ready, err := proxyDocker(ctx, args, "ps", "-q",
			"--filter", "label=com.docker.compose.project="+s.Name,
			"--filter", "label=com.docker.compose.service="+project.DefaultAppName,
			"--filter", "label=com.docker.compose.oneoff=False",
			"--filter", "health=healthy")
		if err != nil || len(strings.Fields(ready)) != 1 {
			return errors.Join(activationErr, err, fmt.Errorf("kept %s for HTTPS until a healthy service is available, retry deployment", name))
		}
	}
	if err := s.proxyRoute(ctx, args, "publish"); err != nil {
		return errors.Join(activationErr, fmt.Errorf("kept %s for HTTPS, retry deployment: %w", name, err))
	}
	if err := s.drainIngress(ctx, args); err != nil {
		return errors.Join(activationErr, err)
	}
	return errors.Join(activationErr, retireHandoff(ctx, args, id))
}

// activeUpstream uses the host registry because fresh CI checkouts have no release history.
func (s deploymentStack) activeUpstream(ctx context.Context, args []string) (string, error) {
	raw, err := proxyDocker(ctx, args, "exec", proxyContainer, "ingress", "list")
	if err != nil {
		return "", err
	}
	var routes []struct{ Project, Domain, Upstream string }
	if err := json.Unmarshal([]byte(raw), &routes); err != nil {
		return "", fmt.Errorf("read ingress routes: %w", err)
	}
	for _, r := range routes {
		if r.Project == s.Name && r.Domain == s.Domain {
			return r.Upstream, nil
		}
	}
	return "", nil
}

// startHandoff uses a one-off container so Compose leaves the serving instance alone during replacement.
func (s deploymentStack) startHandoff(ctx context.Context, args []string, name, label string) error {
	deploymentProgress.Actionf("Checking replacement for %s before switching HTTPS", s.Domain)
	options := []string{"compose", "-p", s.Name, "-f", "compose.yaml", "run", "--build", "--no-deps", "--detach", "--name", name, "--label", label, project.DefaultAppName}
	cmd := exec.CommandContext(ctx, "docker", append(args, options...)...)
	cmd.Dir = deploymentDir
	cmd.Env = compose.Environment(len(args) > 0)
	return activateDeployment(cmd, false)
}

// validHandoffID disallows ambiguous matches or abbreviated identifiers when retiring a container.
func validHandoffID(id string) bool {
	_, err := hex.DecodeString(id)
	return len(id) == 64 && err == nil
}

// retireHandoff uses the immutable container ID after ingress has moved off the temporary name.
func retireHandoff(ctx context.Context, args []string, id string) error {
	if !validHandoffID(id) {
		return errors.New("expected one handoff container")
	}
	clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 50*time.Second)
	defer cancel()
	if _, err := proxyDocker(clean, args, "stop", id); err != nil {
		return err
	}
	_, err := proxyDocker(clean, args, "rm", id)
	return err
}

// waitHandoff runs the App's readiness check before allowing ingress to reach the candidate.
func waitHandoff(ctx context.Context, args []string, id, port string) error {
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	for {
		_, err := proxyDocker(ctx, args, "exec", id, "/app", "health", "--url", "http://127.0.0.1:"+port, "--fail")
		if err == nil {
			return nil
		}
		state, inspectErr := proxyDocker(ctx, args, "inspect", "--format", "{{.State.Status}}", id)
		if inspectErr != nil || state != "running" {
			return errors.Join(fmt.Errorf("replacement did not become ready: %w", err), inspectErr)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("replacement did not become ready: %w", err)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// drainIngress lets active requests finish before the outgoing App stops.
// Native ingress tracks requests per domain and has no shell or NGINX workers.
func (s deploymentStack) drainIngress(ctx context.Context, args []string) error {
	ctx, cancel := context.WithTimeout(ctx, 38*time.Second)
	defer cancel()
	if s.nativeProxy {
		_, err := proxyDocker(ctx, args, "exec", proxyContainer, "ingress", "drain", "--domain", s.Domain)
		if err != nil {
			return fmt.Errorf("drain ingress for %s: %w", s.Domain, err)
		}
		return nil
	}
	_, err := proxyDocker(ctx, args, "exec", proxyContainer, "sh", "-ec", strings.TrimSpace(`
for i in $(seq 1 330); do
  workers=$(ps -o args)
  if ! echo "$workers" | grep -q '^nginx: worker process is shutting down'; then exit 0; fi
  sleep 0.1
done
exit 1`))
	if err != nil {
		return fmt.Errorf("wait for previous ingress workers: %w", err)
	}
	return nil
}
