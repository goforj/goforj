package forj

import (
	"context"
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
const proxyOwner = "dev.goforj.proxy"
const proxyImage = "ghcr.io/goforj/ingress:" + ingressVersion

var dnsLabel = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

// deploymentDomain restricts managed routes to one DNS name for the certificate and HTTP host.
func deploymentDomain(value string) (string, error) {
	name := strings.ToLower(strings.TrimSuffix(value, "."))
	if value == "" {
		return "", nil
	}
	if !strings.Contains(name, ".") || len(name) > 253 || net.ParseIP(name) != nil {
		return "", fmt.Errorf("expected a DNS name such as shop.example.com")
	}
	for _, label := range strings.Split(name, ".") {
		if !dnsLabel.MatchString(label) {
			return "", fmt.Errorf("invalid deployment domain %q", value)
		}
	}
	return name, nil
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
		"ingress": map[string]any{"aliases": []string{s.Name + "-web"}},
	}
	return nil
}

// proxyDocker sends every operation to the same daemon selected for the build.
func proxyDocker(ctx context.Context, dockerArgs []string, args ...string) (string, error) {
	cmd := compose.Docker(ctx, dockerArgs, args...)
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		out = exit.Stderr
	}
	if err != nil {
		return "", fmt.Errorf("proxy %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// hasLegacyProxy recognizes managed Caddy hosts that predate the ingress command.
func hasLegacyProxy(ctx context.Context, args []string) bool {
	owner, err := proxyDocker(ctx, args, "inspect", "-f", `{{index .Config.Labels "dev.goforj.proxy"}}`, legacyProxyContainer)
	return err == nil && owner == "v1"
}

// prepareProxy checks ownership before reusing host-wide resources.
func (s *deploymentStack) prepareProxy(ctx context.Context, dockerArgs []string, arch string) error {
	if s.Domain == "" {
		return nil
	}
	run := func(args ...string) (string, error) { return proxyDocker(ctx, dockerArgs, args...) }
	containers, err := run("ps", "-a", "--filter", "name=^/forj-(ingress|proxy)$", "--format", `{{if eq .State "running"}}running {{end}}{{.Names}} {{.Label "dev.goforj.proxy"}}`)
	if err != nil {
		return err
	}
	containers, running := strings.CutPrefix(containers, "running ")
	container, err := selectProxy(containers)
	if err != nil {
		return err
	}
	image := os.Getenv("FORJ_INGRESS_IMAGE")
	s.nativeProxy = containers == proxyContainer+" go-v1"
	if s.Ingress == "native" && container != "" && !s.nativeProxy {
		return fmt.Errorf("--ingress native cannot replace the existing managed proxy on this host. Use --ingress loopback to keep it")
	}
	if image != "" && container != "" && !s.nativeProxy {
		return fmt.Errorf("FORJ_INGRESS_IMAGE cannot replace an existing managed proxy")
	}
	if container == "" {
		if err := checkPortConflicts(ctx, dockerArgs, "", []string{"tcp:80", "tcp:443"}); err != nil {
			return err
		}
		container = proxyContainer
		owner := "nginx-v1"
		if s.Ingress == "native" && image == "" {
			image, err = buildNativeIngress(ctx, dockerArgs, arch)
			if err != nil {
				return err
			}
		}
		if image != "" {
			// Pin the inspected ID so a concurrent re-tag cannot replace the selected image.
			info, err := run("image", "inspect", "--format", `{{index .Config.Labels "dev.goforj.ingress"}} {{.Id}}`, "--", image)
			if err != nil {
				return fmt.Errorf("load the native ingress image on this Docker host first: %w", err)
			}
			kind, id, _ := strings.Cut(info, " ")
			digest, ok := strings.CutPrefix(id, "sha256:")
			if kind != "go-v1" || !ok || !validDockerID(digest) {
				return fmt.Errorf("FORJ_INGRESS_IMAGE requires a GoForj native ingress image")
			}
			owner, image = kind, id
			s.nativeProxy = true
		} else {
			image = proxyImage
			if err := installIngressImage(ctx, dockerArgs, arch); err != nil {
				return err
			}
		}
		args := []string{"run", "-d", "--pull=never", "--name", container, "--label", proxyOwner + "=" + owner,
			"--restart", "unless-stopped", "-p", "80:80", "-p", "443:443", "-v", "forj-ingress-data:/data"}
		if owner == "go-v1" {
			// Allow the native server's 30-second drain to finish before Docker kills it.
			args = append(args, "--stop-timeout", "35")
		}
		if _, err := run(append(args, image)...); err != nil {
			return err
		}
	} else if !running {
		if _, err := run("start", container); err != nil {
			return err
		}
	}
	s.legacyProxy = container == legacyProxyContainer
	existingNGINX := containers == proxyContainer+" nginx-v1"
	s.probeNGINX = existingNGINX && !running
	if !s.legacyProxy {
		deadline := time.Now().Add(10 * time.Second)
		for {
			if _, err := run("exec", container, "ingress", "health"); err == nil {
				break
			} else if ctx.Err() != nil || time.Now().After(deadline) {
				return fmt.Errorf("ingress did not start: %w", err)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	if err := s.proxyRoute(ctx, dockerArgs, "check"); err != nil {
		return err
	}
	network := s.Name + "-ingress"
	// Inspect this Project's endpoints instead of listing every network on the shared proxy.
	info, err := run("network", "inspect", "-f", `{{range .Containers}}{{.Name}} {{end}}|{{index .Labels "dev.goforj.proxy"}}`, network)
	if err != nil {
		if _, err := run("network", "create", "--label", proxyOwner+"="+s.Name, network); err != nil {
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
	_, err = run("network", "connect", network, container)
	return err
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
func selectProxy(containers string) (string, error) {
	switch strings.TrimSpace(containers) {
	case "":
		return "", nil
	case proxyContainer + " nginx-v1", proxyContainer + " go-v1":
		return proxyContainer, nil
	case legacyProxyContainer + " v1":
		return legacyProxyContainer, nil
	default:
		return "", fmt.Errorf("expected one GoForj-managed proxy, check docker ps -a for %s and %s", proxyContainer, legacyProxyContainer)
	}
}

// proxyRoute checks ownership again under the proxy lock when publishing a healthy service.
func (s deploymentStack) proxyRoute(ctx context.Context, dockerArgs []string, action string) error {
	if s.Domain == "" {
		return nil
	}
	port := s.Services[project.DefaultAppName]["environment"].(map[string]string)["API_HTTP_PORT"]
	if !s.legacyProxy {
		if action == "publish" {
			action = "register"
		}
		_, err := proxyDocker(ctx, dockerArgs, "exec", proxyContainer, "ingress", action, "--project", s.Name, "--domain", s.Domain, "--upstream", s.Name+"-web:"+port)
		return err
	}
	_, err := proxyDocker(ctx, dockerArgs, "exec", legacyProxyContainer, "sh", "-ec", proxyUpdate, "route", s.Name, s.Domain, port, action)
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
	reverse_proxy $1-web:$3 {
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
