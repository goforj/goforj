package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rogpeppe/go-internal/lockedfile"
	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/internal/atomicfile"
	"goforj.dev/internal/build"
	"goforj.dev/internal/clioutput"
	"goforj.dev/internal/compose"
	"goforj.dev/internal/descriptor"
	"goforj.dev/internal/envcontract"
	"goforj.dev/internal/provision"
	"goforj.dev/project"
	"gopkg.in/yaml.v3"
)

// RenderCmd packages Linux binaries for a standalone Compose directory.
type RenderCmd struct {
	Arch    string
	Ingress string
	Publish []string
}

// Define exposes cross-compilation without needing a running Docker daemon.
func (c *RenderCmd) Define(cmd *command.Command) {
	cmd.Name("deploy:render").Summary("Build a portable production Compose directory")
	cmd.Description(`Build for the Linux host's architecture without contacting Docker.
  forj deploy:render --arch amd64

Copy the listed files from deploy/production privately, including .env.
In that directory on the host, run forj deploy. Direct Compose commands skip GoForj's volume checks.
To close previous TCP and UDP ports, run forj deploy --publish none in the new bundle without mappings.
To update a managed HTTPS deployment, run forj deploy from the Project root.`)
	cmd.Flag(&c.Ingress).Default("loopback").In("loopback", "external").Help("Use loopback ports or leave routing to an external proxy")
	cmd.Flag(&c.Arch).Default(runtime.GOARCH).In("amd64", "arm64").Help("Target Linux architecture")
	deploymentPublishFlag(cmd, &c.Publish)
}

// Run publishes the same artifacts used by deploy.
func (c *RenderCmd) Run(ctx context.Context) error {
	unlock, err := lockDeployment()
	if err != nil {
		return err
	}
	defer unlock()
	plan, err := planDeployment()
	if err != nil {
		return err
	}
	plan.configureIngress(c.Ingress)
	if err := plan.publishPorts(c.Publish); err != nil {
		return err
	}
	plan.reportChanges()
	if err := plan.build(ctx, c.Arch, ""); err != nil {
		return err
	}
	plan.offline = true
	// Include the App set so removing a worker also invalidates its old bundle's start command.
	if err := plan.labelBuilds("portable:" + strings.Join(plan.apps, ",")); err != nil {
		return err
	}
	if err := plan.render(); err != nil {
		return err
	}
	deploymentProgress.Infof("Copy these paths privately from %s to the target host", deploymentDir)
	files := plan.transferFiles()
	for _, path := range files {
		fmt.Fprintln(os.Stderr, "          "+path)
	}
	if plan.override {
		deploymentProgress.Infof("Also copy any files referenced by compose.override.yaml")
	} else if unused := unreferencedBuilds(files); len(unused) > 0 {
		deploymentProgress.Infof("Builds outside this bundle and both saved releases (kept locally)")
		for _, path := range unused {
			fmt.Fprintln(os.Stderr, "          "+path)
		}
	}
	deploymentProgress.Infof("In the copied directory, run forj deploy")
	return nil
}

// Cmd selects a Docker destination independently of the portable artifacts.
type Cmd struct {
	Publish           []string
	DryRun            bool
	NoInteraction     bool
	Host              string
	Revision          string
	Ingress           string
	Domain            string
	Verbose           bool
	JSON              bool
	Provision         bool
	GrantDockerAccess bool
}

