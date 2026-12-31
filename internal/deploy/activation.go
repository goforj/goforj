package deploy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"goforj.dev/internal/compose"
)

// releaseActivation carries controller-only choices through migration and
// startup. Standalone Compose commands keep their attached terminal output.
type releaseActivation struct {
	imagesReady bool
	verbose     bool
}

// releaseRunner pins both promotion and recovery to a verified destination.
// Each invocation receives the exact release whose services it will start.
type releaseRunner func(ctx context.Context, release deploymentRelease, action string) error

// runOnHost runs Compose in the controller's critical section. A managed
// activation never re-enters CLI dispatch or delegates approval to a child.
func runOnHost(host string, verbose bool) releaseRunner {
	return func(ctx context.Context, r deploymentRelease, action string) error {
		d, err := r.composeBinding(host)
		if err != nil {
			return err
		}
		d.activation = &releaseActivation{imagesReady: action == "up", verbose: verbose}
		if action == "deploy" {
			images, err := r.prepareManagedImages(ctx, d, verbose)
			if err != nil {
				return err
			}
			d.activation.imagesReady = len(images) > 0
		}
		cmd, err := d.command(ctx, []string{action})
		if err != nil {
			return err
		}
		return activateDeployment(ctx, cmd, verbose)
	}
}

// composeBinding pins generated settings and migration diagnostics to the
// requested release, even when recovery starts in another checkout.
func (r deploymentRelease) composeBinding(host string) (composeDeployment, error) {
	binding, err := compose.ParseBinding([]byte(r.Binding))
	if err != nil {
		return composeDeployment{}, err
	}
	binding.Host = host
	d := composeDeployment{Binding: binding, generated: true, logsTarget: r.target}
	d.bindWorkspace(r)
	return d, nil
}

// activateDeployment streams explicit verbose output and preserves the last
// diagnostic lines on failure without buffering a whole Docker build.
func activateDeployment(ctx context.Context, cmd *exec.Cmd, verbose bool) error {
	var diagnostics composeDiagnostics
	if verbose {
		cmd.Stdout, cmd.Stderr = os.Stderr, io.MultiWriter(os.Stderr, &diagnostics)
	} else {
		cmd.Stdout, cmd.Stderr = io.Discard, &diagnostics
	}
	err := cmd.Run()
	err = dockerChangeResult(ctx, cmd, err, diagnostics.tail.Bytes())
	if err != nil && !verbose {
		if message := strings.TrimSpace(diagnostics.tail.String()); message != "" {
			return fmt.Errorf("Docker Compose failed: %w\n%s", err, message)
		}
		return fmt.Errorf("Docker Compose failed: %w", err)
	}
	return err
}

// composeDiagnostics bounds memory even for long builds with custom output.
type composeDiagnostics struct {
	tail bytes.Buffer
}

// Write retains the newest diagnostics because Compose prints the cause last.
func (d *composeDiagnostics) Write(p []byte) (int, error) {
	const limit = 32 << 10
	n := len(p)
	if n > limit {
		p = p[n-limit:]
	}
	if excess := d.tail.Len() + len(p) - limit; excess > 0 {
		d.tail.Next(excess)
	}
	d.tail.Write(p)
	return n, nil
}

// errDockerExitUnconfirmed distinguishes a lost Docker client from a definite write failure.
var errDockerExitUnconfirmed = errors.New("Docker disconnected before confirming the change")

// errDeploymentResultUnconfirmed prevents delivery retries after activation succeeded but recording or reporting failed.
var errDeploymentResultUnconfirmed = errors.New("deployment may have completed. Verify its result before retrying")

// afterActivation keeps a completed migration out of the retry queue when
// publishing the route, saving host history or reporting the result failed.
func afterActivation(err error) error {
	if err == nil {
		return nil
	}
	return errors.Join(errDeploymentResultUnconfirmed, err)
}

// runComposeChange protects the interval after Docker accepts a request and
// before its response reaches the CLI. An interrupted client cannot cancel a
// stop, restart or removal already in progress on the daemon.
func runComposeChange(ctx context.Context, cmd *exec.Cmd, out io.Writer) error {
	var diagnostics composeDiagnostics
	if cmd.Stderr == nil {
		cmd.Stderr = &diagnostics
	} else {
		cmd.Stderr = io.MultiWriter(cmd.Stderr, &diagnostics)
	}
	err := runDeploymentCommand(cmd, out)
	return dockerChangeResult(ctx, cmd, err, diagnostics.tail.Bytes())
}

// dockerChangeResult makes interrupted writes visible to the lock owner
// before any automatic recovery can race a pending Docker operation.
func dockerChangeResult(ctx context.Context, cmd *exec.Cmd, err error, diagnostics []byte) error {
	if err == nil || cmd.Process == nil || cmd.ProcessState != nil && cmd.ProcessState.Success() {
		return err
	}
	if cmd.ProcessState == nil || ctx.Err() != nil {
		return errors.Join(errDockerExitUnconfirmed, err)
	}
	// A shell can report the interrupt as a numeric status. SSH uses 255
	// when the transport ends without a remote result.
	switch cmd.ProcessState.ExitCode() {
	case -1, 130, 137, 143, 255:
		return errors.Join(errDockerExitUnconfirmed, err)
	}
	if exit, ok := err.(*exec.ExitError); ok && diagnostics == nil {
		// Cmd.Output captures stderr independently of its stdout result.
		diagnostics = exit.Stderr
	}
	if lostDockerTransport(diagnostics) {
		return errors.Join(errDockerExitUnconfirmed, err)
	}
	return err
}

// lostDockerTransport recognizes a daemon connection lost after Docker started.
// Docker can return 1 and embed SSH's 255 in stderr. Ordinary App or build
// failures mentioning an EOF must still allow recovery.
func lostDockerTransport(diagnostics []byte) bool {
	for line := range strings.SplitSeq(string(diagnostics), "\n") {
		if strings.Contains(line, "docker system dial-stdio] has exited with exit status 255") {
			return true
		}
		if !strings.Contains(line, "error during connect:") && !strings.Contains(line, "://docker.example.com/v") {
			continue
		}
		for _, reason := range []string{": EOF", "unexpected EOF", "connection reset by peer", "broken pipe", "i/o timeout", "context deadline exceeded"} {
			if strings.Contains(line, reason) {
				return true
			}
		}
	}
	return false
}

// runDeploymentCommand preserves subprocess exit codes inside a critical section.
func runDeploymentCommand(cmd *exec.Cmd, out io.Writer) error {
	if cmd.Stdin == nil {
		cmd.Stdin = os.Stdin
	}
	cmd.Stdout = out
	err := cmd.Run()
	if exit, ok := err.(*exec.ExitError); ok {
		return ExitError{exit}
	}
	return err
}
