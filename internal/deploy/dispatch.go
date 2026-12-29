package deploy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/provision"
	"goforj.dev/project"
	"golang.org/x/term"
)

// composeDeployment executes App and lifecycle commands against the selected binding.
type composeDeployment struct {
	compose.Binding
	generated     bool
	withdrawPorts bool
	inputs        compose.Inputs
	savedManifest string
}

// selectedDeployment keeps execution, help and completion on the same binding.
type selectedDeployment struct {
	composeDeployment
	args   []string
	prefix string
	saved  bool
}

// selectDeployment resolves the target without contacting Docker or reading development settings.
func selectDeployment(args []string) (*selectedDeployment, error) {
	if len(args) > 1 && args[0] == "help" && !slices.Contains(args, "--") {
		switch args[1] {
		case "use", "completion", "host:provision":
			return nil, nil
		}
	}
	if len(args) > 0 {
		switch args[0] {
		case "__complete", "completion", "--version", "host:provision":
			return nil, nil
		case "use":
			if len(args) == 1 {
				return nil, nil
			}
			return selectTarget(args[1], args[2:])
		}
	}
	return loadDeployment("forj.deploy.yml", "forj", args)
}

// selectTarget confines named targets to this checkout, independently of APP_ENV.
func selectTarget(name string, args []string) (*selectedDeployment, error) {
	if !project.IsSafeAppName(name) {
		return nil, fmt.Errorf("invalid deployment target %q. Run forj use to list targets", name)
	}
	return loadDeployment(filepath.Join("deploy", name+".yml"), "forj use "+name, args)
}

// loadDeployment allows only a missing implicit bundle to fall through to local commands.
func loadDeployment(path, prefix string, args []string) (*selectedDeployment, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if path != "forj.deploy.yml" {
			if _, statErr := os.Stat("forj.deploy.yml"); statErr == nil {
				return nil, fmt.Errorf("no deployment binding at %s. Run forj --help in this bundle", path)
			}
			if path == filepath.Join("deploy", "production.yml") {
				return nil, fmt.Errorf("no production deployment in this checkout (%s). Preview with forj deploy --dry-run, then run forj deploy", path)
			}
			if names, _ := targetNames(); len(names) > 0 {
				return nil, fmt.Errorf("no %s. Targets in this checkout: %s", path, strings.Join(names, ", "))
			}
			return nil, fmt.Errorf("no deployment binding at %s. Run forj use to list targets", path)
		}
		// A dangling deployment binding must never fall back to local execution.
		if _, statErr := os.Lstat(path); errors.Is(statErr, os.ErrNotExist) {
			return nil, nil
		}
	}
	if err != nil {
		return nil, err
	}
	binding, err := compose.ParseBinding(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	deployment := composeDeployment{Binding: binding, generated: bytes.HasPrefix(data, []byte(compose.GeneratedHeader))}
	if err := deployment.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &selectedDeployment{
		composeDeployment: deployment, args: args, prefix: prefix,
		saved: path == filepath.Join("deploy", "production.yml") && deployment.generated,
	}, nil
}

// Dispatch routes one-off commands before any source or dotenv discovery.
func Dispatch(args []string, out io.Writer) (*exec.Cmd, bool, error) {
	// The native use command owns discovery, help and opening a console.
	if len(args) > 0 && len(args) < 3 && args[0] == "use" {
		return nil, false, nil
	}
	deployment, err := selectDeployment(args)
	if err != nil {
		return nil, true, err
	}
	if deployment == nil {
		return nil, false, nil
	}
	cmd, err := deployment.dispatch(context.Background(), out, nil, nil)
	return cmd, true, err
}

// dispatch shares the execution path between one-off commands and a pinned console session.
func (d selectedDeployment) dispatch(ctx context.Context, out io.Writer, pinned *deploymentRelease, approve func(string, []string) error) (*exec.Cmd, error) {
	args := d.args
	if operation, help := deploymentHelpRequest(args); help {
		return nil, d.help(out, operation)
	}
	app, argv, err := d.invocation(args)
	if err != nil {
		return nil, err
	}
	if approve != nil {
		if err := approve(app, argv); err != nil {
			return nil, err
		}
	}
	locked := changesStack(args[0]) && (d.saved || d.portable(d.prefix))
	migrating := args[0] == "deploy" && len(d.Migrations) > 0
	// A single unverified Compose command has no gap between subprocesses to protect.
	if pinned == nil && (d.saved || locked || app != "" || migrating) {
		ctx, err = pinDockerContext(ctx, d.Host)
		if err != nil {
			return nil, err
		}
	}
	if locked {
		return nil, d.runLocked(ctx, out, pinned)
	}
	var release *deploymentRelease
	if d.saved {
		release, err = savedDeployment(ctx, d.Binding, args[0], pinned, nil)
		if err != nil {
			return nil, err
		}
	} else if pinned != nil {
		target := deploymentTarget{Project: d.Project, Host: d.Host}
		if _, err := target.verifiedDocker(ctx, *pinned); err != nil {
			return nil, err
		}
	}
	if app != "" {
		return d.execApp(ctx, app, argv, release)
	}
	if release != nil {
		d.prepareInspection(*release)
	}
	return d.command(ctx, argv)
}

