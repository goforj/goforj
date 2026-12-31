package deploy

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"goforj.dev/internal/compose"
	"goforj.dev/project"
)

const proxyContainer = "forj-ingress"
const legacyProxyContainer = "forj-proxy"
const sharedProxyFormat = `{{if eq .State "running"}}running {{end}}{{.Names}} {{.Label "dev.goforj.proxy"}} {{.Label "dev.goforj.ingress.variant"}}`
const proxyOwner = "dev.goforj.proxy"

var dnsLabel = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
var errDomain = errors.New("expected a DNS name such as shop.example.com without a scheme, port or path")

// deploymentDomain restricts managed routes to one DNS name for the certificate and HTTP host.
func deploymentDomain(value string) (string, error) {
	name := strings.ToLower(strings.TrimSuffix(value, "."))
	if value == "" {
		return "", nil
	}
	if !strings.Contains(name, ".") || len(name) > 253 || net.ParseIP(name) != nil {
		return "", errDomain
	}
	for _, label := range strings.Split(name, ".") {
		if !dnsLabel.MatchString(label) {
			return "", errDomain
		}
	}
	return name, nil
}

// ingressAlias keeps Docker DNS labels within 63 bytes without changing the
// Compose project, volume names or route owner. Source project names start
// with a letter, so the numeric prefix cannot collide with a normal alias.
func ingressAlias(name, suffix string) string {
	if len(name)+len(suffix) <= 63 {
		return name + suffix
	}
	digest := sha256.Sum256([]byte(name))
	return fmt.Sprintf("0-forj-%x%s", digest[:16], suffix)
}

// webAlias is shared by route publication, inspection and recovery.
func webAlias(name string) string {
	return ingressAlias(name, "-web")
}

// route isolates the default App from other Projects and keeps databases off the proxy network.
func (s *deploymentStack) route(domain string) error {
	if domain == "" {
		return nil
	}
	if !s.defaultHTTP() {
		return fmt.Errorf("--domain requires a default HTTP App")
	}
	s.Domain = domain
	s.Networks = map[string]any{"default": map[string]any{}, "ingress": map[string]any{"external": true, "name": s.Name + "-ingress"}}
	s.Services[project.DefaultAppName]["networks"] = map[string]any{
		"default": map[string]any{},
		"ingress": map[string]any{"aliases": []string{webAlias(s.Name)}},
	}
	return nil
}

// proxyDocker keeps inspection failures separate from writes with an unknown outcome.
func proxyDocker(ctx context.Context, dockerArgs []string, args ...string) (string, error) {
	return runProxyDocker(ctx, dockerArgs, args, false)
}

// proxyDockerChange retains ownership when the daemon may outlive its client.
func proxyDockerChange(ctx context.Context, dockerArgs []string, args ...string) (string, error) {
	return runProxyDocker(ctx, dockerArgs, args, true)
}

