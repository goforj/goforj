package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/descriptor"
	"goforj.dev/internal/envfile"
	"goforj.dev/internal/projectlayout"
	"goforj.dev/project"
)

// deploymentPlan preserves discovery order and the proposed stack before any build or host changes.
type deploymentPlan struct {
	*deploymentStack
	projectName     string
	targetName      string
	environmentFile string
	apps            []string
	excluded        []string
	localDefaults   map[string][]string
	savedHost       bool
	keepHTTPS       bool
	override        bool
	createEnv       bool
	offline         bool
	volumeIDs       map[string]string
	newPasswordKeys map[string]string
}

// planDeployment lets a preview and a real deployment share resource and ownership checks.
func planDeployment() (*deploymentPlan, error) {
	return planTarget("production", nil)
}

// planTarget derives names from the selected target while keeping APP_ENV independent.
func planTarget(name string, work *releaseWork) (*deploymentPlan, error) {
	return planTargetInputs(".", name, work, "")
}

// previewPlan uses the selected revision's source settings without registering a
// build worktree or reading private state from the deployment host.
func (c Cmd) previewPlan(ctx context.Context) (_ *deploymentPlan, runErr error) {
	c.DryRun = true
	source, cleanup, err := c.buildSource(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { runErr = errors.Join(runErr, cleanup()) }()
	work := &releaseWork{dir: filepath.Join("deploy", c.Target)}
	plan, err := planTargetInputs(source, c.Target, work, c.EnvFile)
	if err != nil || !plan.override {
		return plan, err
	}
	raw, err := optionalInput(filepath.Join(work.dir, "compose.override.yaml"))
	if err != nil {
		return nil, err
	}
	// An empty local file explicitly clears the override saved on the host.
	plan.override = len(raw) > 0
	if err := checkManagedMounts(raw); err != nil {
		return nil, err
	}
	return plan, nil
}

// configureRouting keeps exposure checks identical in previews and real deployments.
func (p *deploymentPlan) configureRouting(c Cmd) error {
	p.configureIngress(c.Ingress)
	if err := p.route(c.Domain); err != nil {
		return err
	}
	if err := p.configureOrigin(); err != nil {
		return err
	}
	return p.configurePorts(c.Publish)
}

// checkContainerNames catches ambiguous Compose names before a build, migration
// or route change. Keep Compose's automatic names so up --scale still works.
func (s deploymentStack) checkContainerNames(ctx context.Context, args []string) error {
	names := slices.Sorted(maps.Keys(s.Services))
	for i, name := range names {
		names[i] = regexp.QuoteMeta(name)
	}
	filter := "name=^/" + regexp.QuoteMeta(s.Name) + "-(" + strings.Join(names, "|") + ")-[0-9]+$"
	const format = `{{.Names}}|{{.Label "com.docker.compose.project"}}`
	output, err := compose.Docker(ctx, args, "ps", "-a", "--filter", filter, "--format", format).Output()
	if err != nil {
		return fmt.Errorf("check Compose container names on the Docker host: %w", err)
	}
	for line := range strings.Lines(string(output)) {
		name, owner, ok := strings.Cut(strings.TrimSpace(line), "|")
		if !ok {
			return errors.New("could not verify Docker container ownership")
		}
		if owner != s.Name {
			return fmt.Errorf("Docker container %s already exists outside %s. Choose another target name or set a distinct container_name in the target's compose.override.yaml", name, s.Name)
		}
	}
	return nil
}

// planTargetInputs keeps an explicit settings file independent of a portable bundle's credentials.
func planTargetInputs(source, name string, work *releaseWork, envFile string) (*deploymentPlan, error) {
	cfg, err := project.LoadProjectConfigAt(source)
	if err != nil {
		return nil, err
	}
	layout, err := projectlayout.Discover(source)
	if err != nil {
		return nil, err
	}
	apps := descriptor.Apps(cfg, layout.RuntimeApps(cfg))
	if len(apps) == 0 {
		return nil, errors.New("no Apps discovered in this Project")
	}
	projectName, err := composeProject(cfg.ProjectName, name)
	if err != nil {
		return nil, err
	}
	stack := newDeploymentStack(projectName)
	stack.source = source
	stack.work = work
	inventory, err := descriptor.ResolveServices(source, cfg)
	if err != nil {
		return nil, err
	}
	stack.dbDrivers = inventory.DatabaseDrivers
	stack.dbManaged = cfg.Render.Components.Docker
	dir := stack.work.directory()
	var manifest string
	for _, file := range []string{"compose.yaml", "forj.deploy.yml", ".env.example"} {
		current, readErr := os.ReadFile(filepath.Join(dir, file))
		if readErr == nil && !strings.HasPrefix(string(current), deploymentHeader) {
			return nil, fmt.Errorf("refusing to replace user-owned %s/%s", dir, file)
		}
		if readErr != nil && !os.IsNotExist(readErr) {
			return nil, readErr
		}
		if file == "compose.yaml" {
			manifest = string(current)
		}
	}
	plan := &deploymentPlan{deploymentStack: &stack, projectName: cfg.ProjectName, targetName: name, environmentFile: envFile, localDefaults: make(map[string][]string)}
	var settings map[string]string
	if envFile != "" {
		data, err := optionalInput(envFile)
		if err != nil {
			return nil, err
		}
		if len(data) == 0 {
			return nil, fmt.Errorf("expected production settings in %s", envFile)
		}
		settings = envfile.Values(strings.Split(string(data), "\n"))
	} else {
		plan.createEnv, err = needsEnvironment(dir)
		if err != nil {
			return nil, err
		}
		if !plan.createEnv {
			data, err := os.ReadFile(filepath.Join(dir, ".env"))
			if err != nil {
				return nil, err
			}
			contents := string(data)
			plan.volumeIDs, err = parseVolumeIDs(dir, contents)
			if err != nil {
				return nil, err
			}
			settings = envfile.Values(strings.Split(contents, "\n"))
		}
	}

	override, err := os.Stat(filepath.Join(dir, "compose.override.yaml"))
	if err == nil {
		if !override.Mode().IsRegular() {
			return nil, fmt.Errorf("expected a file at %s/compose.override.yaml", dir)
		}
		plan.override = true
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	for _, app := range apps {
		components := descriptor.AppComponents(cfg, app.Name)
		if !components.HasRuntime() {
			plan.excluded = append(plan.excluded, app.Name)
			continue
		}
		plan.apps = append(plan.apps, app.Name)
		plan.localDefaults[app.Name] = deploymentDefaults(components)
		stack.addApp(app, components, settings)
		if err := stack.database(app.Name, components, inventory.Requirements, settings); err != nil {
			return nil, err
		}
	}
	if len(plan.apps) == 0 {
		return nil, fmt.Errorf("no HTTP, worker or scheduler role to run in %s", strings.Join(plan.excluded, ", "))
	}
	if envFile != "" {
		plan.newPasswordKeys = make(map[string]string)
		for volume, key := range stack.passwordKeys {
			if settings[key] == "" {
				plan.newPasswordKeys[volume] = key
			}
		}
	} else if err := plan.checkDatabasePasswords(manifest); err != nil {
		return nil, err
	}
	return plan, nil
}

// deploymentDefaults describes process-local choices without reading private driver settings.
func deploymentDefaults(c project.Components) []string {
	var defaults []string
	if c.Cache {
		defaults = append(defaults, "in-memory cache")
	}
	if c.Jobs {
		defaults = append(defaults, "in-process queue")
	}
	if c.Events {
		defaults = append(defaults, "in-process events")
	}
	if c.Storage {
		defaults = append(defaults, "local storage")
	}
	return defaults
}

// reportChanges makes exclusions and public exposure visible before building or provisioning.
func (p deploymentPlan) reportChanges() {
	if len(p.excluded) > 0 {
		deploymentProgress.Infof("Skipping CLI-only Apps without a runtime · %s", strings.Join(p.excluded, ", "))
	}
	if p.keepHTTPS {
		deploymentProgress.Warnf("%s", p.savedRouteHint())
	}
	for _, name := range p.HTTPApps {
		if warning := p.Listeners.httpWarning(name, p.previewApp(name).InternalPort); warning != "" {
			deploymentProgress.Warnf("%s", warning)
		}
	}
}

// savedRouteHint distinguishes the Compose binding from the shared proxy's public route.
func (p deploymentPlan) savedRouteHint() string {
	return fmt.Sprintf("--ingress loopback keeps https://%s public. To remove HTTPS, run forj deploy:unroute --target %s.", p.Domain, p.targetName)
}

// needsEnvironment refuses to regenerate missing credentials in an existing bundle.
func needsEnvironment(dir string) (bool, error) {
	path := filepath.Join(dir, ".env")
	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return false, fmt.Errorf("expected a regular file at %s", path)
		}
		return false, nil
	}
	if !os.IsNotExist(err) {
		return false, err
	}
	for _, marker := range []string{filepath.Join(dir, "forj.deploy.yml")} {
		if _, err := os.Lstat(marker); err == nil {
			return false, fmt.Errorf("production credentials are missing. Restore %s from backup before retrying", path)
		} else if !os.IsNotExist(err) {
			return false, err
		}
	}
	return true, nil
}

