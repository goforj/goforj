package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"goforj.dev/console"
	"goforj.dev/internal/clioutput"
	"goforj.dev/internal/compose"
)

var deploymentProgress = deploymentConsole()

// deploymentConsole reserves standard output for CI reports while retaining the CLI's progress labels.
func deploymentConsole() *console.Console {
	cfg := console.Config{Stdout: os.Stderr, Stderr: os.Stderr}
	marks := console.DefaultMarks()
	if !console.New(cfg).SupportsUnicode() {
		marks = console.ASCIIMarks()
	}
	labels := clioutput.Labels(marks)
	cfg.Marks = &labels
	return console.New(cfg)
}

// reportUpload identifies a slow transfer without disclosing local file paths
// or writing progress into the deployment's JSON output.
func (r *deploymentRelease) reportUpload(file, count int, sent, size int64) {
	const mib = 1 << 20
	deploymentProgress.Infof("Sending build %d of %d to %s · %.1f of %.1f MiB", file, count, r.Project, float64(sent)/mib, float64(size)/mib)
}

// deploymentReport describes the completed release and its reachable endpoints for automation.
type deploymentReport struct {
	RollbackReason string                         `json:"rollback_reason,omitempty"`
	RouteState     string                         `json:"route_state,omitempty"`
	Release        string                         `json:"release,omitempty"`
	Proxy          string                         `json:"proxy,omitempty"`
	Excluded       []string                       `json:"excluded,omitempty"`
	Listeners      deploymentListeners            `json:"listeners,omitempty"`
	Certificate    *deploymentCertificate         `json:"certificate,omitempty"`
	Tunnel         string                         `json:"tunnel,omitempty"`
	Revision       string                         `json:"revision,omitempty"`
	SchemaVersion  int                            `json:"schema_version"`
	Target         string                         `json:"target,omitempty"`
	Project        string                         `json:"project"`
	Environment    string                         `json:"environment"`
	Host           string                         `json:"host,omitempty"`
	Context        string                         `json:"context,omitempty"`
	Domain         string                         `json:"domain,omitempty"`
	Architecture   string                         `json:"architecture"`
	Apps           map[string]deploymentAppReport `json:"apps"`
}

// deploymentAppReport keeps service roles and public or private endpoints together.
type deploymentAppReport struct {
	webUI        bool
	Readiness    string   `json:"readiness,omitempty"`
	InternalPort string   `json:"internal_port,omitempty"`
	Roles        []string `json:"roles"`
	Address      string   `json:"address,omitempty"`
}

// privateURL gives API developers a working first request even when the App
// has no homepage. The JSON report keeps the host and port for automation.
func (a deploymentAppReport) privateURL() string {
	if a.webUI {
		return "http://" + a.Address
	}
	return "http://" + a.Address + "/-/ready"
}