// prepareInspection keeps ps and logs independent of the next bundle.
// When the operator edits local inputs, Compose can query the verified Project
// by name alone. Stack changes still require the full configuration.
func (d *composeDeployment) prepareInspection(release deploymentRelease) {
	if release.Inputs != "" {
		if inputs, err := releaseInputs(); err != nil || inputs != release.Inputs {
			d.Files, d.Migrations, d.EnvFile = nil, nil, ""
			return
		}
	}
	d.savedManifest = release.Manifest
}

// portable limits host-side port management to a generated, local bundle.
func (d composeDeployment) portable(prefix string) bool {
	return prefix == "forj" && d.generated && d.Host == "" && d.Files[0] == "compose.yaml"
}

// ExitError preserves Compose's exit code after the controller releases the host lock.
type ExitError struct{ *exec.ExitError }

// changesStack separates Compose mutations from inspection and commands delegated to Apps.
func changesStack(operation string) bool {
	switch operation {
	case "deploy", "up", "start", "restart", "stop", "down":
		return true
	}
	return false
}

// runLocked keeps the host lock until Compose has finished changing the selected services.
func (d selectedDeployment) runLocked(ctx context.Context, out io.Writer, pinned *deploymentRelease) error {
	activate := func() error {
		cmd, err := d.command(ctx, d.args)
		if err != nil {
			return err
		}
		if cmd.Stdin == nil {
			cmd.Stdin = os.Stdin
		}
		cmd.Stdout = out
		err = cmd.Run()
		if exit, ok := err.(*exec.ExitError); ok {
			return ExitError{exit}
		}
		return err
	}
	if d.saved {
		return operateSaved(ctx, d.Binding, d.args[0], pinned, func(manifest string) error {
			d.savedManifest = manifest
			return activate()
		})
	}
	if d.args[0] != "deploy" && d.args[0] != "up" {
		unlock, err := lockDeploymentHost(ctx, nil, d.Project)
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(d.Files[0])
		if err == nil {
			err = checkBundleControls(ctx, nil, d.Project, raw)
		}
		if err == nil {
			err = activate()
		}
		return errors.Join(err, unlock())
	}
	d.withdrawPorts = withdrawBundlePorts(d.args)
	if d.withdrawPorts {
		d.args = d.args[:1]
	}
	err := d.startBundle(ctx, activate)
	if err == nil && d.withdrawPorts {
		fmt.Fprintf(out, "Removed the previous TCP and UDP mappings for %s.\n", d.Project)
	}
	return err
}

// docker uses the active Docker context unless the deployment selects an SSH host.
// Ambient Compose profiles from development must never activate extra services.
func (d composeDeployment) docker(ctx context.Context, args ...string) *exec.Cmd {
	var target []string
	if d.Host != "" {
		target = []string{"--host", "ssh://" + d.Host}
	}
	cmd := compose.Docker(ctx, target, args...)
	if d.savedManifest != "" && args[0] == "compose" {
		// Each Compose invocation reads its own --file -. Keep docker exec
		// connected to the caller's stdin for interactive App commands.
		cmd.Stdin = strings.NewReader(d.savedManifest)
	}
	if d.inputs.Env != nil {
		cmd.Env = d.inputs.Env
	}
	cmd.Stderr = os.Stderr
	return cmd
}

// validate requires an unambiguous binding even when the requested operation is offline help.
func (d composeDeployment) validate() error {
	if !project.IsSafeAppName(d.Project) || len(d.Files) == 0 || len(d.Apps) == 0 {
		return errors.New("deployment requires a lowercase project name, files and apps")
	}
	if d.Host != "" {
		if _, err := provision.SSHArgs(d.Host); err != nil {
			return err
		}
	}
	for name, app := range d.Apps {
		if !project.IsSafeAppName(name) || app.Service == "" || strings.HasPrefix(app.Service, "-") || !strings.HasPrefix(app.Binary, "/") {
			return fmt.Errorf("deployment needs a service and absolute binary path for App %q", name)
		}
	}
	for _, file := range d.Files {
		if file == "" || file == "-" {
			return errors.New("expected a Compose file path")
		}
	}
	return nil
}