// defaultHTTP keeps first-run prompts and explicit domain validation in sync.
func (s deploymentStack) defaultHTTP() bool {
	return slices.Contains(s.HTTPApps, project.DefaultAppName)
}

// deploymentPreview is an allowlist. Compose services and environment values stay out of reports.
type deploymentPreview struct {
	Excluded          []string                        `json:"excluded,omitempty"`
	SavedTarget       bool                            `json:"saved_target,omitempty"`
	Ingress           string                          `json:"ingress,omitempty"`
	WithdrawListeners bool                            `json:"withdraw_listeners,omitempty"`
	Listeners         deploymentListeners             `json:"listeners,omitempty"`
	SchemaVersion     int                             `json:"schema_version"`
	Target            string                          `json:"target,omitempty"`
	DryRun            bool                            `json:"dry_run"`
	Project           string                          `json:"project"`
	Environment       string                          `json:"environment"`
	Host              string                          `json:"host,omitempty"`
	Context           string                          `json:"context,omitempty"`
	Domain            string                          `json:"domain,omitempty"`
	Revision          string                          `json:"revision,omitempty"`
	Provision         bool                            `json:"provision"`
	GrantDockerAccess bool                            `json:"grant_docker_access"`
	Override          bool                            `json:"compose_override"`
	Apps              map[string]deploymentPreviewApp `json:"apps"`
	Migrations        []string                        `json:"migrations,omitempty"`
	RollbackReason    string                          `json:"rollback_reason,omitempty"`
}

