package deploy

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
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
	// generated records metadata provenance independently of deployment ownership.
	generated     bool
	activation    *releaseActivation
	withdrawPorts bool
	inputs        compose.Inputs
	logsTarget    string
	savedManifest string
}

// deploymentMode fixes the ownership policy independently of display prefixes
// and of generated metadata used to validate Compose inputs.
type deploymentMode uint8

const (
	// customDeployment leaves lifecycle and data ownership with the operator.
	customDeployment deploymentMode = iota
	// portableDeployment protects writes made from a standalone generated bundle.
	portableDeployment
	// managedDeployment resolves the saved release and ownership from the host.
	managedDeployment
)

// selectedDeployment keeps execution, help and completion on the same binding.
type selectedDeployment struct {
	composeDeployment
	args       []string
	prefix     string
	target     string
	mode       deploymentMode
	explicit   bool
	unattended bool
}

// standaloneBinding fixes ownership for a top-level binding while keeping
// source-only commands available inside a copied bundle.
func standaloneBinding(args []string) (*selectedDeployment, error) {
	if len(args) > 1 && args[0] == "help" && !slices.Contains(args, "--") {
		switch args[1] {
		case "use", "completion", "host:provision":
			return nil, nil
		}
	}
	if len(args) > 0 {
		switch args[0] {
		case "__complete", "completion", "--version", "host:provision", "use":
			return nil, nil
		}
	}
	binding, err := loadDeployment("forj.deploy.yml")
	if err != nil || binding == nil {
		return nil, err
	}
	mode := customDeployment
	if binding.generated && binding.Host == "" && binding.Files[0] == "compose.yaml" {
		mode = portableDeployment
	}
	return &selectedDeployment{composeDeployment: *binding, mode: mode, args: args, prefix: "forj"}, nil
}

// loadDeployment distinguishes absent files from broken bindings. The caller
// decides whether an absent file means a local checkout or a missing target.
func loadDeployment(path string) (*composeDeployment, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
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
	return &deployment, nil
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
		d, err := standaloneBinding(args)
		if err != nil {
			return nil, true, err
		}
		if d != nil {
			if err := d.bundleConfirmation(); err != nil {
				return nil, true, err
			}
			if d.unattended && len(d.args) == 0 {
				return nil, true, fmt.Errorf("missing bundle command. Use forj --confirm %s COMMAND", d.Project)
			}
			cmd, err := d.dispatch(ctx, out, nil, nil)
			return cmd, true, err
		}
		if !runtimeCommand(args) {
			return nil, false, nil
		}
	}
	var choice targets.Selection
	var name string
	if explicit {
		name, args = args[1], args[2:]
		args = runtimeArgs(args)
		if err := targets.ValidateName(name); err != nil {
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
		name = choice.Name
	}
	unattended := explicit && len(args) > 0 && args[0] == "--no-interaction"
	if unattended {
		args = args[1:]
	}
	if len(args) == 0 {
		return nil, true, errors.New("supply a command after the deployment target")
	}
	if explicit && explicitSourceCommand(args) {
		return nil, true, explicitSourceError(name, args, unattended)
	}
	cfg, err := targets.Load()
	if err != nil {
		return nil, true, err
	}
	if explicit {
		choice, err = activeTarget(name)
		if err != nil {
			return nil, true, err
		}
	}
	if _, managed := cfg.Targets[name]; managed {
		if err := requireDeploymentProject(); err != nil {
			return nil, true, err
		}
		d, err := configuredDestination(cfg, name, choice, existingTarget)
		if err != nil {
			return nil, true, err
		}
		command := d.managedCommand(args, explicit, unattended)
		if handled, err := command.preflight(out, d.label()); handled {
			return nil, true, err
		}
		ctx, host, err := d.open(ctx)
		if err != nil {
			return nil, true, err
		}
		cmd, err := host.runtime(ctx, command, out)
		return cmd, true, err
	}
	d, err := customTarget(name, args)
	if err != nil {
		return nil, true, err
	}
	d.explicit = explicit
	var pinned *deploymentRelease
	if choice.Daemon != "" {
		ctx, err = d.selectionContext(ctx, choice)
		if err != nil {
			return nil, true, err
		}
		if !explicit {
			d.prefix = "forj"
		}
		pinned = &deploymentRelease{Project: d.Project, Daemon: choice.Daemon}
	}
	approve := func(app string, argv []string) error {
		return approveOperation(name, d.Project, deploymentDockerChoice(ctx, d.Host), explicit, unattended, d.operationWarning(app, argv), d.changeHint())
	}
	cmd, err := d.dispatch(ctx, out, pinned, approve)
	return cmd, true, err
}

// managedCommand keeps the target and consent flags consistent from offline
// validation through execution, even after the host supplies the App bindings.
func (d destination) managedCommand(args []string, explicit, unattended bool) selectedDeployment {
	command := selectedDeployment{
		mode: managedDeployment, prefix: "forj", target: d.name, args: args,
		explicit: explicit, unattended: unattended,
	}
	command.Project = d.project
	if explicit {
		command.prefix = runtimePrefix(d.name)
	}
	return command
}

