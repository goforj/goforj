// Package provision prepares Docker and Compose over the user's existing SSH connection.
package provision

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

//go:embed scripts/v1/runtime.sh
var runtimeScript string

//go:embed scripts/v1/inspect.sh
var inspectScript string

//go:embed scripts/v1/apt.sh
var aptScript string

// hostChangedStatus lets the SSH client show the original destination without embedding it in a root script.
const hostChangedStatus = 75

var destination = regexp.MustCompile(`^([a-zA-Z0-9_][a-zA-Z0-9_.-]*@)?[a-zA-Z0-9][a-zA-Z0-9.-]*(:[0-9]+)?$`)

// SSHArgs accepts the same destination for Docker and the OpenSSH client.
func SSHArgs(host string) ([]string, error) {
	if !destination.MatchString(host) {
		return nil, errors.New("expected an SSH host in [user@]host[:port] form")
	}
	args := []string{"-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "ControlPath=none"}
	name, port, specified := strings.Cut(host, ":")
	if specified {
		number, err := strconv.ParseUint(port, 10, 16)
		if err != nil || number == 0 {
			return nil, errors.New("SSH port must be between 1 and 65535")
		}
		args = append(args, "-p", port)
	}
	return append(args, name), nil
}

// Host checks a new SSH session after installation so Docker access is verified as the deploy user.
func Host(ctx context.Context, host string, dryRun, grant bool, out io.Writer) error {
	return Deploy(ctx, host, Options{DryRun: dryRun, Grant: grant, Verbose: true}, out)
}

// Options separates explicit installation flags from a terminal approval of the displayed plan.
type Options struct {
	DryRun  bool
	Grant   bool
	Verbose bool
	Confirm func() error
}

// Deploy binds installation to the exact plan produced by this inspection.
func Deploy(ctx context.Context, host string, options Options, out io.Writer) error {
	args, err := SSHArgs(host)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	fmt.Fprintf(out, "Checking Docker on %s\n", host)
	state, err := inspect(ctx, args)
	if err != nil {
		return err
	}
	if state == "ready" {
		fmt.Fprintln(out, "Docker and Compose are ready")
		return nil
	}
	install, err := installation(state, options.Grant || options.Confirm != nil, options.DryRun, out)
	if err != nil || options.DryRun {
		return err
	}
	if options.Confirm != nil {
		if err := options.Confirm(); err != nil {
			return err
		}
	}
	cmd := exec.CommandContext(ctx, "ssh", append(args, install...)...)
	cmd.Stdin = strings.NewReader(runtimeScript + "\n" + aptScript)
	component := "Docker"
	if strings.HasPrefix(state, "docker-compose") {
		component = "Docker Compose"
	}
	var logs bytes.Buffer
	if options.Verbose {
		cmd.Stdout, cmd.Stderr = out, os.Stderr
	} else {
		fmt.Fprintf(out, "Installing %s on %s...\n", component, host)
		cmd.Stdout, cmd.Stderr = &logs, &logs
	}
	if err := cmd.Run(); err != nil {
		fmt.Fprint(out, logs.String())
		if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() == hostChangedStatus {
			return fmt.Errorf("Docker setup changed since inspection. Review the current plan with forj host:provision %s --dry-run", host)
		}
		return fmt.Errorf("install %s on %s: %w", component, host, err)
	}
	state, err = inspect(ctx, args)
	if err != nil {
		return err
	}
	if state != "ready" {
		return fmt.Errorf("verify Docker as %s: %s", host, state)
	}
	fmt.Fprintln(out, "Docker and Compose are ready")
	return nil
}

// inspect limits the read-only probe separately so an unresponsive daemon cannot trigger installation.
func inspect(ctx context.Context, args []string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh", append(args, "sh", "-s")...)
	cmd.Stdin = strings.NewReader(runtimeScript + "\n" + inspectScript)
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("inspect Docker over SSH: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}

// installation binds approval to the inspected package and keeps Docker group changes explicit.
func installation(state string, grant, dryRun bool, out io.Writer) ([]string, error) {
	switch state {
	case "inaccessible":
		return nil, errors.New("Docker CLI found but the daemon is unavailable to this login. Check the service and socket permissions")
	case "incomplete":
		return nil, errors.New("cannot safely add a Compose plugin to this Docker installation. Check docker compose version on the host")
	case "existing":
		return nil, errors.New("existing container runtime or Docker data found. Check the installation manually")
	}
	fields := strings.Fields(state)
	if len(fields) != 5 {
		return nil, errors.New("unexpected host inspection result")
	}
	osVersion := fields[1] + " " + fields[2]
	if osVersion != "debian 13" && osVersion != "ubuntu 24.04" {
		return nil, fmt.Errorf("unsupported host %s, expected Debian 13 or Ubuntu 24.04", osVersion)
	}
	if fields[3] != "x86_64" && fields[3] != "aarch64" {
		return nil, fmt.Errorf("unsupported host architecture %s", fields[3])
	}
	fmt.Fprintf(out, "%s (%s)\n", osVersion, fields[3])
	kind := fields[0]
	switch kind {
	case "docker-compose", "docker-compose-v2", "docker-compose-plugin":
		fmt.Fprintf(out, "Docker is running. Install only the Compose plugin (%s) from apt\n", kind)
		if fields[4] == "0" {
			return []string{"sh", "-s", "--", "keep", kind}, nil
		}
		fmt.Fprintln(out, "Use passwordless sudo. Docker group membership stays unchanged")
		return []string{"sudo", "-n", "sh", "-s", "--", "keep", kind}, nil
	case "client":
		if osVersion != "debian 13" {
			return nil, errors.New("only Debian 13 supports adding an engine to an existing docker-cli package")
		}
		fmt.Fprintln(out, "Keep the installed Docker CLI. Install Docker Engine and any missing Buildx or Compose packages from apt and enable Docker at boot")
	case "fresh":
		fmt.Fprintln(out, "Install Docker Engine, Buildx and Compose from apt and enable Docker at boot")
	default:
		return nil, errors.New("unexpected host inspection result")
	}
	if fields[4] == "0" {
		return []string{"sh", "-s", "--", "keep", kind}, nil
	}
	if !grant {
		if dryRun {
			fmt.Fprintln(out, "Requires passwordless sudo and --grant-docker-access for root-equivalent Docker group access")
			return nil, nil
		}
		return nil, errors.New("use a root login or pass --grant-docker-access to add the SSH user to the docker group (root-equivalent access)")
	}
	fmt.Fprintln(out, "Use passwordless sudo and add the SSH login to the docker group (root-equivalent access)")
	return []string{"sudo", "-n", "sh", "-s", "--", "grant", kind}, nil
}