// deploymentPreviewApp describes planned exposure without predicting host-assigned ports.
type deploymentPreviewApp struct {
	Defaults      []string `json:"defaults,omitempty"`
	Roles         []string `json:"roles"`
	HTTP          string   `json:"http,omitempty"`
	InternalPort  string   `json:"internal_port,omitempty"`
	Database      string   `json:"database,omitempty"`
	DatabaseOwner string   `json:"database_owner,omitempty"`
}

// previewApp derives the public summary from the same services that Compose will run.
func (p deploymentPlan) previewApp(name string) deploymentPreviewApp {
	env := p.Services[name]["environment"].(map[string]string)
	app := deploymentPreviewApp{Roles: p.Roles[name].Roles, Defaults: p.localDefaults[name], InternalPort: env["API_HTTP_PORT"], Database: env["DB_DRIVER"]}
	if app.InternalPort != "" {
		switch {
		case name == project.DefaultAppName && p.Domain != "":
			app.HTTP = "https"
		case p.Ingress == "external":
			app.HTTP = "external"
		default:
			app.HTTP = "loopback"
		}
	}
	if app.Database != "" {
		switch {
		case app.Database == "sqlite":
			app.DatabaseOwner = "volume"
		case p.Services["database_"+name] != nil:
			app.DatabaseOwner = "compose"
		default:
			app.DatabaseOwner = "external"
		}
	}
	return app
}

