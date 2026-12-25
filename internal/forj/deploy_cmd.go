package forj

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/rogpeppe/go-internal/lockedfile"
	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/internal/clioutput"
	"goforj.dev/internal/envcontract"
	"goforj.dev/internal/projectlayout"
	"goforj.dev/internal/provision"
	"goforj.dev/project"
	"gopkg.in/yaml.v3"
)

// DeployRenderCmd packages Linux binaries for a standalone Compose directory.
type DeployRenderCmd struct {
	Arch    string
	Ingress string
}

// Define exposes cross-compilation without needing a running Docker daemon.
func (c *DeployRenderCmd) Define(cmd *command.Command) {
	cmd.Name("deploy:render").Summary("Build a portable production Compose directory")
	cmd.Flag(&c.Ingress).Default("loopback").In("loopback", "external").Help("Use loopback ports or leave routing to an external proxy")
	cmd.Flag(&c.Arch).Default(runtime.GOARCH).In("amd64", "arm64").Help("Target Linux architecture")
}

// Run publishes the same artifacts used by deploy.
func (c *DeployRenderCmd) Run(ctx context.Context) error {
	unlock, err := lockDeployment()
	if err != nil {
		return err
	}
	defer unlock()
	_, err = renderDeployment(ctx, c.Arch, "", c.Ingress, "")
	return err
}