// Define keeps deployment from source to one command.
func (c *Cmd) Define(cmd *command.Command) {
	cmd.Name("deploy").Summary("Deploy this Project with Docker Compose")
	cmd.Description(`Usage
  forj deploy                   Choose a host once, then ship changes
  forj deploy --dry-run         Preview Apps, routing and migrations
  forj use --help               Learn how to select a target

After deployment
  forj deploy:status            Check health, URLs and rollback
  forj use production           Open a console for the deployed Project
  forj use production --help    List Apps and service controls
  forj deploy:unroute           Remove managed HTTPS and keep the App running

Examples
  forj deploy --host deploy@server.example.com --domain shop.example.com
  forj deploy --publish 9000:7000/tcp --publish 9000:7000/udp
  forj use production about
  forj use production logs -f

New HTTPS hosts use native GoForj Ingress. With --domain, use --ingress native
or --ingress pooled to require a specific engine. Use forj deploy:unroute
to withdraw HTTPS. Switching to --ingress loopback keeps a saved domain public.`)
	cmd.Flag(&c.DryRun).Help("Preview without builds, file changes or host access")
	cmd.Flag(&c.NoInteraction).Help("Use the saved target or Docker context without prompts")
	cmd.Flag(&c.Host).Help("SSH destination [user@]host[:port]. Skips setup prompts")
	cmd.Flag(&c.Revision).Help("Require a clean checkout at this full Git commit ID")
	cmd.Flag(&c.Domain).Help("Serve the default App over HTTPS on ports 80 and 443")
	cmd.Flag(&c.Ingress).In("loopback", "external", "native", "pooled").Help("Set HTTP routing or require a specific HTTPS engine")
	deploymentPublishFlag(cmd, &c.Publish)
	cmd.Flag(&c.Provision).Help("With --host, install Docker or a missing Compose plugin")
	cmd.Flag(&c.GrantDockerAccess).Help("With --provision, grant root-equivalent Docker access")
	cmd.Flag(&c.JSON).Help("Write JSON to stdout and progress to stderr")
	cmd.Flag(&c.Verbose).Help("Show Docker output and logs when readiness fails")
}

// Run targets the daemon's architecture even when the developer builds on another machine.
func (c *Cmd) Run(ctx context.Context) error {
	if c.DryRun {
		if err := requireDeploymentProject(); err != nil {
			return err
		}
	} else {
		unlock, err := lockDeployment()
		if err != nil {
			return err
		}
		defer unlock()
	}
	if err := verifyDeploymentRevision(ctx, c.Revision); err != nil {
		return err
	}
	target, err := deploymentDestination()
	if errors.Is(err, errCustomDeployment) {
		return fmt.Errorf("%w. Run forj use production deploy to apply your Compose files", err)
	}
	if err != nil {
		return err
	}
	guided := c.firstRun(target) && deploymentTerminal()
	savedHost := c.Host == "" && target.Project != ""
	requested := *c
	if err := c.resolveTarget(target); err != nil {
		return err
	}
	history, err := readDeploymentHistory()
	if err != nil {
		return err
	}
	plan, err := planDeployment()
	if err != nil {
		return err
	}
	stack := plan.deploymentStack
	plan.savedHost = savedHost
	plan.keepHTTPS = requested.Ingress == "loopback" && requested.Domain == "" && c.Domain != ""
	stack.configureIngress(c.Ingress)
	if !guided {
		if err := stack.route(c.Domain); err != nil {
			return err
		}
	}
	if err := stack.publishPorts(c.Publish); err != nil {
		return err
	}
	if c.DryRun {
		requested.DryRun = false
		return plan.preview(os.Stdout, *c, requested.deployCommand(), requested.firstRun(target))
	}
	plan.reportChanges()
	if err := checkDeploymentCompose(ctx); err != nil {
		return err
	}
	ctx, err = pinDockerContext(ctx, c.Host)
	if err != nil {
		return err
	}
	if guided {
		if err := c.askDestination(ctx, plan.projectName, plan.defaultHTTP(), os.Stdin, os.Stderr); err != nil {
			return err
		}
		if err := stack.route(c.Domain); err != nil {
			return err
		}
	}
	if c.Provision {
		if err := provision.Deploy(ctx, c.Host, provision.Options{Grant: c.GrantDockerAccess, Verbose: c.Verbose}, os.Stderr); err != nil {
			return err
		}
	}
	c.reportDestination(ctx, savedHost, guided)
	engine, err := c.inspectDocker(ctx)
	if err != nil {
		return err
	}
	if target.Project == stack.Name && target.Host == c.Host && history.Active.Project == stack.Name {
		if err := target.checkDaemon(engine.id, history.Active.Daemon); err != nil {
			return err
		}
	}
	// A Compose override can change or remove the generated host bindings.
	if !plan.override {
		if err := checkPortConflicts(ctx, engine.args, stack.Name, slices.Sorted(maps.Keys(stack.Listeners))); err != nil {
			return err
		}
	}
	if err := plan.build(ctx, engine.arch, c.Revision); err != nil {
		return err
	}
	if err := c.apply(ctx, plan, engine, history); err != nil {
		return err
	}
	return c.report(ctx, plan, engine)
}

