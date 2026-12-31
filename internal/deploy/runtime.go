package deploy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"goforj.dev/internal/compose"
	"gopkg.in/yaml.v3"
)

const deployWarning = "This rebuilds services and may run migrations"

// operationWarning treats unfamiliar App commands as writes, including any
// application-defined flags that happen to look like dry-run options.
func (d composeDeployment) operationWarning(app string, argv []string) string {
	if app != "" {
		if appInspection(argv) {
			return ""
		}
		return fmt.Sprintf("This command can change data in %q", app)
	}
	switch argv[0] {
	case "down":
		return "This removes containers and networks. Named volumes are kept"
	case "deploy":
		return deployWarning
	case "up", "start", "restart":
		for _, migration := range d.Migrations {
			if !d.controlsRuntime(argv[0]) || slices.Contains(argv[1:], migration) {
				return fmt.Sprintf("Running %s can interrupt service and rerun migrations", argv[0])
			}
		}
	}
	if changesStack(argv[0]) {
		return fmt.Sprintf("Running %s can interrupt service", argv[0])
	}
	return ""
}

// runtime executes the operator's command against the verified release, even
// if another checkout shipped it. Only changes need the Project's host lock.
func (h *hostDeployment) runtime(ctx context.Context, d selectedDeployment, out io.Writer) (*exec.Cmd, error) {
	r := h.record.History.Active
	if r.Project == "" {
		if h.record.Pending == nil || (d.args[0] != "ps" && d.args[0] != "logs") {
			return nil, fmt.Errorf("no completed release on this host. %s", h.firstReleaseHint())
		}
		r = h.record.Pending.Release
	}
	binding, err := compose.ParseBinding([]byte(r.Binding))
	if err != nil {
		return nil, err
	}
	target := h.pinnedTarget()
	binding.Host, binding.Domain, binding.Ingress, binding.Publish = target.Host, target.Domain, target.Ingress, target.Publish
	d.composeDeployment = composeDeployment{Binding: binding, generated: true}
	app, argv, err := d.invocation()
	if err != nil {
		return nil, err
	}
	reason := d.operationWarning(app, argv)
	if err := approveOperation(h.name, h.project, h.label(), d.explicit, d.unattended, reason, d.changeHint()); err != nil {
		return nil, err
	}
	if reason != "" {
		return nil, h.mutate(ctx, d, app, argv, out)
	}
	if app != "" {
		run, err := d.execApp(ctx, app, argv, &r)
		return run.client, err
	}
	return d.inspectCommand(ctx, argv, h.record)
}

// inspectCommand gives Compose the service names needed by ps and logs filters
// without resolving build paths, private env files or the development Compose file.
func (d composeDeployment) inspectCommand(ctx context.Context, argv []string, record hostRecord) (*exec.Cmd, error) {
	documents := [][]byte{[]byte(record.History.Active.Manifest), record.Override}
	if p := record.Pending; p != nil {
		// A newly added service can fail before it appears in the active release.
		documents = append(documents, []byte(p.Release.Manifest), p.Override)
	}
	services := make(map[string]map[string]string)
	for _, body := range documents {
		var doc struct {
			Services map[string]yaml.Node `yaml:"services"`
		}
		if err := yaml.Unmarshal(body, &doc); err != nil {
			return nil, fmt.Errorf("read release services: %w", err)
		}
		for name := range doc.Services {
			services[name] = map[string]string{"image": "scratch"}
		}
	}
	body, err := yaml.Marshal(map[string]any{"services": services})
	if err != nil {
		return nil, err
	}
	d.savedManifest = string(body)
	base := []string{"compose", "--project-name", d.Project, "--env-file", os.DevNull, "--file", "-"}
	return d.docker(ctx, append(base, argv...)...), nil
}

// serviceControlManifest keeps start and restart from implicitly rerunning a
// completed migration. The App still waits for its database, and Compose can
// still resolve operator overrides or an explicitly named migration service.
func serviceControlManifest(manifest []byte, migrations []string) (string, error) {
	var doc struct {
		Services map[string]map[string]any
		Other    map[string]any `yaml:",inline"`
	}
	if err := yaml.Unmarshal(manifest, &doc); err != nil {
		return "", fmt.Errorf("read generated services: %w", err)
	}
	for _, name := range migrations {
		app, ok := strings.CutPrefix(name, "migrate_")
		service, migration := doc.Services[app], doc.Services[name]
		if !ok || service == nil || migration == nil {
			return "", fmt.Errorf("cannot identify the App and migration service for %q in the generated Compose file", name)
		}
		delete(service, "depends_on")
		if deps, ok := migration["depends_on"]; ok {
			service["depends_on"] = deps
		}
	}
	data, err := yaml.Marshal(doc)
	return string(data), err
}

