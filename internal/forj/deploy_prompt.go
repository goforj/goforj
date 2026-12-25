package forj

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

	"goforj.dev/internal/provision"
	"golang.org/x/term"
)

// firstRun keeps saved destinations, explicit flags and automation deterministic.
func (c *DeployCmd) firstRun(target deploymentTarget) bool {
	return target == (deploymentTarget{}) && !c.DryRun && !c.NoInteraction && !c.JSON && c.Revision == "" &&
		c.Host == "" && c.Domain == "" && c.Ingress == "" && len(c.Publish) == 0 && !c.Provision && !c.GrantDockerAccess
}

// deploymentTerminal leaves redirected streams available for unattended commands.
func deploymentTerminal() bool {
	return os.Getenv("CI") == "" && term.IsTerminal(int(os.Stdin.Fd())) &&
		term.IsTerminal(int(os.Stdout.Fd())) && term.IsTerminal(int(os.Stderr.Fd()))
}

var deploymentContextName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

// DeploymentTargetLabel names explicit destinations without exposing endpoint URLs.
// An offline preview cannot ask the installed Docker client to resolve conflicting overrides.
func DeploymentTargetLabel(host string) string {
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

// deploymentDockerChoice identifies the Enter key's destination without printing endpoint URLs.
func deploymentDockerChoice(ctx context.Context) string {
	if os.Getenv("DOCKER_HOST") != "" || os.Getenv("DOCKER_CONTEXT") != "" {
		return DeploymentTargetLabel("")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "docker", "context", "show").Output()
	name := strings.TrimSpace(string(raw))
	if err != nil || !deploymentContextName.MatchString(name) {
		return "the active Docker context"
	}
	return fmt.Sprintf("Docker context %q", name)
}

// askDestination finishes input validation before offering privileged host changes.
func (c *DeployCmd) askDestination(ctx context.Context, name string, web bool, in io.Reader, out io.Writer) error {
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
	choice := deploymentDockerChoice(ctx)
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
		fmt.Fprintln(out, "For public HTTPS, point DNS at this host and open ports 80 and 443.")
		for {
			domain, err := ask("Public domain for Let's Encrypt HTTPS (Enter to keep private)")
			if err != nil {
				return err
			}
			c.Domain, err = deploymentDomain(domain)
			if err == nil {
				break
			}
			fmt.Fprintln(out, "Enter a domain such as shop.example.com without a scheme, port or path.")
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
