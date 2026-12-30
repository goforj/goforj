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
	"goforj.dev/internal/deploy/targets"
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
			return customTarget(args[1], args[2:])
		}
	}
	return loadDeployment("forj.deploy.yml", "forj", args)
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
	}, nil
}

// Dispatch runs before local dotenv discovery. A selected target that cannot
// be reached must never turn a production operation into a local command.
func Dispatch(args []string, out io.Writer) (*exec.Cmd, bool, error) {
	ctx := context.Background()
	args = runtimeArgs(args)
	explicit := len(args) > 2 && args[0] == "use"
	if !explicit {
		if len(args) > 0 && args[0] == "use" {
			return nil, false, nil
		}
		d, err := selectDeployment(args)
		if err != nil {
			return nil, true, err
		}
		if d != nil {
			cmd, err := d.dispatch(ctx, out, nil, nil)
			return cmd, true, err
		}
		if !runtimeCommand(args) {
			return nil, false, nil
		}
	}
	var choice targets.Selection
	if explicit {
		choice.Name, args = args[1], args[2:]
		args = runtimeArgs(args)
		if err := targets.ValidateName(choice.Name); err != nil {
			return nil, true, err
		}
	} else {
		var err error
		choice, err = targets.Active()
		if err != nil {
			return nil, true, err
		}
		if choice.Name == "" {
			return nil, false, nil
		}
		if os.Getenv("CI") != "" {
			return nil, true, errors.New("CI cannot inherit an interactive target. Specify forj use NAME COMMAND and use --no-interaction for changes")
		}
	}
	unattended := explicit && len(args) > 0 && args[0] == "--no-interaction"
	if unattended {
		args = args[1:]
	}
	if len(args) == 0 {
		return nil, true, errors.New("supply a command after the deployment target")
	}
	if explicit && explicitSourceCommand(args) {
		return nil, true, errors.New("this command runs locally from the Project checkout. Run forj COMMAND without use NAME")
	}
	cfg, err := targets.Load()
	if err != nil {
		return nil, true, err
	}
	if _, exists := cfg.Targets[choice.Name]; exists {
		if handled, err := managedTargetHelp(choice.Name, args, out, explicit); handled {
			return nil, true, err
		}
		requested := ""
		if explicit {
			requested = choice.Name
		}
		ctx, host, err := openDeployment(ctx, requested)
		if err != nil {
			return nil, true, err
		}
		if !explicit && host.selected != choice {
			return nil, true, errors.New("the active deployment changed. Check forj use and retry")
		}
		cmd, err := host.runtime(ctx, args, out, explicit, unattended)
		return cmd, true, err
	}
	d, err := customTarget(choice.Name, args)
	if err != nil {
		return nil, true, err
	}
	if !explicit {
		if choice.Binding == "" || d.Project != choice.Project {
			return nil, true, fmt.Errorf("the Compose project for %s changed. Review the binding and run forj use %s again", choice.Name, choice.Name)
		}
		d.prefix = "forj"
		if choice.Context != "" {
			if d.Host != "" {
				return nil, true, errors.New("deployment transport changed. Verify it with forj use")
			}
			ctx = compose.WithDockerContext(ctx, choice.Context)
		} else if choice.Host != d.Host && !(d.Host == "" && choice.Host == os.Getenv("DOCKER_HOST") && os.Getenv("DOCKER_CONTEXT") == "") {
			return nil, true, errors.New("deployment destination changed. Verify it with forj use")
		}
	}
	var pinned *deploymentRelease
	if choice.Daemon != "" {
		pinned = &deploymentRelease{Project: d.Project, Daemon: choice.Daemon}
	}
	approve := func(app string, argv []string) error {
		return approveOperation(choice.Name, d.Project, deploymentDockerChoice(ctx, d.Host), explicit, unattended, operationWarning(app, argv))
	}
	cmd, err := d.dispatch(ctx, out, pinned, approve)
	return cmd, true, err
}

// dispatch runs portable bundles and operator-owned Compose bindings.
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
	locked := changesStack(args[0]) && d.portable(d.prefix)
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
	if pinned != nil {
		target := deploymentTarget{Project: d.Project, Host: d.Host}
		if _, err := target.verifiedDocker(ctx, *pinned); err != nil {
			return nil, err
		}
	}
	if app != "" {
		return d.execApp(ctx, app, argv, nil)
	}
	return d.command(ctx, argv)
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
	if !targets.ValidProject(d.Project) || len(d.Files) == 0 || len(d.Apps) == 0 {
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
		resolve := compose.ResolveInputs
		if saved {
			resolve = compose.ReleaseInputs
		}
		inputs, err := resolve(manifest, d.EnvFile, d.Host != "")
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
			return errors.New("run forj deploy from the Project root to ship changes or forj up to start the saved release")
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
	if len(argv) == 2 && argv[0] == "help" {
		return argv[1] == "about" || argv[1] == "route:list" || argv[1] == "migrate"
	}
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
		return nil, errors.New("no matching release on the host. Run forj deploy:status")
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