// apply releases the host lock before optional port and certificate checks.
func (c Cmd) apply(ctx context.Context, plan *deploymentPlan, engine deploymentEngine, history deploymentHistory) (runErr error) {
	stack := plan.deploymentStack
	releaseLock, err := lockDeploymentHost(ctx, engine.args, stack.Name)
	if err != nil {
		return err
	}
	defer func() { runErr = errors.Join(runErr, releaseLock()) }()
	if err := verifyDeploymentRevision(ctx, c.Revision); err != nil {
		return err
	}
	if err := plan.checkExistingVolumes(ctx, engine.args); err != nil {
		return err
	}
	if len(c.Publish) == 0 {
		if err := checkSavedPorts(ctx, engine.args, stack.Name); err != nil {
			return err
		}
	}
	history, err = history.forUpdate(ctx, engine, stack.Name, plan.apps)
	if err != nil {
		return err
	}
	if c.Domain != "" {
		deploymentProgress.Actionf("Preparing shared HTTPS for %s on ports 80 and 443", c.Domain)
	}
	if err := stack.prepareProxy(ctx, engine.args, engine.arch); err != nil {
		return err
	}
	if pending, err := history.Active.pendingWithdrawal(ctx, engine.args, stack.Domain); err != nil {
		return err
	} else if pending {
		return fmt.Errorf("the proxy is still connected after withdrawing HTTPS for %s. Retry forj deploy:unroute before replacing the App", history.Active.Domain)
	}
	if err := stack.stampBuilds(history.Active); err != nil {
		return err
	}
	if err := plan.render(); err != nil {
		return err
	}
	release, err := stack.release(engine.id)
	if err != nil {
		return err
	}
	if len(stack.Migrations) > 0 {
		deploymentProgress.Infof("Migrations run before App replacement. Keep schema changes compatible with the running release. Automatic rollback is disabled.")
	}
	deploymentProgress.Actionf("Starting %s", stack.Name)
	if err := history.deploy(ctx, engine.args, stack, release, c.Verbose, runOnHost(c.Host, c.Verbose)); err != nil {
		return err
	}
	if slices.Equal(c.Publish, []string{"none"}) {
		if err := removePortProxy(ctx, engine.args, stack.Name); err != nil {
			return fmt.Errorf("check the published ports with forj deploy:status and retry forj deploy --publish none: %w", err)
		}
	}
	if err := stack.bindSource(c.Host); err != nil {
		return err
	}
	release.Revision = c.Revision
	if err := history.record(release); err != nil {
		return fmt.Errorf("deployment running but release history could not be saved: %w", err)
	}
	return nil
}

// report uses the daemon's published ports so operators can reach the new release immediately.
func (c Cmd) report(ctx context.Context, plan *deploymentPlan, engine deploymentEngine) error {
	stack := plan.deploymentStack
	for name, app := range stack.Roles {
		app.Readiness = "running"
		if !plan.override && slices.Contains(app.Roles, "http") {
			app.Readiness = "ready"
		}
		stack.Roles[name] = app
	}
	report := deploymentReport{Revision: c.Revision, SchemaVersion: 1, Project: stack.Name, Environment: "production", Host: c.Host, Domain: stack.Domain, Architecture: engine.arch, Apps: stack.Roles}
	report.Excluded = plan.excluded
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
				return fmt.Errorf("the HTTPS route for %s has no connected running App. Check forj deploy:status and retry forj deploy", stack.Domain)
			case "unverified":
				deploymentProgress.Infof("Could not verify the ingress network. Check forj deploy:status.")
			}
		}
		if report.Certificate != nil {
			deploymentProgress.Infof("TLS verified at ingress · %s · expires %s", report.Certificate.Issuer, report.Certificate.Expires.UTC().Format(time.RFC3339))
			if stack.probeNGINX {
				if err := stack.checkReconnectedRoute(ctx, engine.args); err != nil {
					return fmt.Errorf("the release is running but ingress could not reach https://%s/-/ready. Check forj deploy:status and retry forj deploy: %w", stack.Domain, err)
				}
				deploymentProgress.Infof("Verified App readiness through the reconnected HTTPS route")
			}
		} else if !stack.legacyProxy {
			deploymentProgress.Infof("Certificate not verified yet. Run forj deploy:status here or docker logs --tail 50 forj-ingress on the Docker host.")
		}
		deploymentProgress.Infof("Check public access with curl -fsS https://%s/-/ready", stack.Domain)
	}
	if err != nil {
		deploymentProgress.Infof("Services are running but %v. Check forj use production ps", err)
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
	report.Tunnel = deploymentTunnel(c.Host, forwards)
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
	fmt.Println("\nStatus   forj deploy:status")
	fmt.Println("Console  forj use production")
	return nil
}

