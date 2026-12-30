package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/internal/atomicfile"
	"gopkg.in/yaml.v3"
)

// UnrouteCmd withdraws public access without stopping a Project or deleting its data.
type UnrouteCmd struct{}

// Define makes removal independent of the App lifecycle.
func (c *UnrouteCmd) Define(cmd *command.Command) {
	cmd.Name("deploy:unroute").Summary("Remove this Project's managed HTTPS route and keep its services running")
	cmd.Description(`Run this from the checkout that deployed the Project through GoForj Ingress.
Repeat deployments leave HTTPS off unless you supply a domain. Remove
FORJ_DOMAIN and FORJ_INGRESS from CI. Published TCP and UDP ports, including
any that forward plain HTTP, stay open until you run forj deploy --publish none.
If requests are still draining, retry forj deploy:unroute.`)
}

// Run requires the last successful deployment to match before withdrawing a live domain.
func (c *UnrouteCmd) Run(ctx context.Context) (runErr error) {
	unlock, err := lockDeployment()
	if err != nil {
		return err
	}
	defer unlock()
	target, err := deploymentDestination()
	if err != nil {
		return err
	}
	history, err := readDeploymentHistory()
	if err != nil {
		return err
	}
	domain := history.Active.Domain
	if target.Domain == "" && (domain == "" || target.Project == "") {
		return errors.New("no managed domain saved for this Project")
	}
	if target.Project != history.Active.Project || target.Domain != "" && target.Domain != domain {
		return errors.New("the saved route differs from the last deployment")
	}
	ctx, err = pinDockerContext(ctx, target.Host)
	if err != nil {
		return err
	}
	args, err := target.verifiedDocker(ctx, history.Active)
	if err != nil {
		return err
	}
	run := func(a ...string) (string, error) { return proxyDocker(ctx, args, a...) }
	release, err := lockDeploymentHost(ctx, args, target.Project)
	if err != nil {
		return err
	}
	defer func() { runErr = errors.Join(runErr, release()) }()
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
	if route.Domain != "" && (route.Domain != target.Domain || !strings.HasPrefix(route.Upstream, target.Project+"-web:")) {
		return fmt.Errorf("the live route for %s differs from the saved main service. Check forj deploy:status and finish any interrupted deployment before removing HTTPS", target.Project)
	}
	// Only the original request can remove a route. A retry after withdrawal
	// uses the last release's domain solely to finish draining its requests.
	if target.Domain != "" {
		if _, err := run("exec", proxyContainer, "ingress", "remove", "--project", target.Project, "--domain", domain); err != nil {
			return err
		}
		if err := forgetDomain(); err != nil {
			return fmt.Errorf("HTTPS for %s is withdrawn but the domain is still saved. Retry forj deploy:unroute before deploying again: %w", domain, err)
		}
	}
	network := target.Project + "-ingress"
	attached, err := run("inspect", "-f", `{{range $key, $_ := .NetworkSettings.Networks}}{{println $key}}{{end}}`, proxyContainer)
	if err != nil {
		return fmt.Errorf("HTTPS for %s is withdrawn. Retry forj deploy:unroute to disconnect the proxy: %w", domain, err)
	}
	if slices.Contains(strings.Fields(attached), network) {
		stack := deploymentStack{Domain: domain, nativeProxy: owner == "go-v1"}
		if err := stack.drainIngress(ctx, args); err != nil {
			return fmt.Errorf("HTTPS for %s is withdrawn. Leave the network connected and retry forj deploy:unroute after active requests finish: %w", domain, err)
		}
		if _, err := run("network", "disconnect", network, proxyContainer); err != nil {
			return fmt.Errorf("HTTPS for %s is withdrawn. Retry forj deploy:unroute to disconnect the proxy: %w", domain, err)
		}
	}
	console.Successf("Removed HTTPS route for %s", domain)
	if target.Publish != "" {
		console.Infof("TCP and UDP ports are unchanged. Remove them with forj deploy --publish none")
	}
	return nil
}

// forgetDomain prevents a repeat deploy from restoring HTTPS while old requests drain.
func forgetDomain() error {
	path := deploymentDir + ".yml"
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var binding map[string]any
	if err := yaml.Unmarshal(raw, &binding); err != nil {
		return err
	}
	binding["domain"] = ""
	if mode, _ := binding["ingress"].(string); legacyIngressMode(mode) {
		binding["ingress"] = ""
	}
	data, err := yaml.Marshal(binding)
	if err != nil {
		return err
	}
	return atomicfile.Write(path, append([]byte(deploymentHeader), data...), 0644)
}