// report uses the daemon's published ports so operators can reach the new release immediately.
func (c Cmd) report(ctx context.Context, plan *deploymentPlan, host *hostDeployment) error {
	engine := host.engine
	// Copied instructions must follow this release even after the operator switches targets.
	status, deploy := deploymentCommand(c.Target, "deploy:status"), deploymentCommand(c.Target, "deploy")
	stack := plan.deploymentStack
	for name, app := range stack.Roles {
		app.Readiness = "running"
		if !plan.override && slices.Contains(app.Roles, "http") {
			app.Readiness = "ready"
		}
		stack.Roles[name] = app
	}
	report := deploymentReport{Revision: c.Revision, SchemaVersion: 1, Target: c.Target, Project: stack.Name, Environment: "production", Host: c.Host, Domain: stack.Domain, Architecture: engine.arch, Apps: stack.Roles}
	if c.Host == "" {
		report.Context = compose.DockerContext(ctx)
	}
	report.Excluded = plan.excluded
	if len(stack.Migrations) > 0 {
		report.RollbackReason = migrationRollbackReason
	}
	report.Release = fmt.Sprintf("%.12s", stack.releaseID)
	if len(stack.HTTPApps) == len(stack.Apps) && !plan.override {
		deploymentProgress.Successf("Services ready · %s · release %s", stack.Name, report.Release)
	} else {
		deploymentProgress.Successf("Services started · %s · release %s", stack.Name, report.Release)
	}
	report.Proxy = stack.proxyEngine
	report.Listeners = stack.Listeners
	var checks sync.WaitGroup
	var endpoints ingressEndpoints
	if stack.Domain != "" && !stack.legacyProxy {
		checks.Go(func() { report.Certificate = stack.waitCertificate(ctx, engine.args) })
		checks.Go(func() { endpoints = inspectIngressEndpoints(ctx, engine.args, stack.Name) })
	}
	if stack.Domain != "" {
		deploymentProgress.Infof("HTTPS route configured · https://%s · %s", stack.Domain, stack.proxyEngine)
	}
	addresses, web, err := stack.addresses(ctx, engine.args)
	checks.Wait()
	if stack.Domain != "" {
		if !stack.legacyProxy {
			report.RouteState = endpoints.routeState(web)
			if err != nil {
				report.RouteState = "unverified"
			}
			switch report.RouteState {
			case "disconnected", "inactive":
				return fmt.Errorf("the HTTPS route for %s has no connected running App. Check %s and retry %s", stack.Domain, status, deploy)
			case "unverified":
				deploymentProgress.Infof("Could not verify the ingress network. Check %s.", status)
			}
		}
		if report.Certificate != nil {
			deploymentProgress.Infof("TLS verified at ingress · %s · expires %s", report.Certificate.Issuer, report.Certificate.Expires.UTC().Format(time.RFC3339))
			if stack.probeNGINX {
				if err := stack.checkReconnectedRoute(ctx, engine.args); err != nil {
					return fmt.Errorf("the release is running but ingress could not reach https://%s/-/ready. Check %s and retry %s: %w", stack.Domain, status, deploy, err)
				}
				deploymentProgress.Infof("Verified App readiness through the reconnected HTTPS route")
			}
		} else if !stack.legacyProxy {
			deploymentProgress.Infof("Certificate not verified yet. Run %s here or docker logs --tail 50 forj-ingress on the Docker host.", status)
		}
		deploymentProgress.Infof("Check public access with curl -fsS https://%s/-/ready", stack.Domain)
	}
	if err != nil {
		deploymentProgress.Infof("Services are running but %v. Check forj use %s ps", err, c.Target)
	}
	var forwards []string
	for _, name := range stack.HTTPApps {
		service := stack.Apps[name]["service"]
		if stack.Ingress == "external" {
			if !c.JSON {
				console.Infof("%s · internal HTTP port %s", name, report.Apps[name].InternalPort)
			}
			continue
		}
		if endpoint := addresses[service]; endpoint != "" {
			app := report.Apps[name]
			app.Address = endpoint
			report.Apps[name] = app
			if !c.JSON {
				console.Infof("%s · %s (Docker host)", name, app.privateURL())
			}
			forwards = append(forwards, endpoint)
		}
	}
	report.Tunnel = deploymentTunnel(ctx, c.Host, forwards)
	if c.JSON {
		return json.NewEncoder(os.Stdout).Encode(report)
	}
	stack.Listeners.print(os.Stdout)
	for _, name := range plan.apps {
		app := report.Apps[name]
		if app.Address == "" && app.InternalPort == "" {
			console.Infof("%s · %s · %s", name, strings.Join(app.Roles, ", "), app.Readiness)
		}
	}
	if report.Tunnel != "" {
		fmt.Printf("\nFor local access, keep this running in another terminal\n  %s\n", report.Tunnel)
	}
	if !host.configured {
		fmt.Printf("\nAdd targets.%s to deploy.yaml before using runtime commands from this checkout.\n", c.Target)
		return nil
	}
	fmt.Println()
	if host.selected.Name == "" {
		fmt.Println("Select   forj use " + c.Target)
	}
	fmt.Println("Status   " + status)
	return nil
}
