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
	fileEnv       []string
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
	if len(args) > 0 {
		switch args[0] {
		case "__complete", "completion", "--version", "host:provision":
			return nil, nil
		}
	}
	path, prefix := "forj.deploy.yml", "forj"
	explicit := len(args) > 0 && (args[0] == "--env" || strings.HasPrefix(args[0], "--env="))
	if explicit {
		name := strings.TrimPrefix(args[0], "--env=")
		if args[0] == "--env" {
			if len(args) < 2 {
				return nil, errors.New("expected an environment after --env, for example forj --env production ps")
			}
			name = args[1]
			args = args[1:]
		}
		if !project.IsSafeAppName(name) {
			return nil, fmt.Errorf("invalid deployment environment %q", name)
		}
		path = filepath.Join("deploy", name+".yml")
		prefix += " --env " + name
		args = args[1:]
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if explicit {
			if _, statErr := os.Stat("forj.deploy.yml"); statErr == nil {
				return nil, fmt.Errorf("no deployment binding at %s. Run forj --help in this bundle without --env", path)
			}
			if path == filepath.Join("deploy", "production.yml") {
				return nil, fmt.Errorf("no production deployment in this checkout (%s). Preview with forj deploy --dry-run, then run forj deploy", path)
			}
			return nil, fmt.Errorf("no deployment binding at %s. Check the environment name or run forj --env production --help after deploying", path)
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

// Dispatch resolves explicit environments before any source or dotenv discovery.
func Dispatch(args []string, out io.Writer) (*exec.Cmd, bool, error) {
	deployment, err := selectDeployment(args)
	if err != nil {
		return nil, true, err
	}
	if deployment == nil {
		return nil, false, nil
	}
	args = deployment.args
	if operation, help := deploymentHelpRequest(args); help {
		return nil, true, deployment.help(out, deployment.prefix, operation)
	}
	if args[0] == "deploy" && slices.Contains(args[1:], "--dry-run") {
		return nil, true, errors.New("preview a deployment from the Project root with forj deploy --dry-run")
	}
	if changesStack(args[0]) && (deployment.saved || deployment.portable(deployment.prefix)) {
		return nil, true, deployment.runLocked(out)
	}
	if deployment.saved {
		release, err := verifyTarget(context.Background(), deployment.Binding, args[0])
		if err != nil {
			return nil, true, err
		}
		if release != nil {
			deployment.prepareInspection(*release)
		}
	}
	cmd, err := deployment.command(args, deployment.prefix)
	return cmd, true, err
}

// prepareInspection keeps ps, logs and App selection independent of the next bundle.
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
func (d selectedDeployment) runLocked(out io.Writer) error {
	ctx := context.Background()
	activate := func() error {
		cmd, err := d.command(d.args, d.prefix)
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
		return operateSaved(ctx, d.Binding, d.args[0], func(manifest string) error {
			d.savedManifest = manifest
			if d.args[0] == "deploy" {
				fmt.Fprintln(os.Stderr, "Rebuilding the saved bundle. To ship source changes, run forj deploy from the Project root.")
			}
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
	d.withdrawPorts = slices.Equal(d.args, []string{"deploy", "--publish", "none"}) || slices.Equal(d.args, []string{"deploy", "--publish=none"})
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
func (d composeDeployment) docker(args ...string) *exec.Cmd {
	var target []string
	if d.Host != "" {
		target = []string{"--host", "ssh://" + d.Host}
	}
	cmd := compose.Docker(context.Background(), target, args...)
	if d.savedManifest != "" && args[0] == "compose" {
		// Each Compose invocation reads its own --file -. Keep docker exec
		// connected to the caller's stdin for interactive App commands.
		cmd.Stdin = strings.NewReader(d.savedManifest)
	}
	if d.fileEnv != nil {
		cmd.Env = d.fileEnv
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

// command separates stack operations from application arguments before selecting a replica.
func (d composeDeployment) command(args []string, prefix string) (*exec.Cmd, error) {
	args = d.normalizeAppHelp(args)
	appOnly := len(args) > 0 && args[0] == "--"
	if appOnly {
		args = args[1:]
		if len(args) == 0 {
			return nil, fmt.Errorf("expected an App name after --. Try %s -- APP --help", prefix)
		}
		if _, ok := d.Apps[args[0]]; !ok {
			return nil, fmt.Errorf("unknown deployment App %q after --", args[0])
		}
	}
	base := []string{"compose", "--project-name", d.Project}
	if d.EnvFile == "" {
		d.EnvFile = os.DevNull
	}
	base = append(base, "--env-file", d.EnvFile)
	files := d.Files
	if d.savedManifest != "" {
		// Compose resolves relative build and env paths from the bundle, even with -f -.
		base = append(base, "--project-directory", filepath.Dir(files[0]), "--file", "-")
		files = files[1:]
		env, err := compose.ManifestEnvironment([]byte(d.savedManifest), d.EnvFile, d.Host != "")
		if err != nil {
			return nil, err
		}
		d.fileEnv = env
	} else if d.generated && len(d.Migrations) > 0 {
		env, err := compose.FileEnvironment(files[0], d.EnvFile, d.Host != "")
		if err != nil {
			return nil, err
		}
		d.fileEnv = env
	}
	for _, file := range files {
		base = append(base, "--file", file)
	}
	if !appOnly && isDeploymentOperation(args[0]) {
		cmd, err := d.lifecycle(base, args)
		if err == nil && d.savedManifest != "" && (args[0] == "up" || args[0] == "deploy") {
			fmt.Fprintln(os.Stderr, "Using the last deployed Compose file. To ship changes, run forj deploy from the Project root.")
		}
		return cmd, err
	}

	name := project.DefaultAppName
	if _, ok := d.Apps[args[0]]; ok {
		name, args = args[0], args[1:]
	}
	app, ok := d.Apps[name]
	if !ok {
		return nil, fmt.Errorf("deployment has no default App. Specify an App name, for example %s", deploymentAbout(prefix, d.Apps))
	}
	if len(args) == 0 {
		return nil, fmt.Errorf("expected a command for App %q. Try %s --help", name, deploymentAppPrefix(prefix, name))
	}
	return d.execApp(base, app.Service, app.Binary, args, prefix)
}

// lifecycle keeps project selection and volume ownership under the deployment's control.
func (d composeDeployment) lifecycle(base, args []string) (*exec.Cmd, error) {
	for _, arg := range args[1:] {
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		flag, _, _ := strings.Cut(arg, "=")
		switch flag {
		case "--build", "--pull", "--scale", "--wait-timeout", "--tail", "--since", "--follow", "-f", "-q", "--quiet", "--all", "-a", "--format", "--help":
		default:
			return nil, fmt.Errorf("unsupported deployment option %q", flag)
		}
		if flag == "-f" && args[0] != "logs" {
			return nil, errors.New("-f is only supported for following logs")
		}
	}
	migrate := args[0] == "deploy" && len(d.Migrations) > 0 && !slices.Contains(args, "--help")
	if migrate {
		if len(args) > 1 && !slices.Equal(args[1:], []string{"--build"}) {
			return nil, errors.New("run forj deploy without service filters or options to migrate the whole deployment")
		}
	}
	if migrate || d.withdrawPorts && len(d.Files) > 1 {
		services, err := d.docker(append(base, "config", "--services")...).Output()
		if err != nil {
			return nil, fmt.Errorf("inspect deployment services: %w", err)
		}
		enabled := strings.Fields(string(services))
		if d.withdrawPorts && slices.Contains(enabled, "forj-ports") {
			return nil, errors.New("remove the forj-ports service from compose.override.yaml before withdrawing ports")
		}
		if migrate {
			return d.migrateBeforeReplace(base, enabled)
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
	return d.docker(append(base, args...)...), nil
}

// migrateBeforeReplace uses the same migration order for a portable bundle and a routed update.
func (d composeDeployment) migrateBeforeReplace(base, enabled []string) (*exec.Cmd, error) {
	plan := compose.MigrationPlan{
		Compose: func(args ...string) *exec.Cmd { return d.docker(append(base, args...)...) },
		Docker:  d.docker,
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

// errNoRunningService distinguishes an empty Compose listing from a replica still starting.
var errNoRunningService = errors.New("no running container")

// execApp forwards App arguments as argv and keeps redirected output free of terminal escapes.
func (d composeDeployment) execApp(base []string, service, binary string, args []string, prefix string) (*exec.Cmd, error) {
	list := d.docker(append(base, "ps", "--format", "json", "--no-trunc", service)...)
	output, err := list.Output()
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", service, err)
	}
	id, err := readyContainer(output, d.Project, service)
	if errors.Is(err, errNoRunningService) {
		return nil, fmt.Errorf("%w. Start the service with %s up %s", err, prefix, service)
	}
	if err != nil {
		return nil, fmt.Errorf("%w. Check %s ps --all and %s logs %s", err, prefix, prefix, service)
	}
	execution := []string{"exec", "-i"}
	if term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())) {
		execution = append(execution, "-t")
	}
	execution = append(execution, id, binary)
	return d.docker(append(execution, args...)...), nil
}

// readyContainer pins a single running replica by ID so a concurrent replacement
// cannot redirect a command or cause a retry after an uncertain result.
func readyContainer(output []byte, projectName, service string) (string, error) {
	rows, err := compose.Containers(output)
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", fmt.Errorf("%w for %s/%s", errNoRunningService, projectName, service)
	}
	for _, container := range rows {
		if container.Project == projectName && container.Service == service && container.State == "running" &&
			(container.Health == "" || container.Health == "healthy") && container.ID != "" {
			return container.ID, nil
		}
	}
	return "", fmt.Errorf("no ready container for %s/%s", projectName, service)
}
