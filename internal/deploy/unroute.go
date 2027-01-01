package deploy

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"goforj.dev/command"
	"goforj.dev/console"
)

// UnrouteCmd withdraws public access without stopping a Project or deleting its data.
type UnrouteCmd struct {
	Target        string
	NoInteraction bool
}

// Define makes removal independent of the App lifecycle.
func (c *UnrouteCmd) Define(cmd *command.Command) {
	cmd.Name("deploy:unroute").Summary("Remove this Project's managed HTTPS route and keep its services running")
	operationFlagsForTarget(cmd, &c.Target, &c.NoInteraction)
	cmd.Description(`Run this from any checkout with access to the deployment.
Clear FORJ_DOMAIN in CI first. FORJ_INGRESS only selects the proxy mode.
HTTPS stays off even if deploy.yaml still lists the domain.
Restore it with forj deploy --domain NAME.

TCP and UDP ports stay open, including any serving plain HTTP.
Close them with forj deploy --publish none.
If requests are still draining, retry forj deploy:unroute.`)
}

// Run requires the last successful deployment to match before withdrawing a live domain.
func (c *UnrouteCmd) Run(ctx context.Context) (runErr error) {
	ctx, h, err := openDeployment(ctx, c.Target)
	if err != nil {
		return err
	}
	target, history := h.pinnedTarget(), h.record.History
	domain := history.Active.Domain
	if target.Domain == "" && (domain == "" || target.Project == "") {
		return errors.New("no managed domain saved for this Project")
	}
	if target.Project != history.Active.Project || target.Domain != "" && target.Domain != domain {
		return errors.New("the saved route differs from the last deployment")
	}
	if err := h.approve("deploy:unroute", c.Target, c.NoInteraction, "Remove public HTTPS for "+domain); err != nil {
		return err
	}
	ctx, stop := deploymentSignals(ctx)
	defer stop()
	args := h.engine.args
	run := func(a ...string) (string, error) { return proxyDocker(ctx, args, a...) }
	release, err := h.lock(ctx, lockUnroute)
	if err != nil {
		return err
	}
	defer func() { runErr = h.unlock(runErr, release) }()
	if err := history.Active.verifyLive(ctx, args); err != nil {
		return err
	}
	owner, err := run("container", "inspect", "--format", `{{index .Config.Labels "dev.goforj.proxy"}}`, proxyContainer)
	if err != nil || (owner != "nginx-v1" && owner != "go-v1") {
		return fmt.Errorf("deploy:unroute requires a managed %s container on the saved host", proxyContainer)
	}
	warnNGINX(owner)
	route, err := projectRoute(ctx, args, target.Project)
	if err != nil {
		return err
	}
	if route.Domain != "" && (route.Domain != target.Domain || !strings.HasPrefix(route.Upstream, webAlias(target.Project)+":")) {
		return fmt.Errorf("the live route for %s differs from the saved main service. Check %s and finish any interrupted deployment before removing HTTPS", target.Project, deploymentCommand(h.name, "deploy:status"))
	}
	retry := deploymentCommand(h.name, "deploy:unroute")
	// Only the original request can remove a route. A retry after withdrawal
	// uses the last release's domain solely to finish draining its requests.
	if target.Domain != "" {
		if _, err := proxyDockerChange(ctx, args, "exec", proxyContainer, "ingress", "remove", "--project", target.Project, "--domain", domain); err != nil {
			return err
		}
		next := h.record
		next.Withdrawn = true
		if err := h.save(ctx, next); err != nil {
			return fmt.Errorf("HTTPS for %s is withdrawn but the domain is still saved. Retry %s before deploying again: %w", domain, retry, err)
		}
	}
	network := target.Project + "-ingress"
	attached, err := run("inspect", "-f", `{{range $key, $_ := .NetworkSettings.Networks}}{{println $key}}{{end}}`, proxyContainer)
	if err != nil {
		return fmt.Errorf("HTTPS for %s is withdrawn. Retry %s to disconnect the proxy: %w", domain, retry, err)
	}
	if slices.Contains(strings.Fields(attached), network) {
		stack := deploymentStack{Domain: domain, nativeProxy: owner == "go-v1"}
		if err := stack.drainIngress(ctx, args); err != nil {
			return fmt.Errorf("HTTPS for %s is withdrawn. Leave the network connected and retry %s after active requests finish: %w", domain, retry, err)
		}
		if _, err := proxyDockerChange(ctx, args, "network", "disconnect", network, proxyContainer); err != nil {
			return fmt.Errorf("HTTPS for %s is withdrawn. Retry %s to disconnect the proxy: %w", domain, retry, err)
		}
	}
	console.Successf("Removed HTTPS route for %s", domain)
	if target.Publish != "" {
		console.Infof("TCP and UDP ports are unchanged. Remove them with %s --publish none", deploymentCommand(h.name, "deploy"))
	}
	return nil
}
