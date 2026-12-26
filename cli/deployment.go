package cli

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
	"goforj.dev/internal/forj"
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

// deploymentCommand resolves explicit environments before any source or dotenv discovery.
func deploymentCommand(args []string, out io.Writer) (*exec.Cmd, bool, error) {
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
	if deployment.saved {
		deployment.savedManifest, err = forj.VerifyDeploymentTarget(context.Background(), deployment.Binding, args[0])
		if err != nil {
			return nil, true, err
		}
	} else if deployment.portable(deployment.prefix) && (args[0] == "deploy" || args[0] == "up") {
		cmd, err := deployment.startBundle(out)
		return cmd, true, err
	}
	cmd, err := deployment.command(args, deployment.prefix)
	return cmd, true, err
}

// portable limits host-side port management to a generated, local bundle.
func (d composeDeployment) portable(prefix string) bool {
	return prefix == "forj" && d.generated && d.Host == "" && d.Files[0] == "compose.yaml"
}

// startBundle requires an explicit choice before a transferred bundle can withdraw existing ports.
func (d selectedDeployment) startBundle(out io.Writer) (*exec.Cmd, error) {
	withdraw := slices.Equal(d.args, []string{"deploy", "--publish", "none"}) || slices.Equal(d.args, []string{"deploy", "--publish=none"})
	ctx := context.Background()
	if err := forj.CheckBundlePorts(ctx, d.Project, d.Files[0], withdraw); err != nil {
		return nil, err
	}
	if !withdraw {
		return d.command(d.args, d.prefix)
	}
	d.withdrawPorts = true
	err := forj.DeployWithoutPorts(ctx, d.Project, func() error {
		cmd, err := d.command(d.args[:1], d.prefix)
		if err != nil {
			return err
		}
		cmd.Stdin, cmd.Stdout = os.Stdin, out
		return cmd.Run()
	})
	if err == nil {
		fmt.Fprintf(out, "Removed the previous TCP and UDP mappings for %s.\n", d.Project)
	}
	return nil, err
}

// docker uses the active Docker context unless the deployment selects an SSH host.
// Ambient Compose profiles from development must never activate extra services.
func (d composeDeployment) docker(args ...string) *exec.Cmd {
	var target []string
	if d.Host != "" {
		target = []string{"--host", "ssh://" + d.Host}
	}
	cmd := compose.Docker(context.Background(), target, args...)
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
		d.fileEnv = compose.ManifestEnvironment([]byte(d.savedManifest), d.Host != "")
	} else if d.generated && len(d.Migrations) > 0 {
		env, err := compose.FileEnvironment(files[0], d.Host != "")
		if err != nil {
			return nil, err
		}
		d.fileEnv = env
	}
	for _, file := range files {
		base = append(base, "--file", file)
	}
	if isDeploymentOperation(args[0]) {
		cmd, err := d.lifecycle(base, args)
		if err == nil && d.savedManifest != "" {
			fmt.Fprintln(os.Stderr, "Using the last deployed Compose file to keep routing intact. To apply changes, run forj deploy from the Project root.")
			cmd.Stdin = strings.NewReader(d.savedManifest)
		}
		return cmd, err
	}

	name := project.DefaultAppName
	if _, ok := d.Apps[args[0]]; ok {
		name, args = args[0], args[1:]
	}
	app, ok := d.Apps[name]
	if !ok {
		return nil, errors.New("deployment has no default App, specify an App name")
	}
	if len(args) == 0 {
		return nil, fmt.Errorf("expected a command for App %q. Try %s %s --help", name, prefix, name)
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

// migrateBeforeReplace keeps healthy containers serving until the candidate migrations succeed.
// Compose can otherwise replace the App before it checks service_completed_successfully.
func (d composeDeployment) migrateBeforeReplace(base, enabled []string) (*exec.Cmd, error) {
	for _, migration := range d.Migrations {
		if strings.HasPrefix(migration, "-") || !slices.Contains(enabled, migration) {
			return nil, fmt.Errorf("migration service %q is unavailable", migration)
		}
	}
	var runtime []string
	for _, name := range enabled {
		if !slices.Contains(d.Migrations, name) {
			runtime = append(runtime, name)
		}
	}
	if len(runtime) == 0 {
		return nil, errors.New("no runtime services selected")
	}
	run := func(args ...string) error {
		cmd := d.docker(append(base, args...)...)
		cmd.Stdout = os.Stderr
		return cmd.Run()
	}
	if err := run("build"); err != nil {
		return nil, fmt.Errorf("build release: %w", err)
	}
	for _, migration := range d.Migrations {
		// Compose start needs the completed service container after a stop.
		if err := run("up", "--detach", "--no-build", "--force-recreate", migration); err != nil {
			return nil, fmt.Errorf("start migration %s: %w", migration, err)
		}
		id, err := d.docker(append(base, "ps", "--all", "--quiet", migration)...).Output()
		if err != nil || len(strings.Fields(string(id))) != 1 {
			return nil, fmt.Errorf("expected one container for migration %s", migration)
		}
		status, err := d.docker("wait", strings.TrimSpace(string(id))).Output()
		if err != nil {
			return nil, fmt.Errorf("wait for migration %s: %w", migration, err)
		}
		if code := strings.TrimSpace(string(status)); code != "0" {
			_ = run("logs", "--tail", "30", migration)
			return nil, fmt.Errorf("migration %s failed before App replacement: exit status %s", migration, code)
		}
	}
	// Explicit service selection prevents Compose from scheduling a second migration.
	args := append(base, "up", "--detach", "--wait", "--no-build", "--no-deps")
	return d.docker(append(args, runtime...)...), nil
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
		return nil, fmt.Errorf("%w. Start the stack with %s up", err, prefix)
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
