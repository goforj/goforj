package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"goforj.dev/internal/provision"
	"goforj.dev/project"
	"golang.org/x/term"
	"gopkg.in/yaml.v3"
)

// composeDeployment binds commands to a specific Compose project, even in a
// release directory with neither Go source nor locally built binaries.
type composeDeployment struct {
	Migrations []string
	Project    string
	Files      []string
	EnvFile    string `yaml:"env_file"`
	Host       string
	Domain     string
	Ingress    string
	Apps       map[string]struct {
		Service string
		Binary  string
	}
}

// deploymentCommand resolves explicit environments before any source or dotenv discovery.
func deploymentCommand(args []string) (*exec.Cmd, error) {
	if len(args) == 0 {
		return nil, nil
	}
	switch args[0] {
	case "__complete", "completion", "--version", "host:provision":
		return nil, nil
	}
	path := "forj.deploy.yml"
	explicit := args[0] == "--env" || strings.HasPrefix(args[0], "--env=")
	if explicit {
		name := strings.TrimPrefix(args[0], "--env=")
		if args[0] == "--env" {
			if len(args) < 2 {
				return nil, errors.New("expected an environment after --env")
			}
			name = args[1]
			args = args[1:]
		}
		if !project.IsSafeAppName(name) {
			return nil, fmt.Errorf("invalid deployment environment %q", name)
		}
		path = filepath.Join("deploy", name+".yml")
		args = args[1:]
	}
	data, err := os.ReadFile(path)
	if !explicit && errors.Is(err, os.ErrNotExist) {
		// A dangling deployment binding must never fall back to local execution.
		if _, statErr := os.Lstat(path); errors.Is(statErr, os.ErrNotExist) {
			return nil, nil
		}
	}
	if err != nil {
		return nil, err
	}
	var deployment composeDeployment
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&deployment); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("%s: expected one deployment document", path)
	}
	return deployment.command(args)
}

// docker uses the active Docker context unless the deployment selects an SSH host.
// Ambient Compose profiles from development must never activate extra services.
func (d composeDeployment) docker(args ...string) *exec.Cmd {
	if d.Host != "" {
		args = append([]string{"--host", "ssh://" + d.Host}, args...)
	}
	cmd := exec.Command("docker", args...)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "COMPOSE_") || (d.Host != "" && (key == "DOCKER_HOST" || key == "DOCKER_CONTEXT")) {
			continue
		}
		cmd.Env = append(cmd.Env, entry)
	}
	cmd.Stderr = os.Stderr
	return cmd
}

// command separates stack operations from application arguments before selecting a replica.
func (d composeDeployment) command(args []string) (*exec.Cmd, error) {
	if !project.IsSafeAppName(d.Project) || len(d.Files) == 0 || len(d.Apps) == 0 {
		return nil, errors.New("deployment requires a lowercase project name, files and apps")
	}
	if d.Host != "" {
		if _, err := provision.SSHArgs(d.Host); err != nil {
			return nil, err
		}
	}
	for name, app := range d.Apps {
		if !project.IsSafeAppName(name) || app.Service == "" || strings.HasPrefix(app.Service, "-") || !strings.HasPrefix(app.Binary, "/") {
			return nil, fmt.Errorf("deployment needs a service and absolute binary path for App %q", name)
		}
	}
	if len(args) == 0 {
		return nil, errors.New("expected up, deploy, ps, logs, restart, stop, start, down or an App command")
	}
	base := []string{"compose", "--project-name", d.Project}
	if d.EnvFile == "" {
		d.EnvFile = os.DevNull
	}
	base = append(base, "--env-file", d.EnvFile)
	for _, file := range d.Files {
		if file == "" || file == "-" {
			return nil, errors.New("expected a Compose file path")
		}
		base = append(base, "--file", file)
	}
	switch args[0] {
	case "up", "deploy", "ps", "logs", "restart", "stop", "start", "down":
		return d.lifecycle(base, args)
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
		return nil, fmt.Errorf("expected command for App %q", name)
	}
	return d.execApp(base, app.Service, app.Binary, args)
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
	if args[0] == "deploy" && len(d.Migrations) > 0 && !slices.Contains(args, "--help") {
		if len(args) > 1 && !slices.Equal(args[1:], []string{"--build"}) {
			return nil, errors.New("run forj deploy without service filters or options to migrate the whole deployment")
		}
		return d.migrateBeforeReplace(base)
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
func (d composeDeployment) migrateBeforeReplace(base []string) (*exec.Cmd, error) {
	services, err := d.docker(append(base, "config", "--services")...).Output()
	if err != nil {
		return nil, fmt.Errorf("inspect deployment services: %w", err)
	}
	enabled := strings.Fields(string(services))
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

// execApp forwards App arguments as argv and keeps redirected output free of terminal escapes.
func (d composeDeployment) execApp(base []string, service, binary string, args []string) (*exec.Cmd, error) {
	list := d.docker(append(base, "ps", "--format", "json", "--no-trunc", service)...)
	output, err := list.Output()
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", service, err)
	}
	id, err := readyContainer(output, d.Project, service)
	if err != nil {
		return nil, err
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
	decoder := json.NewDecoder(bytes.NewReader(output))
	if bytes.HasPrefix(bytes.TrimSpace(output), []byte("[")) {
		if _, err := decoder.Token(); err != nil {
			return "", err
		}
	}
	for decoder.More() {
		var container struct {
			ID, Project, Service, State, Health string
		}
		if err := decoder.Decode(&container); err != nil {
			return "", err
		}
		if container.Project == projectName && container.Service == service && container.State == "running" &&
			(container.Health == "" || container.Health == "healthy") && container.ID != "" {
			return container.ID, nil
		}
	}
	return "", fmt.Errorf("no ready container for %s/%s", projectName, service)
}