// deployCommand repeats only validated CLI options. Saved settings stay implicit
// so a repeat deployment can still use the checkout's usual one-command path.
func (c Cmd) deployCommand() string {
	args := []string{"forj", "deploy"}
	for _, option := range []struct{ flag, value string }{
		{"--target", c.Target}, {"--env-file", c.EnvFile}, {"--host", c.Host}, {"--domain", c.Domain}, {"--ingress", c.Ingress},
		{"--publish", strings.Join(c.Publish, ",")}, {"--revision", c.Revision},
	} {
		if strings.HasPrefix(option.value, "-") {
			args = append(args, option.flag+"="+previewShellArg(option.value))
		} else if option.value != "" {
			args = append(args, option.flag, previewShellArg(option.value))
		}
	}
	if c.Provision {
		args = append(args, "--provision")
	}
	if c.GrantDockerAccess {
		args = append(args, "--grant-docker-access")
	}
	if c.NoInteraction {
		args = append(args, "--no-interaction")
	}
	if c.Verbose {
		args = append(args, "--verbose")
	}
	if c.JSON {
		args = append(args, "--json")
	}
	return strings.Join(args, " ")
}

// previewShellArg keeps a suggested command literal when a path contains shell syntax.
func previewShellArg(value string) string {
	if value != "" && strings.IndexFunc(value, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_@%+=:,./-", r))
	}) == -1 {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

// preview keeps offline checks independent of Docker, SSH, Wire and production secrets.
func (p deploymentPlan) preview(out io.Writer, cmd Cmd, next string, chooseHost bool) error {
	report := deploymentPreview{
		Excluded: p.excluded, SavedTarget: p.savedHost,
		SchemaVersion: 1, Target: p.targetName, DryRun: true, Project: p.Name, Environment: "production",
		Host: cmd.Host, Context: cmd.dockerContext, Domain: p.Domain, Ingress: p.Ingress, Revision: cmd.Revision, Provision: cmd.Provision,
		GrantDockerAccess: cmd.GrantDockerAccess, Override: p.override, Migrations: p.Migrations,
		Listeners: p.Listeners, WithdrawListeners: slices.Equal(cmd.Publish, []string{"none"}),
		Apps: make(map[string]deploymentPreviewApp, len(p.apps)),
	}
	for _, name := range p.apps {
		report.Apps[name] = p.previewApp(name)
	}
	if len(report.Migrations) > 0 {
		report.RollbackReason = migrationRollbackReason
	}
	if cmd.JSON {
		return json.NewEncoder(out).Encode(report)
	}
	var b strings.Builder
	destination := cmd.destinationLabel()
	needsHost := cmd.NoInteraction && !p.savedHost && cmd.Host == ""
	if needsHost {
		destination = "SSH host required (--host USER@HOST)"
	}
	fmt.Fprintf(&b, "Deployment preview · %s\n  Target     %s\n", p.Name, destination)
	if p.savedHost {
		fmt.Fprintln(&b, "  Saved in   deploy.yaml")
	}
	if cmd.Revision != "" {
		fmt.Fprintf(&b, "  Revision   %s\n", cmd.Revision)
	}
	if cmd.Provision {
		fmt.Fprintf(&b, "  Provision  Install Docker or a missing Compose plugin. Inspect with forj host:provision %s --dry-run\n", cmd.Host)
		if cmd.GrantDockerAccess {
			fmt.Fprintln(&b, "             Grant root-equivalent Docker group access if installing the engine.")
		}
	}
	hasDefaults := false
	for _, name := range p.apps {
		app := report.Apps[name]
		warning := p.Listeners.httpWarning(name, app.InternalPort)
		fmt.Fprintf(&b, "\n  App        %s (%s)\n", name, strings.Join(app.Roles, ", "))
		switch app.HTTP {
		case "https":
			fmt.Fprintf(&b, "  HTTPS      https://%s (ports 80 and 443)\n", p.Domain)
			if !p.keepHTTPS {
				fmt.Fprintln(&b, "  Proxy      Reuse the host proxy or start GoForj Ingress")
			}
			if reason := p.handoffExclusion(p.override); reason != "" {
				fmt.Fprintln(&b, "  Warning    "+handoffWarning(reason))
			} else {
				fmt.Fprintln(&b, "  Handoff    Eligible with an active managed route and no Compose override")
			}
		case "external":
			fmt.Fprintf(&b, "  HTTP       Internal port %s for an external proxy\n", app.InternalPort)
		case "loopback":
			if warning == "" {
				fmt.Fprintln(&b, "  HTTP       Private port on the Docker host (127.0.0.1)")
			}
		}
		if warning != "" {
			fmt.Fprintf(&b, "  Warning    %s\n", warning)
		}
		if app.Database != "" {
			fmt.Fprintf(&b, "  Database   %s (%s)\n", app.Database, app.DatabaseOwner)
		}
		if len(app.Defaults) > 0 {
			hasDefaults = true
			fmt.Fprintf(&b, "  Defaults   %s\n", strings.Join(app.Defaults, ", "))
		}
	}
	if len(p.excluded) > 0 {
		fmt.Fprintf(&b, "\n  Skipped    %s (CLI only)\n", strings.Join(p.excluded, ", "))
	}
	if hasDefaults {
		fmt.Fprintf(&b, "\nProduction settings can override defaults. Check with %s after deployment.\n", deploymentAbout("forj use "+p.targetName, p.Apps))
	}
	if p.keepHTTPS {
		fmt.Fprintf(&b, "\n%s\n", p.savedRouteHint())
	}
	if len(report.Listeners) != 0 {
		fmt.Fprintln(&b, "\nPublic ports on all IPv4 interfaces of the Docker host")
		report.Listeners.print(&b)
	}
	if report.WithdrawListeners {
		fmt.Fprintln(&b, "\n  Ports      Remove this Project's TCP and UDP proxy")
	}
	if len(report.Migrations) > 0 {
		fmt.Fprintf(&b, "\n  Migrations %s before App replacement.\n             %s\n", strings.Join(report.Migrations, ", "), report.RollbackReason)
	}
	if p.override {
		fmt.Fprintf(&b, "\n  Override   %s/compose.override.yaml may change these settings.\n", p.work.directory())
	}
	if p.environmentFile != "" {
		fmt.Fprintln(&b, "\n  Secrets    Use the supplied settings file to replace the host settings.")
		if len(p.newPasswordKeys) > 0 {
			fmt.Fprintln(&b, "             Deployment checks existing database volumes before generating missing passwords.")
		}
	} else if p.createEnv {
		fmt.Fprintf(&b, "\n  Secrets    GoForj keeps settings on the deployment host and creates them on first use.\n")
	} else if len(p.newPasswordKeys) > 0 {
		fmt.Fprintf(&b, "\n  Secrets    Add passwords for new databases to %s/.env. Restore original passwords for existing databases.\n", p.work.directory())
	} else if len(p.volumeIDs) > 0 {
		fmt.Fprintln(&b, "\n  Secrets    Generated offline. Deployment checks existing volumes before starting services.")
	}
	fmt.Fprintln(&b, "\nOffline preview. No files changed or hosts contacted.")
	if p.savedHost && (p.Domain != "" || len(p.Listeners) != 0) {
		fmt.Fprintf(&b, "Check live routes with %s. Withdrawn routes stay closed until explicitly restored.\n", deploymentCommand(p.targetName, "deploy:status"))
	}
	if chooseHost {
		fmt.Fprintln(&b, "In a terminal, choose an SSH host or press Enter for the defaults above.")
	}
	if needsHost {
		fmt.Fprintf(&b, "For unattended deployment, replace USER@HOST with the SSH destination.\n  %s --host USER@HOST\n", next)
	} else {
		fmt.Fprintf(&b, "To deploy, run\n  %s\n", next)
	}
	_, err := io.WriteString(out, b.String())
	return err
}