// deploymentLoopback limits suggested forwarding commands to published host-local TCP ports.
func deploymentLoopback(endpoint string) bool {
	addr, port, err := net.SplitHostPort(endpoint)
	n, parseErr := strconv.ParseUint(port, 10, 16)
	return err == nil && addr == "127.0.0.1" && parseErr == nil && n > 0
}

// deploymentTunnel forwards private HTTP ports on a validated SSH target without exposing public listeners.
func deploymentTunnel(host string, endpoints []string) string {
	if host == "" {
		return ""
	}
	args := []string{"ssh", "-N"}
	for _, endpoint := range endpoints {
		if !deploymentLoopback(endpoint) {
			continue
		}
		args = append(args, "-L", endpoint+":"+endpoint)
	}
	if len(args) == 2 {
		return ""
	}
	// Without this option ssh can stay connected after a local port conflict.
	args = append(args, "-o", "ExitOnForwardFailure=yes")
	name, port, custom := strings.Cut(host, ":")
	if custom {
		args = append(args, "-p", port)
	}
	return strings.Join(append(args, name), " ")
}

// activateDeployment keeps the default output short while retaining Docker diagnostics on failure.
func activateDeployment(cmd *exec.Cmd, verbose bool) error {
	if verbose {
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		return cmd.Run()
	}
	_, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return fmt.Errorf("Docker Compose failed: %w\n%s", err, strings.TrimSpace(string(exit.Stderr)))
	}
	return err
}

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

type deploymentReport struct {
	RouteState    string                         `json:"route_state,omitempty"`
	Release       string                         `json:"release,omitempty"`
	Proxy         string                         `json:"proxy,omitempty"`
	Excluded      []string                       `json:"excluded,omitempty"`
	Listeners     deploymentListeners            `json:"listeners,omitempty"`
	Certificate   *deploymentCertificate         `json:"certificate,omitempty"`
	Tunnel        string                         `json:"tunnel,omitempty"`
	Revision      string                         `json:"revision,omitempty"`
	SchemaVersion int                            `json:"schema_version"`
	Project       string                         `json:"project"`
	Environment   string                         `json:"environment"`
	Host          string                         `json:"host,omitempty"`
	Domain        string                         `json:"domain,omitempty"`
	Architecture  string                         `json:"architecture"`
	Apps          map[string]deploymentAppReport `json:"apps"`
}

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

const deploymentDir = "deploy/production"
const deploymentHeader = compose.GeneratedHeader

var deploymentSeparators = regexp.MustCompile("[^a-z0-9]+")

// requireDeploymentProject keeps source commands out of unrelated directories.
func requireDeploymentProject() error {
	if _, err := os.Stat(".goforj.yml"); err != nil {
		if os.IsNotExist(err) {
			return errors.New("run this command from the GoForj Project root containing .goforj.yml")
		}
		return err
	}
	return nil
}

// lockDeployment serializes build and activation for callers sharing this checkout.
func lockDeployment() (func(), error) {
	if err := requireDeploymentProject(); err != nil {
		return nil, err
	}
	dir := filepath.Join("_data", "forj")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return lockedfile.MutexAt(filepath.Join(dir, "production.lock")).Lock()
}

type deploymentTarget struct {
	Publish string
	Ingress string
	Project string
	Host    string
	Domain  string
}

