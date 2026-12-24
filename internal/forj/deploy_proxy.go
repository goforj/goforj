package forj

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"goforj.dev/project"
)

const proxyContainer = "forj-proxy"
const proxyOwner = "dev.goforj.proxy"
const proxyImage = "caddy:2.11.9-alpine"

var dnsLabel = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

// deploymentDomain allows a single DNS name, since Caddy interprets paths and wildcards as routing rules.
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
	if !slices.Contains(s.HTTPApps, project.DefaultAppName) {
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
	cmd := exec.CommandContext(ctx, "docker", append(dockerArgs, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("proxy %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// prepareProxy checks ownership before reusing host-wide resources.
func (s deploymentStack) prepareProxy(ctx context.Context, dockerArgs []string) error {
	if s.Domain == "" {
		return nil
	}
	run := func(args ...string) (string, error) { return proxyDocker(ctx, dockerArgs, args...) }
	network := s.Name + "-ingress"
	owner, err := run("network", "inspect", "-f", `{{index .Labels "dev.goforj.proxy"}}`, network)
	if err != nil {
		if _, err := run("network", "create", "--label", proxyOwner+"="+s.Name, network); err != nil {
			return err
		}
	} else if owner != s.Name {
		return fmt.Errorf("network %s belongs to another deployment", network)
	}
	owner, err = run("container", "inspect", "-f", `{{index .Config.Labels "dev.goforj.proxy"}}`, proxyContainer)
	if err != nil {
		if _, err := run("run", "-d", "--name", proxyContainer, "--label", proxyOwner+"=v1",
			"--restart", "unless-stopped", "-p", "80:80", "-p", "443:443", "-v", "forj-proxy-data:/data",
			proxyImage, "sh", "-ec", proxyStart); err != nil {
			return err
		}
	} else if owner != "v1" {
		return fmt.Errorf("container %s is not a GoForj proxy", proxyContainer)
	} else if _, err := run("start", proxyContainer); err != nil {
		return err
	}
	attached, err := run("inspect", "-f", `{{range $key, $_ := .NetworkSettings.Networks}}{{println $key}}{{end}}`, proxyContainer)
	if err != nil {
		return err
	}
	if !slices.Contains(strings.Fields(attached), network) {
		if _, err := run("network", "connect", network, proxyContainer); err != nil {
			return err
		}
	}
	return s.proxyRoute(ctx, dockerArgs, "check")
}

// proxyRoute checks ownership again under the proxy lock when publishing a healthy service.
func (s deploymentStack) proxyRoute(ctx context.Context, dockerArgs []string, action string) error {
	if s.Domain == "" {
		return nil
	}
	port := s.Services[project.DefaultAppName]["environment"].(map[string]string)["API_HTTP_PORT"]
	_, err := proxyDocker(ctx, dockerArgs, "exec", proxyContainer, "sh", "-ec", proxyUpdate, "route", s.Name, s.Domain, port, action)
	return err
}

const proxyStart = `
mkdir -p /data/routes
printf 'import /data/routes/*.caddy\n' >/data/Caddyfile
exec caddy run --config /data/Caddyfile --adapter caddyfile
`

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
