package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// ingressRoute keeps transport listeners out of the one-domain-per-Project checks.
type ingressRoute struct {
	Project, Domain, Upstream, Listen string
}

// ingressEndpoints maps container IDs to names on one Project's private network.
type ingressEndpoints map[string]struct{ Name string }

// restoreRoute repairs a port change after a non-overlapping rollback or interrupted switch.
// A completed handoff already updated the route. Leave any other intervening change alone.
func (s deploymentStack) restoreRoute(ctx context.Context, args []string, observed string) error {
	upstream, err := s.activeUpstream(ctx, args)
	if err != nil {
		return err
	}
	if upstream == webAlias(s.Name)+":"+s.httpPort() {
		return nil
	}
	if upstream != observed {
		return fmt.Errorf("HTTPS for %s changed during rollback", s.Domain)
	}
	return s.proxyRoute(ctx, args, "publish")
}

// pendingWithdrawal protects the last record of a draining domain until the proxy disconnects.
func (r deploymentRelease) pendingWithdrawal(ctx context.Context, args []string, domain string) (bool, error) {
	if r.Domain == "" || domain != "" {
		return false, nil
	}
	networks, err := proxyDocker(ctx, args, "ps", "--no-trunc",
		"--filter", "name=^/"+proxyContainer+"$", "--filter", "label="+proxyOwner, "--format", "{{.Networks}}")
	if err != nil {
		return false, fmt.Errorf("check proxy connection for %s: %w", r.Domain, err)
	}
	return slices.Contains(strings.Split(networks, ","), r.Project+"-ingress"), nil
}

// inspectIngressEndpoints uses Docker's network view independently of route registration and TLS.
func inspectIngressEndpoints(ctx context.Context, args []string, project string) ingressEndpoints {
	raw, err := proxyDocker(ctx, args, "network", "inspect", "--format", "{{json .Containers}}", project+"-ingress")
	var endpoints ingressEndpoints
	if err != nil || json.Unmarshal([]byte(raw), &endpoints) != nil {
		return nil
	}
	return endpoints
}

// routeState requires both the proxy and a running default App on the same network.
// Compose and Docker ps can abbreviate IDs. Container names may change with overrides.
func (endpoints ingressEndpoints) routeState(web []string) string {
	if endpoints == nil {
		return "unverified"
	}
	proxy, app := false, false
	for id, endpoint := range endpoints {
		if endpoint.Name == proxyContainer {
			proxy = true
			continue
		}
		for _, running := range web {
			if running != "" && strings.HasPrefix(id, running) {
				app = true
			}
		}
	}
	if proxy && len(web) == 0 {
		return "inactive"
	}
	if !proxy || !app {
		return "disconnected"
	}
	return "connected"
}

// projectRoute reads the host registry even when a fresh runner has no saved destination.
func projectRoute(ctx context.Context, args []string, project string) (ingressRoute, error) {
	raw, err := proxyDocker(ctx, args, "exec", proxyContainer, "ingress", "list")
	if err != nil {
		return ingressRoute{}, err
	}
	var routes []ingressRoute
	if err := json.Unmarshal([]byte(raw), &routes); err != nil {
		return ingressRoute{}, fmt.Errorf("read ingress routes: %w", err)
	}
	var found ingressRoute
	for _, route := range routes {
		if route.Project != project || route.Listen != "" {
			continue
		}
		domain, err := deploymentDomain(route.Domain)
		if err != nil || domain == "" || route.Upstream == "" || found.Domain != "" {
			return ingressRoute{}, fmt.Errorf("cannot identify one HTTPS route for %s. Check docker exec forj-ingress ingress list", project)
		}
		found = route
	}
	return found, nil
}

// managedHostProxy ignores custom proxies on hosts that only use private Compose services.
func managedHostProxy(ctx context.Context, args []string) (sharedProxy, error) {
	row, err := proxyDocker(ctx, args, "ps", "-a", "--filter", "name=^/forj-(ingress|proxy)$", "--filter", "label="+proxyOwner,
		"--format", sharedProxyFormat)
	if err != nil {
		return sharedProxy{}, err
	}
	return selectProxy(row)
}

// checkPrivateRoute prevents a fresh checkout or portable bundle from silently
// removing the network used by a public App. Unmanaged proxies remain independent.
func checkPrivateRoute(ctx context.Context, args []string, project, target string) error {
	proxy, err := managedHostProxy(ctx, args)
	if err != nil || proxy.name == "" {
		return err
	}
	if !proxy.running {
		// A stopped shared proxy need not block unrelated private Projects.
		network, err := proxyDocker(ctx, args, "network", "ls", "-q", "--filter", "label="+proxyOwner+"="+project)
		if err != nil || network == "" {
			return err
		}
		return fmt.Errorf("cannot check HTTPS for %s while %s is stopped. Start the proxy and retry", project, proxy.name)
	}
	stack := deploymentStack{Name: project, legacyProxy: proxy.name == legacyProxyContainer}
	return stack.checkProjectRoute(ctx, args, target, "")
}

// checkProjectRoute requires explicit withdrawal before changing a live hostname.
func (s deploymentStack) checkProjectRoute(ctx context.Context, args []string, target, previousDomain string) error {
	project, domain := s.Name, s.Domain
	if s.legacyProxy {
		const read = `file="/data/routes/$1.caddy"; if [ -f "$file" ]; then head -n 1 "$file"; fi`
		first, err := proxyDocker(ctx, args, "exec", legacyProxyContainer, "sh", "-ec", read, "route", project)
		if err != nil || first == "" {
			return err
		}
		live, err := deploymentDomain(strings.TrimSuffix(first, " {"))
		if err != nil || live == "" {
			return fmt.Errorf("cannot read the Caddy route for %s", project)
		}
		if live != domain {
			return fmt.Errorf("%s already uses managed Caddy HTTPS for %s. Run %s --domain %s from the Project root", project, live, deploymentCommand(target, "deploy"), live)
		}
		return nil
	}
	route, err := projectRoute(ctx, args, project)
	if err != nil {
		return fmt.Errorf("check existing HTTPS for %s before replacing services: %w", project, err)
	}
	live := route.Domain
	if live != "" && live != domain {
		return fmt.Errorf("%s already serves https://%s. Set FORJ_DOMAIN=%s in CI or run %s --domain %s from the Project root. To remove HTTPS, run %s from a Project checkout targeting this host", project, live, live, deploymentCommand(target, "deploy"), live, deploymentCommand(target, "deploy:unroute"))
	}
	// An interrupted withdrawal can leave requests in flight after the route
	// disappears. Without an upstream, replacement skips the normal handoff.
	if live == "" && previousDomain != "" {
		previous := deploymentStack{Domain: previousDomain, nativeProxy: s.nativeProxy}
		if err := previous.drainIngress(ctx, args); err != nil {
			return fmt.Errorf("HTTPS for %s is still draining. Retry %s after active requests finish: %w", previousDomain, deploymentCommand(target, "deploy:unroute"), err)
		}
	}
	return nil
}
