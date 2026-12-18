package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"goforj.dev/internal/toolchain"
	"goforj.dev/version"
)

// projectCommand keeps creation, upgrades and user configuration on the invoking launcher.
func projectCommand(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "new", "render", "completion", "__complete", "--version", "-v", "atlas:doctor", "atlas:eval":
		return false
	case "atlas:install", "atlas:update":
		return !slices.Contains(args, "--global") && !slices.Contains(args, "--help") && !slices.Contains(args, "--dry-run")
	case "atlas:mcp":
		return len(args) == 1
	}
	return !strings.HasPrefix(args[0], "-")
}

// dispatchProject preserves streams and the child exit status, including stdio MCP traffic.
func dispatchProject(args []string) {
	if !projectCommand(args) || !isGeneratedAppDir() {
		return
	}
	guidance := args[0] == "atlas:install" || args[0] == "atlas:update"
	target, err := toolchain.Resolve(context.Background(), ".")
	if guidance && err != nil {
		fmt.Fprintf(os.Stderr, "Warning: %v. Using the installed CLI for offline guidance.\n", err)
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if target.Path == "" {
		return
	}
	if guidance && !supportsRouting(target.Path) {
		fmt.Fprintf(os.Stderr, "GoForj %s predates Atlas routing. Using the installed guidance with this Project's module versions.\n", target.Version)
		return
	}
	if guidance {
		fmt.Fprintf(os.Stderr, "Atlas is using GoForj %s from go.mod. To use this CLI (%s), rerun %s with GOFORJ_TOOLCHAIN=local.\n", target.Version, version.Version, args[0])
	}
	cmd := exec.Command(target.Path, args...)
	cmd.Env = target.Environment(os.Environ())
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() >= 0 {
			os.Exit(exit.ExitCode())
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// supportsRouting keeps legacy installers from removing shared skills or downgrading the Project config.
func supportsRouting(path string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "atlas:mcp", "--help")
	cmd.Env = append(os.Environ(), "GOFORJ_TOOLCHAIN=local")
	output, err := cmd.CombinedOutput()
	return err == nil && bytes.Contains(output, []byte("--router"))
}