// DeployCmd selects a Docker destination independently of the portable artifacts.
type DeployCmd struct {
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
func (c *DeployCmd) Define(cmd *command.Command) {
	cmd.Name("deploy").Summary("Deploy with Compose. Run without flags for guided first deployment.")
	cmd.Flag(&c.NoInteraction).Help("Use the saved destination or active Docker context without prompts")
	cmd.Flag(&c.Host).Help("SSH destination [user@]host[:port] (defaults to saved host or active Docker context)")
	cmd.Flag(&c.Revision).Help("Require a clean checkout at this full Git commit ID")
	cmd.Flag(&c.Ingress).In("loopback", "external").Help("Use loopback ports or leave routing to an external proxy")
	cmd.Flag(&c.Domain).Help("Serve the default HTTP App through shared HTTPS on ports 80 and 443")
	cmd.Flag(&c.Provision).Help("Install Docker if needed on an explicitly selected SSH host")
	cmd.Flag(&c.GrantDockerAccess).Help("With --provision, grant the SSH login root-equivalent Docker group access")
	cmd.Flag(&c.JSON).Help("Write a deployment report to stdout and progress to stderr")
	cmd.Flag(&c.Verbose).Help("Stream Docker build and startup details")
}

// Run targets the daemon's architecture even when the developer builds on another machine.
func (c *DeployCmd) Run(ctx context.Context) (runErr error) {
	unlock, err := lockDeployment()
	if err != nil {
		return err
	}
	defer unlock()
	if err := verifyDeploymentRevision(ctx, c.Revision); err != nil {
		return err
	}
	target, err := deploymentDestination()
	if err != nil {
		return err
	}
	if c.firstRun(target) && deploymentTerminal() {
		cfg, err := project.LoadProjectConfig()
		if err != nil {
			return err
		}
		components := projectDescribeAppComponents(cfg, project.DefaultAppName)
		if err := c.askDestination(ctx, cfg.ProjectName, components.WebAPI || components.WebUI, os.Stdin, os.Stderr); err != nil {
			return err
		}
	}
	if c.Ingress == "" {
		c.Ingress = target.Ingress
	}
	if c.Domain == "" {
		c.Domain = target.Domain
	}
	if c.Ingress == "external" && c.Domain != "" {
		return errors.New("--ingress external cannot be combined with a managed domain")
	}
	c.Domain, err = deploymentDomain(c.Domain)
	if err != nil {
		return err
	}
	if c.GrantDockerAccess && !c.Provision {
		return errors.New("--grant-docker-access requires --provision")
	}
	if c.Provision {
		if c.Host == "" {
			return errors.New("specify --host USER@HOST explicitly when using --provision")
		}
		if err := provision.Deploy(ctx, c.Host, provision.Options{Grant: c.GrantDockerAccess, Verbose: c.Verbose}, os.Stderr); err != nil {
			return err
		}
	}
	if c.Host == "" {
		c.Host = target.Host
	}
	destination := "active Docker context"
	var dockerArgs []string
	if c.Host != "" {
		if _, err := provision.SSHArgs(c.Host); err != nil {
			return err
		}
		destination = c.Host
		dockerArgs = []string{"--host", "ssh://" + c.Host}
	}
	deploymentProgress.Actionf("Checking Docker on %s", destination)
	info := exec.CommandContext(ctx, "docker", append(dockerArgs, "info", "--format", "{{.Architecture}} {{.ID}}")...)
	info.Stderr = os.Stderr
	if info.Err != nil {
		return fmt.Errorf("install the Docker CLI with Compose on this machine to deploy: %w", info.Err)
	}
	raw, err := info.Output()
	if err != nil {
		if c.Host == "" {
			return fmt.Errorf("cannot reach Docker in the active context, check docker info: %w", err)
		}
		return fmt.Errorf("cannot reach Docker on %s, inspect the host with forj host:provision %s --dry-run: %w", c.Host, c.Host, err)
	}
	fields := strings.Fields(string(raw))
	if len(fields) != 2 {
		return errors.New("Docker did not report architecture and daemon ID")
	}
	history, err := readDeploymentHistory()
	if err != nil {
		return err
	}
	var arch string
	switch fields[0] {
	case "x86_64", "amd64":
		arch = "amd64"
	case "aarch64", "arm64":
		arch = "arm64"
	default:
		return fmt.Errorf("unsupported Docker architecture %q", strings.TrimSpace(string(raw)))
	}
	stack, err := renderDeployment(ctx, arch, c.Domain, c.Ingress, c.Revision)
	if err != nil {
		return err
	}
	releaseLock, err := lockDeploymentHost(ctx, dockerArgs, stack.Name)
	if err != nil {
		return err
	}
	defer func() { runErr = errors.Join(runErr, releaseLock()) }()
	if err := verifyDeploymentRevision(ctx, c.Revision); err != nil {
		return err
	}
	if c.Domain != "" {
		deploymentProgress.Actionf("Preparing shared HTTPS for %s on ports 80 and 443", c.Domain)
	}
	if err := stack.prepareProxy(ctx, dockerArgs, arch); err != nil {
		return err
	}
	release, err := stack.release(fields[1])
	if err != nil {
		return err
	}
	if len(stack.Migrations) > 0 {
		deploymentProgress.Infof("Migrations run before App replacement. Keep schema changes compatible with the running release. Automatic rollback is disabled.")
	}
	deploymentProgress.Actionf("Starting %s and waiting for readiness", stack.Name)
	if err := stack.activateRouted(ctx, dockerArgs, history.Active, release, func(action string) error {
		return history.activate(ctx, c.Host, action, release, c.Verbose)
	}); err != nil {
		return err
	}
	if err := stack.bindSource(c.Host); err != nil {
		return err
	}
	release.Revision = c.Revision
	if err := history.record(release); err != nil {
		return fmt.Errorf("deployment running but release history could not be saved: %w", err)
	}
	deploymentProgress.Successf("Services ready · %s", stack.Name)
	report := deploymentReport{Revision: c.Revision, SchemaVersion: 1, Project: stack.Name, Environment: "production", Host: c.Host, Domain: stack.Domain, Architecture: arch, Apps: stack.Roles}
	if stack.Domain != "" {
		deploymentProgress.Infof("HTTPS route configured · https://%s", stack.Domain)
		deploymentProgress.Infof("Certificate issuance can take time. Verify HTTPS with curl -fsS https://%s/-/ready", stack.Domain)
	}
	addresses, err := stack.addresses(ctx, dockerArgs)
	if err != nil {
		deploymentProgress.Infof("Services are running but %v. Check forj --env production ps", err)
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
				console.Infof("%s · http://%s (Docker host)", name, endpoint)
			}
			forwards = append(forwards, endpoint)
		}
	}
	if c.JSON {
		return json.NewEncoder(os.Stdout).Encode(report)
	}
	for _, name := range release.Apps {
		app := report.Apps[name]
		if app.Address == "" && app.InternalPort == "" {
			console.Infof("%s · %s", name, strings.Join(app.Roles, ", "))
		}
	}
	if tunnel := deploymentTunnel(c.Host, forwards); tunnel != "" {
		console.Infof("Open locally with %s", tunnel)
	}
	console.Infof("Inspect with forj deploy:status")
	console.Infof("Check the running App with forj --env production about")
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
		return fmt.Errorf("Compose startup failed: %w\n%s", err, strings.TrimSpace(string(exit.Stderr)))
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
	InternalPort string   `json:"internal_port,omitempty"`
	Roles        []string `json:"roles"`
	Address      string   `json:"address,omitempty"`
}

const deploymentDir = "deploy/production"
const deploymentHeader = "# Generated by forj deploy:render. Put customizations in compose.override.yaml.\n"

