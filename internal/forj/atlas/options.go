package atlas

import (
	"context"
	"strings"

	"github.com/goforj/goforj/atlas"
	"github.com/goforj/goforj/atlas/install"
)

// InstallOptions controls project-local Atlas files written by GoForj.
type InstallOptions struct {
	Root          string
	Agents        []string
	AllAgents     bool
	Guidelines    *bool
	Skills        *bool
	MCP           *bool
	NoInteraction bool
	DryRun        bool
}

// RunInstall writes Atlas-owned files and reconciles native guidance through GoForj.
func RunInstall(ctx context.Context, opts InstallOptions) (install.Result, error) {
	root := opts.Root
	if strings.TrimSpace(root) == "" {
		root = "."
	}
	request := install.HostRequest{
		Root:          root,
		Project:       atlas.Project(root),
		Agents:        opts.Agents,
		AllAgents:     opts.AllAgents,
		Guidelines:    opts.Guidelines,
		Skills:        opts.Skills,
		MCP:           opts.MCP,
		NoInteraction: opts.NoInteraction,
		DryRun:        opts.DryRun,
	}
	hostResult, err := install.NewHostInstaller().Install(ctx, request)
	if err != nil {
		return install.Result{}, err
	}
	return finishGuidance(root, hostResult, opts.DryRun)
}

// finishGuidance lets installation and update use the same native guidance writer and dry-run plan.
func finishGuidance(root string, hostResult install.HostResult, dryRun bool) (install.Result, error) {
	result := install.Result{Agents: hostResult.Agents, Files: hostResult.Files}
	if dryRun {
		plan, err := PlanGuidanceIntent(root, hostResult.Guidance)
		if err != nil {
			return result, err
		}
		result.Files = append(result.Files, plan.Updated...)
		return result, nil
	}
	_, err := ReconcileGuidanceIntent(root, hostResult.Guidance)
	return result, err
}