// invocation resolves App names and the explicit -- escape before deciding which safeguards apply.
func (d selectedDeployment) invocation(args []string) (string, []string, error) {
	prefix := d.prefix
	args = d.normalizeAppHelp(args)
	appOnly := len(args) > 0 && args[0] == "--"
	if appOnly {
		args = args[1:]
		if len(args) == 0 {
			return "", nil, fmt.Errorf("expected an App name after --. Try %s", strings.TrimSpace(prefix+" -- APP --help"))
		}
		if _, ok := d.Apps[args[0]]; !ok {
			return "", nil, fmt.Errorf("unknown deployment App %q after --", args[0])
		}
	}
	if !appOnly && isDeploymentOperation(args[0]) {
		return "", args, d.validateOperation(args)
	}
	name := project.DefaultAppName
	if _, ok := d.Apps[args[0]]; ok {
		name, args = args[0], args[1:]
	}
	_, ok := d.Apps[name]
	if !ok {
		return "", nil, fmt.Errorf("deployment has no default App. Specify an App name, for example %s", deploymentAbout(prefix, d.Apps))
	}
	if len(args) == 0 {
		return "", nil, fmt.Errorf("expected a command for App %q. Try %s --help", name, deploymentAppPrefix(prefix, name))
	}
	return name, args, nil
}

// command resolves generated Compose inputs only for operations that read them.
func (d composeDeployment) command(ctx context.Context, args []string) (*exec.Cmd, error) {
	base := []string{"compose", "--project-name", d.Project}
	if d.EnvFile == "" {
		d.EnvFile = os.DevNull
	}
	base = append(base, "--env-file", d.EnvFile)
	files := d.Files
	saved := d.savedManifest != ""
	if saved || d.generated && len(d.Migrations) > 0 {
		manifest := []byte(d.savedManifest)
		if !saved {
			raw, err := os.ReadFile(files[0])
			if err != nil {
				return nil, err
			}
			manifest = raw
		}
		inputs, err := compose.ResolveInputs(manifest, d.EnvFile, d.Host != "")
		if err != nil {
			return nil, err
		}
		d.inputs = inputs
		if inputs.Manifest != "" {
			d.savedManifest = inputs.Manifest
		}
	}
	if d.savedManifest != "" {
		// Compose resolves relative build and env paths from the bundle, even with -f -.
		base = append(base, "--project-directory", filepath.Dir(files[0]), "--file", "-")
		files = files[1:]
	}
	for _, file := range files {
		base = append(base, "--file", file)
	}
	cmd, err := d.lifecycle(ctx, base, args)
	if err == nil && saved && args[0] == "up" {
		fmt.Fprintln(os.Stderr, "Using the last deployed Compose file. To ship changes, run forj deploy from the Project root.")
	}
	return cmd, err
}

// validateOperation rejects unsupported requests before taking a lock, asking for approval or contacting Docker.
func (d selectedDeployment) validateOperation(args []string) error {
	op := args[0]
	if op == "deploy" {
		if d.saved {
			if d.prefix == "" {
				return errors.New("run up to start the saved release. To ship changes, type exit and run forj deploy from the Project root")
			}
			return errors.New("this target uses a saved release. Run forj deploy from the Project root to ship changes, or forj use production up to start it")
		}
		if slices.Contains(args[1:], "--dry-run") {
			return errors.New("preview a source deployment from the Project root with forj deploy --dry-run")
		}
		if d.portable(d.prefix) && withdrawBundlePorts(args) {
			return nil
		}
		if len(d.Migrations) > 0 && len(args) > 1 && !slices.Equal(args[1:], []string{"--build"}) {
			return errors.New("run deploy without service filters or options to migrate the whole deployment")
		}
	}
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		flag, value, inline := strings.Cut(arg, "=")
		if !slices.Contains(operationFlags(op), flag) {
			return fmt.Errorf("unsupported deployment option %q for %s", flag, op)
		}
		if operationFlagTakesValue(flag) {
			if !inline && i+1 < len(args) {
				i++
				value = args[i]
			}
			if value == "" || strings.HasPrefix(value, "-") {
				return fmt.Errorf("%s requires a value for %s", op, flag)
			}
		}
	}
	return nil
}

// withdrawBundlePorts requires a separate, unambiguous request to remove public listeners.
func withdrawBundlePorts(args []string) bool {
	return slices.Equal(args, []string{"deploy", "--publish", "none"}) || slices.Equal(args, []string{"deploy", "--publish=none"})
}