// bindWorkspace resolves saved inputs in the private workspace that holds the
// host record. Reactivation and rollback must never read the caller's .env.
func (d *composeDeployment) bindWorkspace(r deploymentRelease) {
	dir := r.work.directory()
	for i, path := range d.Files {
		d.Files[i] = filepath.Join(dir, path)
	}
	d.EnvFile = filepath.Join(dir, ".env")
	d.savedManifest = r.Manifest
}

// mutate keeps the lock through Docker execution and rechecks after a prompt.
func (h *hostDeployment) mutate(ctx context.Context, d selectedDeployment, app string, argv []string, out io.Writer) (runErr error) {
	ctx, stop := deploymentSignals(ctx)
	defer stop()
	unlock, err := h.lock(ctx, lockRuntime)
	if err != nil {
		return err
	}
	defer func() { runErr = h.unlock(runErr, unlock) }()
	r := h.record.History.Active
	if app != "" {
		run, err := d.execApp(ctx, app, argv, &r)
		if err != nil {
			return err
		}
		return run.write(ctx, h.engine.args, out)
	}
	switch argv[0] {
	case "up", "start", "restart":
		if err := checkManagedMounts(h.record.Override); err != nil {
			return err
		}
	}
	if argv[0] == "up" {
		// Check ownership and the Compose build set first. A moved image tag
		// is repairable by up, so verify images separately before startup.
		r.artifactLabels = nil
	}
	if err := r.verifyLive(ctx, h.engine.args); err != nil {
		return err
	}
	if err := h.workingFiles(); err != nil {
		return err
	}
	defer func() { runErr = errors.Join(runErr, h.work.close()) }()
	r = h.record.History.Active
	if err := r.checkInputs(); err != nil {
		return err
	}
	d.bindWorkspace(r)
	if argv[0] == "up" {
		if d.Domain == "" {
			if err := checkPrivateRoute(ctx, h.engine.args, h.project, h.name); err != nil {
				return err
			}
		}
		if d.Publish == "" {
			if err := checkSavedPorts(ctx, h.engine.args, h.project, h.name); err != nil {
				return err
			}
		}
		if err := checkBundleVolumes(ctx, h.engine.args, h.project, h.work.dir, r.Manifest); err != nil {
			return err
		}
		if upRequestsBuild(argv[1:]) {
			if err := r.fetchBuilds(ctx); err != nil {
				return err
			}
		} else if err := r.repairImages(ctx, d.composeDeployment, out); err != nil {
			return err
		}
	}
	cmd, err := d.command(ctx, argv)
	if err != nil {
		return err
	}
	if argv[0] == "up" {
		fmt.Fprintln(os.Stderr, "Using the last deployed Compose file.")
	}
	return runComposeChange(ctx, cmd, out)
}

// upRequestsBuild follows Compose's last boolean flag so --build=false can
// never bypass the image check for a regular startup.
func upRequestsBuild(args []string) bool {
	build := false
	for _, arg := range args {
		if arg == "--build" {
			build = true
		} else if value, ok := strings.CutPrefix(arg, "--build="); ok {
			build, _ = strconv.ParseBool(value)
		}
	}
	return build
}

// errComposeExitUnconfirmed distinguishes a lost Docker client from an
// ordinary Compose failure that produced a definite result.
var errComposeExitUnconfirmed = errors.New("Docker Compose disconnected before confirming the change")

// runComposeChange protects the interval after Docker accepts a request and
// before its response reaches the CLI. An interrupted client cannot cancel a
// stop, restart or removal already in progress on the daemon.
func runComposeChange(ctx context.Context, cmd *exec.Cmd, out io.Writer) error {
	return composeChangeResult(ctx, cmd, runDeploymentCommand(cmd, out))
}

// composeChangeResult makes interrupted writes visible to the lock owner
// before any automatic recovery can race a pending Docker operation.
func composeChangeResult(ctx context.Context, cmd *exec.Cmd, err error) error {
	if err == nil || cmd.Process == nil || cmd.ProcessState != nil && cmd.ProcessState.Success() {
		return err
	}
	if cmd.ProcessState == nil || ctx.Err() != nil {
		return errors.Join(errComposeExitUnconfirmed, err)
	}
	// A shell can report the interrupt as a numeric status. SSH uses 255
	// when the transport ends without a remote result.
	switch cmd.ProcessState.ExitCode() {
	case -1, 130, 137, 143, 255:
		return errors.Join(errComposeExitUnconfirmed, err)
	default:
		return err
	}
}

// runDeploymentCommand preserves subprocess exit codes inside a critical section.
func runDeploymentCommand(cmd *exec.Cmd, out io.Writer) error {
	if cmd.Stdin == nil {
		cmd.Stdin = os.Stdin
	}
	cmd.Stdout = out
	err := cmd.Run()
	if exit, ok := err.(*exec.ExitError); ok {
		return ExitError{exit}
	}
	return err
}
