package forj

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"goforj.dev/internal/provision"
	"golang.org/x/term"
)

// firstRun keeps saved destinations, explicit flags and automation deterministic.
func (c *DeployCmd) firstRun(target deploymentTarget) bool {
	return target == (deploymentTarget{}) && !c.DryRun && !c.NoInteraction && !c.JSON && c.Revision == "" &&
		c.Host == "" && c.Domain == "" && c.Ingress == "" && !c.Provision && !c.GrantDockerAccess
}

// deploymentTerminal leaves redirected streams available for unattended commands.
func deploymentTerminal() bool {
	return os.Getenv("CI") == "" && term.IsTerminal(int(os.Stdin.Fd())) &&
		term.IsTerminal(int(os.Stdout.Fd())) && term.IsTerminal(int(os.Stderr.Fd()))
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
	for {
		host, err := ask("SSH host (user@host, Enter for the active Docker context)")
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