// runProxyDocker preserves Docker diagnostics while applying the shared write completion policy.
func runProxyDocker(ctx context.Context, dockerArgs, args []string, change bool) (string, error) {
	cmd := compose.Docker(ctx, dockerArgs, args...)
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		out = exit.Stderr
	}
	if change {
		err = dockerChangeResult(ctx, cmd, err, nil)
	}
	if err != nil {
		return "", fmt.Errorf("proxy %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// sharedProxy records only a validated Docker name and the state needed for startup.
type sharedProxy struct {
	name, owner string
	running     bool
}

// warnNGINX flags a host-wide risk before an existing proxy can reload its workers.
func warnNGINX(owner string) {
	if owner == "nginx-v1" {
		deploymentProgress.Warnf("This host uses legacy NGINX. Route changes can interrupt requests to any App. Migrate the shared proxy to GoForj Ingress during maintenance.")
	}
}

// concurrentProxy allows for the interval between Docker reserving a name and listing the container.
func concurrentProxy(ctx context.Context, inspect func() (sharedProxy, error), cause error, launched bool) (sharedProxy, error) {
	for retry := 0; ; retry++ {
		proxy, err := inspect()
		if err != nil || proxy.name == legacyProxyContainer {
			return sharedProxy{}, errors.Join(cause, err)
		}
		if proxy.name == proxyContainer {
			return proxy, nil
		}
		// A container holding a published port is already visible. Only a name reservation can lag.
		if !launched || retry == 5 {
			return sharedProxy{}, cause
		}
		select {
		case <-ctx.Done():
			return sharedProxy{}, errors.Join(cause, ctx.Err())
		case <-time.After(100 * time.Millisecond << retry):
		}
	}
}

// sharedProxyImage builds only for a new HTTPS installation and pins trusted overrides by image ID.
func (s deploymentStack) sharedProxyImage(ctx context.Context, dockerArgs []string, arch, image string) (string, error) {
	if image == "" {
		var err error
		image, err = buildNativeIngress(ctx, dockerArgs, arch)
		if err != nil {
			return "", err
		}
	}
	// Pin the inspected ID so a concurrent re-tag cannot replace the selected image.
	info, err := proxyDocker(ctx, dockerArgs, "image", "inspect", "--format", `{{index .Config.Labels "dev.goforj.ingress"}} {{.Id}}`, "--", image)
	if err != nil {
		return "", fmt.Errorf("load the GoForj Ingress image on this Docker host first: %w", err)
	}
	kind, id, _ := strings.Cut(info, " ")
	digest, ok := strings.CutPrefix(id, "sha256:")
	if kind != "go-v1" || !ok || !validDockerID(digest) {
		return "", fmt.Errorf("managed HTTPS requires a GoForj Ingress image")
	}
	return id, nil
}

// launch reserves the host-wide name and public ports with one Docker command.
func (p sharedProxy) launch(ctx context.Context, dockerArgs []string, image string) error {
	args := []string{"run", "-d", "--pull=never", "--name", p.name, "--label", proxyOwner + "=" + p.owner,
		"--restart", "unless-stopped", "-p", "80:80", "-p", "443:443", "-v", "forj-ingress-data:/data"}
	if p.owner == "go-v1" {
		// Docker creates an absent source root-owned on the daemon host; operators control secret file permissions.
		args = append(args, "-v", "/etc/forj:/etc/forj:ro")
		// Allow the native server's 30-second drain to finish before Docker kills it.
		args = append(args, "--stop-timeout", "35")
	}
	_, err := proxyDockerChange(ctx, dockerArgs, append(args, image)...)
	return err
}

// prepareProxy checks ownership before reusing host-wide resources.
func (s *deploymentStack) prepareProxy(ctx context.Context, dockerArgs []string, arch, previousDomain string) error {
	if s.Domain == "" {
		return checkPrivateRoute(ctx, dockerArgs, s.Name, s.work.targetName())
	}
	run := func(args ...string) (string, error) { return proxyDocker(ctx, dockerArgs, args...) }
	inspect := func() (sharedProxy, error) {
		row, err := run("ps", "-a", "--filter", "name=^/forj-(ingress|proxy)$", "--format", sharedProxyFormat)
		if err != nil {
			return sharedProxy{}, err
		}
		return selectProxy(row)
	}
	proxy, err := inspect()
	if err != nil {
		return err
	}
	image := os.Getenv("FORJ_INGRESS_IMAGE")
	existingNGINX := proxy.owner == "nginx-v1"
	var createErr error
	if proxy.name == "" {
		createErr = checkPortConflicts(ctx, dockerArgs, "", []string{"tcp:80", "tcp:443"})
		launched := createErr == nil
		if launched {
			id, err := s.sharedProxyImage(ctx, dockerArgs, arch, image)
			if err != nil {
				return err
			}
			proxy = sharedProxy{name: proxyContainer, owner: "go-v1", running: true}
			createErr = proxy.launch(ctx, dockerArgs, id)
		}
		if errors.Is(createErr, errDockerExitUnconfirmed) {
			return createErr
		}
		if createErr != nil {
			// A different Project can claim the name or bind the ports between discovery and launch.
			// Never start its container mid-creation. The health check waits for it to become ready.
			proxy, err = concurrentProxy(ctx, inspect, createErr, launched)
			if err != nil {
				return err
			}
		}
	}
	container := proxy.name
	s.nativeProxy = proxy.owner == "go-v1"
	if image != "" && !s.nativeProxy {
		return fmt.Errorf("FORJ_INGRESS_IMAGE cannot replace an existing managed proxy")
	}
	warnNGINX(proxy.owner)
	if !proxy.running && createErr == nil {
		if _, err := proxyDockerChange(ctx, dockerArgs, "start", container); err != nil {
			return err
		}
	}
	s.legacyProxy = container == legacyProxyContainer
	switch {
	case s.legacyProxy:
		s.proxyEngine = "legacy Caddy"
	case s.nativeProxy:
		s.proxyEngine = "GoForj Ingress"
	default:
		s.proxyEngine = "nginx"
	}
	s.probeNGINX = existingNGINX && !proxy.running
	if !s.legacyProxy {
		if err := waitProxyHealth(ctx, func(ctx context.Context) error {
			_, err := proxyDocker(ctx, dockerArgs, "exec", container, "ingress", "health")
			return err
		}); err != nil {
			return errors.Join(createErr, err)
		}
	}
	if err := s.checkProjectRoute(ctx, dockerArgs, s.work.targetName(), previousDomain); err != nil {
		return err
	}
	if err := s.proxyRoute(ctx, dockerArgs, "check"); err != nil {
		return err
	}
	network := s.Name + "-ingress"
	// Inspect this Project's endpoints instead of listing every network on the shared proxy.
	info, err := run("network", "inspect", "-f", `{{range .Containers}}{{.Name}} {{end}}|{{index .Labels "dev.goforj.proxy"}}`, network)
	if err != nil {
		if _, err := proxyDockerChange(ctx, dockerArgs, "network", "create", "--label", proxyOwner+"="+s.Name, network); err != nil {
			return err
		}
	} else {
		members, owner, _ := strings.Cut(info, "|")
		if owner != s.Name {
			return fmt.Errorf("network %s belongs to another deployment", network)
		}
		if slices.Contains(strings.Fields(members), container) {
			return nil
		}
		s.probeNGINX = existingNGINX
	}
	_, err = proxyDockerChange(ctx, dockerArgs, "network", "connect", network, container)
	return err
}

// waitProxyHealth bounds both Docker calls and retry waits while ingress starts.
func waitProxyHealth(ctx context.Context, probe func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		err := probe(ctx)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("ingress did not start: %w\nRun docker logs --tail 50 forj-ingress on the Docker host", errors.Join(err, ctx.Err()))
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// checkReconnectedRoute waits for NGINX to refresh Docker DNS after a network outage.
// TLS alone can succeed while the old upstream is still unavailable.
func (s deploymentStack) checkReconnectedRoute(ctx context.Context, args []string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	const probe = `if [ -f /etc/ingress/ca.pem ]; then export CURL_CA_BUNDLE=/etc/ingress/ca.pem; fi
exec curl -q --noproxy '*' --resolve "$1:443:127.0.0.1" --max-time 2 --retry 4 --retry-delay 1 --retry-max-time 5 \
  --silent --show-error --output /dev/null --write-out '%{http_code}' "https://$1/-/ready"`
	status, err := proxyDocker(ctx, args, "exec", proxyContainer, "sh", "-ec", probe, "probe", s.Domain)
	if err != nil {
		return err
	}
	if status != "200" {
		return fmt.Errorf("expected HTTP 200, got %q", status)
	}
	return nil
}

// selectProxy preserves existing Caddy hosts and refuses to take over unowned containers.
func selectProxy(containers string) (sharedProxy, error) {
	row, running := strings.CutPrefix(strings.TrimSpace(containers), "running ")
	switch row {
	case "":
		return sharedProxy{}, nil
	case proxyContainer + " go-v1 pooled":
		return sharedProxy{name: proxyContainer, owner: "go-v1", running: running}, nil
	case proxyContainer + " nginx-v1", proxyContainer + " go-v1", legacyProxyContainer + " v1":
		name, owner, _ := strings.Cut(row, " ")
		return sharedProxy{name: name, owner: owner, running: running}, nil
	default:
		return sharedProxy{}, fmt.Errorf("expected one GoForj-managed proxy, check docker ps -a for %s and %s", proxyContainer, legacyProxyContainer)
	}
}

// proxyRoute checks ownership again under the proxy lock when publishing a healthy service.
func (s deploymentStack) proxyRoute(ctx context.Context, dockerArgs []string, action string) error {
	if s.Domain == "" {
		return nil
	}
	upstream := webAlias(s.Name) + ":" + s.httpPort()
	run := proxyDocker
	if action == "publish" {
		run = proxyDockerChange
	}
	if !s.legacyProxy {
		if action == "publish" {
			action = "register"
		}
		_, err := run(ctx, dockerArgs, "exec", proxyContainer, "ingress", action, "--project", s.Name, "--domain", s.Domain, "--upstream", upstream)
		return err
	}
	_, err := run(ctx, dockerArgs, "exec", legacyProxyContainer, "sh", "-ec", proxyUpdate, "route", s.Name, s.Domain, upstream, action)
	return err
}

// proxyUpdate retains idle upstream connections through short bursts. The default
// pool exhausted the available source ports under sustained single-App traffic.
const proxyUpdate = `
exec 9>/data/route.lock
flock 9
cd /data/routes
file="$1.caddy"
for route in *.caddy; do
    [ -f "$route" ] || continue
    if [ "$route" != "$file" ] && [ "$(head -n 1 "$route")" = "$2 {" ]; then
        echo "$2 is already routed by ${route%.caddy}" >&2
        exit 1
    fi
done
[ "$4" = publish ] || exit 0
cat > "$file.new" <<EOF
$2 {
	reverse_proxy $3 {
		transport http {
			keepalive_idle_conns_per_host 128
		}
	}
}
EOF
if [ -e "$file" ]; then cp "$file" "$file.old"; fi
mv "$file.new" "$file"
if ! caddy reload --config /data/Caddyfile --adapter caddyfile; then
    if [ -e "$file.old" ]; then mv "$file.old" "$file"; else unlink "$file"; fi
    exit 1
fi
if [ -e "$file.old" ]; then unlink "$file.old"; fi
`
