package deploy

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/provision"
	"golang.org/x/term"
)

// firstRun keeps saved destinations, explicit flags and automation deterministic.
func (c *Cmd) firstRun(configured bool) bool {
	return !configured && !c.DryRun && !c.NoInteraction && !c.JSON && c.Revision == "" &&
		c.Host == "" && c.Domain == "" && c.Ingress == "" && len(c.Publish) == 0 && !c.Provision && !c.GrantDockerAccess
}

// approveDeploy only supplies the missing consent flags. Reconstructing a
// replacement command can drop routing choices or expose a private file path.
func (c Cmd) approveDeploy(d destination, host string) error {
	reason := deployWarning
	if c.EnvFile != "" {
		reason += ". --env-file replaces the complete settings file for this Project"
	}
	switch {
	case len(c.Publish) == 1 && c.Publish[0] == "none":
		reason += ". --publish none closes the published TCP and UDP ports for this Project"
	case len(c.Publish) > 0:
		reason += ". --publish replaces the saved port list and binds ports on all IPv4 interfaces"
	}
	var flags []string
	if c.Target == "" {
		flags = append(flags, "--target", d.name)
	}
	if !c.NoInteraction {
		flags = append(flags, "--no-interaction")
	}
	hint := strings.Join(flags, " ") + " with the same deploy command"
	return approveOperation(d.name, d.project, host, c.Target != "", c.NoInteraction, reason, hint)
}

// deploymentTerminal keeps prompts on stderr when the operator pipes the report through tee.
func deploymentTerminal() bool {
	return os.Getenv("CI") == "" && term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stderr.Fd()))
}

var deploymentContextName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

// targetLabel names explicit destinations without exposing endpoint URLs.
// An offline preview cannot ask the installed Docker client to resolve conflicting overrides.
func targetLabel(host string) string {
	if host != "" {
		return host
	}
	if name := os.Getenv("DOCKER_CONTEXT"); name != "" {
		if os.Getenv("DOCKER_HOST") != "" {
			return "the Docker environment (both DOCKER_HOST and DOCKER_CONTEXT are set)"
		}
		if deploymentContextName.MatchString(name) {
			return fmt.Sprintf("Docker context %q", name)
		}
		return "the context selected by DOCKER_CONTEXT"
	}
	if os.Getenv("DOCKER_HOST") != "" {
		return "the host selected by DOCKER_HOST"
	}
	return "the active Docker context"
}

// pinDockerContext resolves the mutable CLI default once. Explicit endpoints are already
// scoped to the invocation and may depend on Docker's own TLS and precedence rules.
func pinDockerContext(ctx context.Context, host string) (context.Context, error) {
	if host != "" || os.Getenv("DOCKER_HOST") != "" || os.Getenv("DOCKER_CONTEXT") != "" || compose.DockerContext(ctx) != "" {
		return ctx, nil
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(probe, "docker", "context", "show").Output()
	if err != nil {
		return nil, fmt.Errorf("cannot select the active Docker context. Check docker context show and docker info: %w", err)
	}
	name := strings.TrimSpace(string(raw))
	if !deploymentContextName.MatchString(name) {
		return nil, errors.New("cannot identify the current Docker context. Check docker context show")
	}
	return compose.WithDockerContext(ctx, name), nil
}

// deploymentDockerChoice names the same destination the following Docker commands will use.
func deploymentDockerChoice(ctx context.Context, host string) string {
	if name := compose.DockerContext(ctx); host == "" && name != "" {
		return fmt.Sprintf("Docker context %q", name)
	}
	return targetLabel(host)
}

// askDestination finishes input validation before offering privileged host changes.
func (c *Cmd) askDestination(ctx context.Context, name string, web bool, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	ask := func(prompt string) (string, error) {
		fmt.Fprint(out, prompt+" ")
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				return "", err
			}
			return "", errors.New("deployment cancelled")
		}
		return strings.TrimSpace(scanner.Text()), nil
	}
	fmt.Fprintf(out, "Deploy %s to production\n", name)
	choice := deploymentDockerChoice(ctx, "")
	for {
		host, err := ask("SSH host (user@host, Enter for " + choice + ")")
		if err != nil {
			return err
		}
		if host != "" {
			if _, err := provision.SSHArgs(host); err != nil {
				fmt.Fprintln(out, err)
				continue
			}
		}
		c.Host = host
		break
	}
	if web {
		fmt.Fprintln(out, "For public HTTPS, point DNS at this host and open ports 80 and 443. Let's Encrypt is the default.")
		for {
			domain, err := ask("Public domain for HTTPS (Enter to keep private)")
			if err != nil {
				return err
			}
			c.Domain, err = deploymentDomain(domain)
			if err == nil {
				break
			}
			fmt.Fprintln(out, err)
		}
	}
	if c.Host == "" {
		return nil
	}
	confirm := func() error {
		answer, err := ask("Apply these changes on " + c.Host + " and deploy? [y/N]")
		if err != nil {
			return err
		}
		if !strings.EqualFold(answer, "y") && !strings.EqualFold(answer, "yes") {
			return errors.New("deployment cancelled before installation")
		}
		return nil
	}
	return provision.Deploy(ctx, c.Host, provision.Options{Confirm: confirm, Verbose: c.Verbose}, out)
}