var errCustomDeployment = errors.New("deploy/production.yml is user-owned. Inspect services with forj use production ps")

// deploymentDestination preserves a previous SSH selection and protects hand-written bindings.
func deploymentDestination() (deploymentTarget, error) {
	data, err := os.ReadFile(deploymentDir + ".yml")
	if os.IsNotExist(err) {
		return deploymentTarget{}, nil
	}
	if err != nil {
		return deploymentTarget{}, err
	}
	if !strings.HasPrefix(string(data), deploymentHeader) {
		return deploymentTarget{}, errCustomDeployment
	}
	binding, err := compose.ParseBinding(data)
	if err != nil {
		return deploymentTarget{}, fmt.Errorf("%s.yml: %w", deploymentDir, err)
	}
	return deploymentTarget{Ingress: binding.Ingress, Domain: binding.Domain, Project: binding.Project, Host: binding.Host, Publish: binding.Publish}, nil
}

// prepareDeploymentDir excludes staged images before a revision-pinned deploy rechecks the checkout.
func prepareDeploymentDir(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	ignorePath := filepath.Join(dir, ".gitignore")
	if _, err := os.Lstat(ignorePath); !os.IsNotExist(err) {
		return err
	}
	return atomicfile.Write(ignorePath, []byte("image-*/\n.build-*/\n.env\n"), 0644)
}

// build stages immutable image contexts without replacing a previous release's Compose files.
func (p deploymentPlan) build(ctx context.Context, arch, revision string) (runErr error) {
	dir := filepath.FromSlash(deploymentDir)
	if err := prepareDeploymentDir(dir); err != nil {
		return err
	}
	source, cleanup, err := deploymentBuildSource(ctx, revision)
	if err != nil {
		return err
	}
	defer func() { runErr = errors.Join(runErr, cleanup()) }()
	if source != "" {
		// The revision worktree is disposable. Initialize it once so child builds
		// don't announce temporary keys as a change to the developer's checkout.
		if _, err := envcontract.Initialize(source); err != nil {
			return fmt.Errorf("prepare the temporary build environment for revision %s: %w", revision, err)
		}
	}
	buildPath, removeTool, err := deploymentBuildPath(ctx)
	if err != nil {
		return err
	}
	defer removeTool()
	deploymentProgress.Actionf("Packaging %s for linux/%s", p.Name, arch)
	for _, name := range p.apps {
		image, err := packageDeploymentApp(ctx, dir, name, arch, source, buildPath)
		if err != nil {
			return err
		}
		p.setImage(name, image, arch)
	}
	if len(p.Listeners) != 0 {
		deploymentProgress.Actionf("Building GoForj Ingress for linux/%s", arch)
		image, err := packagePortProxy(ctx, dir, arch)
		if err != nil {
			return err
		}
		p.setImage(portProxyService, image, arch)
	}
	return nil
}

// render publishes the portable bundle after destination and route checks have succeeded.
func (p deploymentPlan) render() error {
	create, err := needsDeploymentEnvironment()
	if err != nil {
		return err
	}
	var missing map[string]string
	if !create {
		missing, err = p.missingDatabasePasswords(deploymentDir)
		if err != nil {
			return err
		}
	}
	if create != p.createEnv || !maps.Equal(missing, p.newPasswordKeys) {
		return fmt.Errorf("%s/.env changed during the build. Check the file and retry", deploymentDir)
	}
	dir := filepath.FromSlash(deploymentDir)
	if !create {
		ids, err := readVolumeIDs(dir)
		if err != nil {
			return err
		}
		if !maps.Equal(ids, p.volumeIDs) {
			return fmt.Errorf("%s/.env changed during the build. Check the file and retry", deploymentDir)
		}
	}
	if p.offline && (create || len(missing) != 0) {
		if err := p.prepareOfflineCredentials(dir); err != nil {
			return err
		}
	}
	p.labelVolumes()
	if err := p.publish(dir); err != nil {
		return err
	}
	if p.offline {
		deploymentProgress.Successf("Rendered %s", dir)
	}
	if p.createEnv || len(p.newPasswordKeys) > 0 {
		deploymentProgress.Infof("Back up %s/.env privately. You need it to deploy from another checkout.", deploymentDir)
	}
	return nil
}