// preflight resolves help and lifecycle syntax before a host lookup or an
// approval prompt. Only the deployed App knows its own command grammar.
func (d selectedDeployment) preflight(out io.Writer, label string) (bool, error) {
	if operation, help := deploymentHelpRequest(d.args); help {
		return true, d.help(out, operation, label)
	}
	op := d.args[0]
	if !isDeploymentOperation(op) {
		return false, nil
	}
	err := d.validateOperation(d.args)
	if err != nil && op != "deploy" {
		if d.target != "" && changesStack(op) && slices.ContainsFunc(d.args[1:], misplacedTargetFlag) {
			return true, fmt.Errorf("%w. For unattended changes, use %s", err, d.automationHint(""))
		}
		return true, fmt.Errorf("%w. Run %s %s --help", err, d.prefix, op)
	}
	return err != nil, err
}

// misplacedTargetFlag spots source flags accidentally passed to a service command.
func misplacedTargetFlag(arg string) bool {
	flag, _, _ := strings.Cut(arg, "=")
	return flag == "--target" || flag == "--no-interaction"
}

// dispatch runs portable bundles and operator-owned Compose bindings.
func (d selectedDeployment) dispatch(ctx context.Context, out io.Writer, pinned *deploymentRelease, approve func(string, []string) error) (*exec.Cmd, error) {
	d.logsTarget = d.target
	if handled, err := d.preflight(out, deploymentDockerChoice(ctx, d.Host)); handled {
		return nil, err
	}
	args := d.args
	app, argv, err := d.invocation()
	if err != nil {
		return nil, err
	}
	if approve != nil {
		if err := approve(app, argv); err != nil {
			return nil, err
		}
	}
	bundleWrite := d.mode == portableDeployment && d.operationWarning(app, argv) != ""
	migrating := args[0] == "deploy" && len(d.Migrations) > 0
	// A single unverified Compose command has no gap between subprocesses to protect.
	if pinned == nil && (bundleWrite || app != "" || migrating) {
		ctx, err = pinDockerContext(ctx, d.Host)
		if err != nil {
			return nil, err
		}
	}
	if bundleWrite {
		return nil, d.runBundle(ctx, app, argv, out)
	}
	if pinned != nil {
		target := deploymentTarget{Project: d.Project, Host: d.Host}
		if _, err := target.verifiedDocker(ctx, *pinned); err != nil {
			return nil, err
		}
	}
	if app != "" {
		run, err := d.execApp(ctx, app, argv, nil)
		return run.client, err
	}
	return d.command(ctx, argv)
}

// ExitError carries the command result through deployment cleanup, whether
// the Docker client reported it directly or the App confirmed it after detach.
type ExitError struct {
	error
	code int
}

// ExitCode lets the CLI preserve the command's status even when cleanup joins other errors.
func (e ExitError) ExitCode() int {
	return e.code
}

// Unwrap keeps process diagnostics available to callers inspecting a Docker exit.
func (e ExitError) Unwrap() error {
	return e.error
}