// lifecycle keeps project selection and volume ownership under the deployment's control.
func (d composeDeployment) lifecycle(ctx context.Context, base, args []string) (*exec.Cmd, error) {
	migrate := args[0] == "deploy" && len(d.Migrations) > 0
	if migrate || d.withdrawPorts && len(d.Files) > 1 {
		services, err := d.docker(ctx, append(base, "config", "--services")...).Output()
		if err != nil {
			return nil, fmt.Errorf("inspect deployment services: %w", err)
		}
		enabled := strings.Fields(string(services))
		if d.withdrawPorts && slices.Contains(enabled, "forj-ports") {
			return nil, errors.New("remove the forj-ports service from compose.override.yaml before withdrawing ports")
		}
		if migrate {
			return d.migrateBeforeReplace(ctx, base, enabled)
		}
	}
	switch args[0] {
	case "up", "deploy":
		options := []string{"up", "--detach", "--wait"}
		if args[0] == "deploy" {
			options = append(options, "--build")
		}
		base = append(base, options...)
		args = args[1:]
	}
	return d.docker(ctx, append(base, args...)...), nil
}

// migrateBeforeReplace uses the same migration order for a portable bundle and a routed update.
func (d composeDeployment) migrateBeforeReplace(ctx context.Context, base, enabled []string) (*exec.Cmd, error) {
	plan := compose.MigrationPlan{
		Inputs:  d.inputs,
		Compose: func(args ...string) *exec.Cmd { return d.docker(ctx, append(base, args...)...) },
		Docker:  func(args ...string) *exec.Cmd { return d.docker(ctx, args...) },
		Run: func(cmd *exec.Cmd) error {
			cmd.Stdout = os.Stderr
			return cmd.Run()
		},
	}
	args, err := plan.Prepare(d.Migrations, enabled)
	if err != nil {
		return nil, err
	}
	return plan.Compose(args...), nil
}

// appInspection matches complete invocations. An arbitrary command may ignore help or dry-run flags.
func appInspection(argv []string) bool {
	if len(argv) == 2 && (argv[1] == "--help" || argv[1] == "-h") {
		return argv[0] == "about" || argv[0] == "route:list" || argv[0] == "migrate"
	}
	if len(argv) == 1 {
		switch argv[0] {
		case "about", "route:list", "--help", "-h", "help":
			return true
		}
	}
	return slices.Equal(argv, []string{"about", "--json"}) || slices.Equal(argv, []string{"migrate", "--dry-run"})
}

// errNoRunningService distinguishes an empty Compose listing from a replica still starting.
var errNoRunningService = errors.New("no running container")

// execApp selects the live replica directly, without loading the next release's files or secrets.
// Writes check every managed service in the same snapshot, including on noninteractive calls.
func (d selectedDeployment) execApp(ctx context.Context, name string, args []string, release *deploymentRelease) (*exec.Cmd, error) {
	app := d.Apps[name]
	service := app.Service
	verify := d.saved && !appInspection(args)
	if verify && release == nil {
		return nil, errors.New("no matching release in this checkout. Use the checkout that deployed this Project")
	}
	query := append(serviceQuery(d.Project), "--no-trunc")
	if !verify {
		query = append(query, "--filter", "label=com.docker.compose.service="+service)
	}
	output, err := d.docker(ctx, query...).Output()
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", service, err)
	}
	services, err := deploymentServices(strings.TrimSpace(string(output)), nil)
	if err != nil {
		return nil, err
	}
	if verify && len(release.Apps) > 0 {
		if err := release.verifyServices(services); err != nil {
			return nil, err
		}
	}
	prefix := d.prefix
	if prefix != "" {
		prefix += " "
	}
	id, err := readyContainer(services, d.Project, service)
	if errors.Is(err, errNoRunningService) {
		return nil, fmt.Errorf("%w. Start the service with %sup %s", err, prefix, service)
	}
	if err != nil {
		return nil, fmt.Errorf("%w. Check %sps --all and %slogs %s", err, prefix, prefix, service)
	}
	execution := []string{"exec", "-i"}
	if term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())) {
		execution = append(execution, "-t")
	}
	// Scope examples to this App without changing the environment of ordinary commands.
	if appCommandHelp(args) {
		execution = append(execution, "--env", "FORJ_COMMAND_PREFIX="+deploymentAppPrefix(d.prefix, name))
	}
	execution = append(execution, id, app.Binary)
	return d.docker(ctx, append(execution, args...)...), nil
}

// readyContainer pins a single running replica by ID so a concurrent replacement
// cannot redirect a command or cause a retry after an uncertain result.
func readyContainer(rows []serviceStatus, projectName, service string) (string, error) {
	running := false
	for _, row := range rows {
		if row.project != projectName || row.Service != service || row.State != "running" {
			continue
		}
		running = true
		if validDockerID(row.ID) && (row.Health == "healthy" || row.Health == "" && !strings.Contains(row.Status, "(")) {
			return row.ID, nil
		}
	}
	if !running {
		return "", fmt.Errorf("%w for %s/%s", errNoRunningService, projectName, service)
	}
	return "", fmt.Errorf("no ready container for %s/%s", projectName, service)
}