// setImage keeps migrations and the long-running service on the same binary and platform.
func (s *deploymentStack) setImage(name, image, arch string) {
	for _, service := range []string{name, "migrate_" + name} {
		if spec, ok := s.Services[service]; ok {
			spec["build"] = image
			spec["platform"] = "linux/" + arch
		}
	}
}

// deploymentStack keeps GoForj command routing and Compose services in sync.
type deploymentStack struct {
	generation    string
	releaseID     string
	proxyEngine   string
	Listeners     deploymentListeners `yaml:"-"`
	passwordKeys  map[string]string   // Compose volume to its password variable in the production .env.
	rollbackState *rollbackSwitch
	handoffInputs compose.Inputs
	legacyProxy   bool
	nativeProxy   bool
	probeNGINX    bool
	Migrations    []string                       `yaml:"-"`
	Ingress       string                         `yaml:"-"`
	Roles         map[string]deploymentAppReport `yaml:"-"`
	Domain        string                         `yaml:"-"`
	Networks      map[string]any                 `yaml:"networks,omitempty"`
	Name          string
	Services      map[string]map[string]any
	Volumes       map[string]deploymentVolume
	HTTPApps      []string                     `yaml:"-"`
	Apps          map[string]map[string]string `yaml:"-"`
}

// newDeploymentStack isolates project resources using Compose's project name.
func newDeploymentStack(name string) deploymentStack {
	return deploymentStack{
		Roles:        make(map[string]deploymentAppReport),
		Name:         name,
		Services:     make(map[string]map[string]any),
		Volumes:      make(map[string]deploymentVolume),
		passwordKeys: make(map[string]string),
		Apps:         make(map[string]map[string]string),
	}
}

// addApp keeps enabled roles together so process-local queues continue to work.
func (s *deploymentStack) addApp(app descriptor.App, c project.Components) {
	service := app.Name
	var roles []string
	if len(app.Runtimes) > 0 {
		roles = append(roles, "http")
	}
	if c.Jobs {
		roles = append(roles, "worker")
	}
	if c.Scheduler {
		roles = append(roles, "scheduler")
	}
	s.Roles[service] = deploymentAppReport{Roles: roles, webUI: c.WebUI}
	volume := service + "-data"
	s.Volumes[volume] = deploymentVolume{}
	env := map[string]string{"FORJ_APP": app.Name, "APP_NAME": app.Name, "APP_ENV": "production", "APP_DEBUG": "0", "LIGHTHOUSE_ENABLED": "false"}
	spec := map[string]any{
		"restart": "unless-stopped",
		// Rendering replaces this ownership marker with the service's build ID.
		"labels": map[string]string{deploymentBuildLabel: "portable"},
		// Allow the default 30-second App shutdown budget plus process exit time.
		"stop_grace_period": "35s",
		"environment":       env,
		"env_file":          []string{".env"},
		"volumes":           []string{volume + ":/data"},
	}
	if len(app.Runtimes) > 0 {
		s.HTTPApps = append(s.HTTPApps, app.Name)
		port := fmt.Sprint(app.Runtimes[0].DefaultPort)
		env["API_HTTP_HOST"] = "0.0.0.0"
		env["API_HTTP_PORT"] = port
		// Clear the higher-priority dotenv alias so Compose can still override API_HTTP_PORT.
		env["PORT"] = ""
		spec["ports"] = []string{"127.0.0.1::" + port}
		spec["healthcheck"] = map[string]any{"test": []string{"CMD", "/app", "health", "--url", "http://127.0.0.1:" + port, "--fail"}, "interval": "5s", "timeout": "4s", "retries": 6}
	}
	if c.HasDatabase() {
		migration := "migrate_" + service
		s.Migrations = append(s.Migrations, migration)
		s.Services[migration] = map[string]any{
			"command":     []string{"migrate"},
			"environment": env,
			"env_file":    spec["env_file"],
			"volumes":     spec["volumes"],
		}
		spec["depends_on"] = map[string]any{migration: map[string]string{"condition": "service_completed_successfully"}}
		if c.DatabaseSQLite {
			env["DB_DRIVER"] = "sqlite"
			env["DB_DATABASE"] = "/data/_data/sqlite/app.db"
		}
	}
	pinAppEnvironment(app.Name, env)
	s.Services[service] = spec
	s.Apps[app.Name] = map[string]string{"service": service, "binary": "/app"}
}