var deploymentSeparators = regexp.MustCompile("[^a-z0-9]+")

// lockDeployment serializes build and activation for callers sharing this checkout.
func lockDeployment() (func(), error) {
	if _, err := os.Stat(".goforj.yml"); err != nil {
		return nil, err
	}
	dir := filepath.Join("_data", "forj")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return lockedfile.MutexAt(filepath.Join(dir, "production.lock")).Lock()
}

type deploymentTarget struct {
	Ingress string
	Project string
	Host    string
	Domain  string
}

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
		return deploymentTarget{}, errors.New("deploy/production.yml is user-owned, run forj --env production deploy to use it")
	}
	var binding deploymentTarget
	if err := yaml.Unmarshal(data, &binding); err != nil {
		return deploymentTarget{}, err
	}
	return binding, nil
}

// renderDeployment keeps development credentials outside all image build contexts.
func renderDeployment(ctx context.Context, arch, domain, ingress, revision string) (result *deploymentStack, runErr error) {
	cfg, err := project.LoadProjectConfig()
	if err != nil {
		return nil, err
	}
	layout, err := projectlayout.Discover(".")
	if err != nil {
		return nil, err
	}
	apps := projectDescribeApps(cfg, layout.RuntimeApps(cfg))
	if len(apps) == 0 {
		return nil, errors.New("no Apps discovered in this Project")
	}
	name := strings.Trim(deploymentSeparators.ReplaceAllString(strings.ToLower(cfg.ProjectName), "-"), "-")
	if name == "" {
		return nil, errors.New("use a Project name with at least one letter or digit")
	}
	if name[0] < 'a' || name[0] > 'z' {
		name = "app-" + name
	}
	stack := newDeploymentStack(name + "-production")
	requirements, err := projectDescribeServiceRequirements(".", cfg)
	if err != nil {
		return nil, err
	}
	dir := filepath.FromSlash(deploymentDir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	for _, file := range []string{"compose.yaml", "forj.deploy.yml", ".env.example"} {
		current, readErr := os.ReadFile(filepath.Join(dir, file))
		if readErr == nil && !strings.HasPrefix(string(current), deploymentHeader) {
			return nil, fmt.Errorf("refusing to replace user-owned %s/%s", dir, file)
		}
		if readErr != nil && !os.IsNotExist(readErr) {
			return nil, readErr
		}
	}
	source, cleanup, err := deploymentBuildSource(ctx, revision)
	if err != nil {
		return nil, err
	}
	defer func() { runErr = errors.Join(runErr, cleanup()) }()
	buildPath, removeTool, err := deploymentBuildPath(ctx)
	if err != nil {
		return nil, err
	}
	defer removeTool()
	for _, app := range apps {
		components := projectDescribeAppComponents(cfg, app.Name)
		if !components.HasRuntime() {
			return nil, fmt.Errorf("App %s has no HTTP, worker or scheduler role to run", app.Name)
		}
		deploymentProgress.Actionf("Building %s for linux/%s", app.Name, arch)
		image, err := packageDeploymentApp(ctx, dir, app.Name, arch, source, buildPath)
		if err != nil {
			return nil, err
		}
		stack.addApp(app, components, image, arch)
		if err := stack.database(app.Name, components, requirements); err != nil {
			return nil, err
		}
	}
	if err := stack.route(domain); err != nil {
		return nil, err
	}
	stack.configureIngress(ingress)
	if err := stack.publish(dir); err != nil {
		return nil, err
	}
	deploymentProgress.Successf("Rendered %s", dir)
	return &stack, nil
}

// packageDeploymentApp stages a complete image context before changing the active Compose file.
func packageDeploymentApp(ctx context.Context, dir, name, arch, source, buildPath string) (string, error) {
	stage, err := os.MkdirTemp(dir, ".build-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	contextDir := filepath.Join(stage, "context")
	if err := os.Mkdir(contextDir, 0700); err != nil {
		return "", err
	}
	binary, err := filepath.Abs(filepath.Join(stage, "app"))
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, executable, name, "build", "-o", binary, "-trimpath", "-buildvcs=false", "-tags=timetzdata")
	cmd.Dir = source
	cmd.Env = append(cmd.Environ(), "PATH="+buildPath, "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("build %s: %w", name, err)
	}
	const dockerfile = `FROM alpine:3.23
RUN mkdir -p /data/_data/sqlite /data/storage && chown -R 65532:65532 /data
WORKDIR /data
COPY app /app
RUN chmod 0555 /app
USER 65532:65532
ENTRYPOINT ["/app"]
`
	if err := os.Rename(binary, filepath.Join(contextDir, "app")); err != nil {
		return "", err
	}
	binary = filepath.Join(contextDir, "app")
	if err := os.WriteFile(filepath.Join(contextDir, "Dockerfile"), []byte(dockerfile), 0644); err != nil {
		return "", err
	}
	file, err := os.Open(binary)
	if err != nil {
		return "", err
	}
	digest := sha256.New()
	io.WriteString(digest, dockerfile)
	_, err = io.Copy(digest, file)
	file.Close()
	if err != nil {
		return "", err
	}
	image := fmt.Sprintf("image-%x", digest.Sum(nil))
	dest := filepath.Join(dir, image)
	if err := os.Rename(contextDir, dest); err != nil && !os.IsExist(err) {
		return "", err
	}
	return "./" + image, nil
}

// deploymentStack keeps GoForj command routing and Compose services in sync.
type deploymentStack struct {
	legacyProxy bool
	nativeProxy bool
	Migrations  []string                       `yaml:"-"`
	Ingress     string                         `yaml:"-"`
	Roles       map[string]deploymentAppReport `yaml:"-"`
	Domain      string                         `yaml:"-"`
	Networks    map[string]any                 `yaml:"networks,omitempty"`
	Name        string
	Services    map[string]map[string]any
	Volumes     map[string]struct{}
	HTTPApps    []string                     `yaml:"-"`
	Credentials []string                     `yaml:"-"`
	Apps        map[string]map[string]string `yaml:"-"`
}

// newDeploymentStack isolates project resources using Compose's project name.
func newDeploymentStack(name string) deploymentStack {
	return deploymentStack{
		Roles:    make(map[string]deploymentAppReport),
		Name:     name,
		Services: make(map[string]map[string]any),
		Volumes:  make(map[string]struct{}),
		Apps:     make(map[string]map[string]string),
	}
}

// addApp keeps enabled roles together so process-local queues continue to work.
func (s *deploymentStack) addApp(app ProjectDescribeApp, c project.Components, image, arch string) {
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
	s.Roles[service] = deploymentAppReport{Roles: roles}
	volume := service + "-data"
	s.Volumes[volume] = struct{}{}
	env := map[string]string{"APP_NAME": app.Name, "APP_ENV": "production", "APP_DEBUG": "0", "LIGHTHOUSE_ENABLED": "false"}
	spec := map[string]any{
		"build":    image,
		"platform": "linux/" + arch,
		"restart":  "unless-stopped",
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
		spec["ports"] = []string{"127.0.0.1::" + port}
		spec["healthcheck"] = map[string]any{"test": []string{"CMD", "/app", "health", "--url", "http://127.0.0.1:" + port, "--fail"}, "interval": "5s", "timeout": "4s", "retries": 6}
	}
	if c.HasDatabase() {
		migration := "migrate_" + service
		s.Migrations = append(s.Migrations, migration)
		s.Services[migration] = map[string]any{
			"build":       image,
			"platform":    spec["platform"],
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
	s.Services[service] = spec
	s.Apps[app.Name] = map[string]string{"service": service, "binary": "/app"}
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
	ignorePath := filepath.Join(dir, ".gitignore")
	if _, err := os.Lstat(ignorePath); os.IsNotExist(err) {
		if err := writeFileAtomically(ignorePath, []byte("image-*/\n.build-*/\n.env\n"), 0644); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	example := deploymentHeader + "APP_KEY=\nAPP_DIAG_TOKEN=\nAPI_JWT_SECRET_KEY=\n"
	sort.Strings(s.Credentials)
	for _, key := range s.Credentials {
		example += key + "=\n"
	}
	if err := writeFileAtomically(filepath.Join(dir, ".env.example"), []byte(example), 0644); err != nil {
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
		if err := writeFileAtomically(filepath.Join(dir, doc.name), append([]byte(deploymentHeader), data...), 0644); err != nil {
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
	data, err := yaml.Marshal(map[string]any{"project": s.Name, "files": files, "host": host, "domain": s.Domain, "ingress": s.Ingress, "apps": s.Apps, "migrations": s.Migrations, "env_file": deploymentDir + "/.env"})
	if err != nil {
		return err
	}
	return writeFileAtomically(deploymentDir+".yml", append([]byte(deploymentHeader), data...), 0644)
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
	deploymentProgress.Actionf("Preparing %s", wireInstallTarget)
	if _, err := installWireIn(ctx, dir); err != nil {
		remove()
		return "", nil, err
	}
	return dir + string(os.PathListSeparator) + path, remove, nil
}