// changesStack separates Compose mutations from inspection and commands delegated to Apps.
func changesStack(operation string) bool {
	op, _ := operationPolicy(operation)
	return op.mutates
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

// validateAppCommand checks names from the live release, which may include
// Apps missing from this branch. An App selector must never imply stack removal.
func (d selectedDeployment) validateAppCommand(app, command string, escaped bool) error {
	if !escaped && StackOnlyCommand(command) {
		return fmt.Errorf("down removes the whole stack. Use %s down for the stack, %s stop SERVICE for one service, or forj use %s -- %s down for the App command", d.prefix, d.prefix, d.target, app)
	}
	if !d.explicit && command != "help" && sourceCommand(command) && !AppOwnedCommand(command) {
		return fmt.Errorf("framework command %q runs locally. Check out App %q to use it, or see deployed commands with forj use %s -- %s --help", command, app, d.target, app)
	}
	return nil
}

// invocation resolves App names and the explicit -- escape before deciding which safeguards apply.
func (d selectedDeployment) invocation() (string, []string, error) {
	args := d.args
	if isDeploymentOperation(args[0]) {
		if args[0] == "logs" && !slices.ContainsFunc(args[1:], func(arg string) bool {
			return arg == "--tail" || strings.HasPrefix(arg, "--tail=")
		}) {
			args = append(slices.Clip(args), "--tail="+compose.DefaultLogTail)
		}
		return "", args, nil
	}
	prefix := d.prefix
	args = d.normalizeAppHelp(args)
	escaped := args[0] == "--"
	if escaped {
		args = args[1:]
		if len(args) == 0 {
			return "", nil, fmt.Errorf("expected an App name after --. Try %s", strings.TrimSpace(prefix+" -- APP --help"))
		}
		if _, ok := d.Apps[args[0]]; !ok {
			return "", nil, fmt.Errorf("unknown deployment App %q after --", args[0])
		}
	}
	name := project.DefaultAppName
	if _, ok := d.Apps[args[0]]; ok {
		name, args = args[0], args[1:]
		if cmd := runtimeArgs(args); d.target != "" && len(cmd) > 0 {
			if err := d.validateAppCommand(name, cmd[0], escaped); err != nil {
				return "", nil, err
			}
		}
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

// validateOperation rejects unsupported requests before taking a lock, asking for approval or contacting Docker.
func (d selectedDeployment) validateOperation(args []string) error {
	op := args[0]
	if op == "deploy" {
		if d.mode == managedDeployment {
			return managedDeployHint(d.target, args, d.unattended)
		}
		if slices.Contains(args[1:], "--dry-run") {
			if d.target != "" {
				return fmt.Errorf("custom Compose deployments do not support --dry-run. Run %s deploy --help for available options", runtimePrefix(d.target))
			}
			return errors.New("preview a source deployment from the Project root with forj deploy --dry-run")
		}
		if d.mode == portableDeployment && withdrawBundlePorts(args) {
			return nil
		}
		if len(d.Migrations) > 0 && len(args) > 1 && !slices.Equal(args[1:], []string{"--build"}) {
			return errors.New("run deploy without service filters or options to migrate the whole deployment")
		}
	}
	policy, _ := operationPolicy(op)
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		flag, value, inline := strings.Cut(arg, "=")
		option, ok := policy.flag(flag)
		if !ok {
			return fmt.Errorf("%s does not support %q", op, flag)
		}
		if option.takesValue {
			if !inline && i+1 < len(args) {
				i++
				value = args[i]
			}
			if value == "" || strings.HasPrefix(value, "-") {
				return fmt.Errorf("%s requires a value", flag)
			}
			if flag == "--tail" && !compose.ValidLogTail(value) {
				return errors.New("--tail requires a non-negative integer or all")
			}
		}
	}
	return nil
}

// withdrawBundlePorts requires a separate, unambiguous request to remove public listeners.
func withdrawBundlePorts(args []string) bool {
	return slices.Equal(args, []string{"deploy", "--publish", "none"}) || slices.Equal(args, []string{"deploy", "--publish=none"})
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

// appServices pins writes to the same snapshot used for release checks.
// Read-only commands only need the named service, even on a partial deployment.
func (d selectedDeployment) appServices(ctx context.Context, service string, write bool, release *deploymentRelease) ([]serviceStatus, error) {
	if write && d.mode != managedDeployment {
		return d.inspectBundle(ctx)
	}
	if write && release == nil {
		return nil, fmt.Errorf("no matching release on the host. Run %s", deploymentCommand(d.target, "deploy:status"))
	}
	query := append(serviceQuery(d.Project), "--no-trunc")
	if !write {
		query = append(query, "--filter", "label=com.docker.compose.service="+service)
	}
	output, err := d.docker(ctx, query...).Output()
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", service, err)
	}
	services, err := deploymentServices(strings.TrimSpace(string(output)), nil)
	if err == nil && write && len(release.Apps) > 0 {
		err = release.verifyServices(services)
	}
	return services, err
}

// execApp selects the live replica directly, without loading the next release's files or secrets.
// Writes check every managed service in the same snapshot, including on noninteractive calls.
func (d selectedDeployment) execApp(ctx context.Context, name string, args []string, release *deploymentRelease) (appExecution, error) {
	app := d.Apps[name]
	service := app.Service
	write := !appInspection(args) && (d.mode == managedDeployment || d.mode == portableDeployment)
	services, err := d.appServices(ctx, service, write, release)
	if err != nil {
		return appExecution{}, err
	}
	prefix := d.prefix
	if prefix != "" {
		prefix += " "
	}
	id, err := readyContainer(services, d.Project, service)
	if errors.Is(err, errNoRunningService) {
		return appExecution{}, fmt.Errorf("%w. Start the service with %sup %s", err, prefix, service)
	}
	if err != nil {
		return appExecution{}, fmt.Errorf("%w. Check %sps --all and %slogs %s", err, prefix, prefix, service)
	}
	execution := []string{"exec", "-i"}
	if term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())) {
		execution = append(execution, "-t")
	}
	// Scope examples to this App without changing the environment of ordinary commands.
	if appCommandHelp(args) {
		execution = append(execution, "--env", "FORJ_COMMAND_PREFIX="+deploymentAppPrefix(d.prefix, name))
	}
	run := appExecution{container: id}
	execution = append(execution, id)
	if write {
		run.token = rand.Text()
		// Generated images provide the receipt tools. Only an override can
		// replace that image or change the writer's filesystem permissions.
		if len(d.Files) > 1 {
			if err := run.checkReceipt(ctx, d.composeDeployment); err != nil {
				return appExecution{}, err
			}
		}
		execution = append(execution, "/bin/sh", "-c", appWriteScript, run.token, run.receiptPath())
	}
	execution = append(execution, app.Binary)
	run.client = d.docker(ctx, append(execution, args...)...)
	return run, nil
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