// pinAppEnvironment keeps App overlays aligned with the generated listener, runtime policy and data paths.
// App identity is pinned directly because the runtime excludes it from App overlays.
func pinAppEnvironment(name string, env map[string]string) {
	prefix := project.AppEnvironmentPrefix(name)
	if prefix == "" {
		return
	}
	for key, value := range maps.Clone(env) {
		if key == "FORJ_APP" {
			continue
		}
		env[prefix+"_"+key] = value
	}
}

// configureIngress preserves the same services, volumes and environment for any external proxy.
func (s *deploymentStack) configureIngress(ingress string) {
	s.Ingress = ingress
	if ingress != "external" {
		return
	}
	for _, name := range s.HTTPApps {
		service := s.Services[name]
		delete(service, "ports")
		app := s.Roles[name]
		app.InternalPort = service["environment"].(map[string]string)["API_HTTP_PORT"]
		s.Roles[name] = app
		service["expose"] = []string{app.InternalPort}
	}
}

// publish creates private keys once and leaves operator-owned overrides intact.
func (s deploymentStack) publish(dir string) error {
	files := []string{"compose.yaml"}
	if _, err := os.Stat(filepath.Join(dir, "compose.override.yaml")); err == nil {
		files = append(files, "compose.override.yaml")
	} else if !os.IsNotExist(err) {
		return err
	}
	binding := map[string]any{"project": s.Name, "files": files, "apps": s.Apps, "migrations": s.Migrations, "env_file": ".env"}
	if err := atomicfile.Write(filepath.Join(dir, ".env.example"), s.environmentExample(), 0644); err != nil {
		return err
	}
	if _, err := envcontract.Initialize(dir); err != nil {
		return err
	}
	if err := s.ensureCredentials(dir); err != nil {
		return err
	}
	for _, doc := range []struct {
		name string
		body any
	}{{"forj.deploy.yml", binding}, {"compose.yaml", s}} {
		data, err := yaml.Marshal(doc.body)
		if err != nil {
			return err
		}
		if err := atomicfile.Write(filepath.Join(dir, doc.name), append([]byte(deploymentHeader), data...), 0644); err != nil {
			return err
		}
	}
	return nil
}

// bindSource records only the controller-side destination, keeping the portable bundle host-independent.
func (s deploymentStack) bindSource(host string) error {
	files := []string{deploymentDir + "/compose.yaml"}
	if _, err := os.Stat(deploymentDir + "/compose.override.yaml"); err == nil {
		files = append(files, deploymentDir+"/compose.override.yaml")
	}
	binding := map[string]any{"project": s.Name, "files": files, "host": host, "domain": s.Domain, "ingress": s.Ingress, "apps": s.Apps, "migrations": s.Migrations, "env_file": deploymentDir + "/.env"}
	if len(s.Listeners) > 0 {
		binding["publish"] = s.Listeners.spec()
	}
	data, err := yaml.Marshal(binding)
	if err != nil {
		return err
	}
	return atomicfile.Write(deploymentDir+".yml", append([]byte(deploymentHeader), data...), 0644)
}

// deploymentBuildPath supplies Wire to child builds without changing the runner's Go installation.
func deploymentBuildPath(ctx context.Context) (string, func(), error) {
	path := os.Getenv("PATH")
	if _, err := exec.LookPath("wire"); err == nil {
		return path, func() {}, nil
	}
	dir, err := os.MkdirTemp("", "forj-deploy-wire-")
	if err != nil {
		return "", nil, err
	}
	remove := func() { os.RemoveAll(dir) }
	deploymentProgress.Actionf("Preparing Wire for this build")
	if _, err := build.InstallWire(ctx, dir); err != nil {
		remove()
		return "", nil, err
	}
	return dir + string(os.PathListSeparator) + path, remove, nil
}
