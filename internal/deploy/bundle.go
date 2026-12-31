package deploy

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"goforj.dev/internal/deploy/hoststate"
)

// bundleConfirmation requires scripts to name the Compose project they intend
// to change. Portable bundles have no named target or saved user selection.
func (d *selectedDeployment) bundleConfirmation() error {
	if d.mode != portableDeployment || len(d.args) == 0 {
		return nil
	}
	flag, name, inline := strings.Cut(d.args[0], "=")
	if flag != "--confirm" {
		return nil
	}
	args := d.args[1:]
	if !inline && len(args) > 0 {
		name, args = args[0], args[1:]
	}
	if name != d.Project {
		return fmt.Errorf("this bundle is for %s. Use forj --confirm %s COMMAND", d.Project, d.Project)
	}
	d.explicit, d.unattended, d.args = true, true, args
	return nil
}

// controllerActivation limits inherited approval and locking to the exact
// child commands the source controller uses for promotion and recovery.
func (d selectedDeployment) controllerActivation() bool {
	return len(d.args) == 1 && (d.args[0] == "deploy" || d.args[0] == "up") &&
		os.Getenv(deploymentParent) == strconv.Itoa(os.Getppid())
}

// runBundle keeps every independent writer behind the same ownership check.
// The managed controller already holds the lock until its own child exits.
func (d selectedDeployment) runBundle(ctx context.Context, app string, argv []string, out io.Writer) (runErr error) {
	controller := d.controllerActivation()
	if !controller {
		fmt.Fprintf(os.Stderr, "[bundle] %s · %s\n", d.Project, deploymentDockerChoice(ctx, d.Host))
		if err := confirmChange(d.Project, d.operationWarning(app, argv), d.changeHint(), d.explicit, d.unattended); err != nil {
			return err
		}
	}
	ctx, stop := deploymentSignals(ctx)
	defer stop()
	if controller {
		return d.activateBundle(ctx, out)
	}
	unlock, err := lockDeploymentHost(ctx, nil, d.Project, lockBundle)
	if err != nil {
		return err
	}
	defer func() { runErr = unlockDeployment(d.Project, runErr, unlock) }()

	managed, err := (hoststate.Store{Project: d.Project}).Exists(ctx)
	if err != nil {
		return fmt.Errorf("check managed deployment state: %w", err)
	}
	if managed {
		return fmt.Errorf("%s has managed deployment state on this host. Run forj use from its source Project to choose the target", d.Project)
	}
	if app != "" {
		run, err := d.execApp(ctx, app, argv, nil)
		if err != nil {
			return err
		}
		return run.write(ctx, nil, out)
	}
	if d.args[0] != "deploy" && d.args[0] != "up" {
		if _, err := d.inspectBundle(ctx); err != nil {
			return err
		}
		return d.activateBundle(ctx, out)
	}
	d.withdrawPorts = withdrawBundlePorts(d.args)
	if d.withdrawPorts {
		d.args = d.args[:1]
	}
	err = d.startBundle(ctx, out)
	if err == nil && d.withdrawPorts {
		fmt.Fprintf(out, "Removed the previous TCP and UDP mappings for %s.\n", d.Project)
	}
	return err
}

// startBundle checks ports, service ownership and settings under the Project lock.
func (d selectedDeployment) startBundle(ctx context.Context, out io.Writer) error {
	raw, err := os.ReadFile(d.Files[0])
	if err != nil {
		return err
	}
	if err := checkBundlePorts(ctx, d.Project, raw, d.withdrawPorts); err != nil {
		return err
	}
	if err := checkPrivateRoute(ctx, nil, d.Project, ""); err != nil {
		return err
	}
	services, err := inspectForMutation(ctx, nil, d.Binding)
	if err != nil {
		return err
	}
	var planned []string
	for _, app := range d.Apps {
		planned = append(planned, app.Service)
	}
	if err := checkRetiredApps(services, planned, nil); err != nil {
		return err
	}
	if d.args[0] == "up" {
		// Only deploy deliberately replaces a different release and runs migrations.
		if err := checkServiceBuilds(raw, services); err != nil {
			return err
		}
	}
	if d.EnvFile != "" {
		if err := checkBundleVolumes(ctx, nil, d.Project, ".", string(raw)); err != nil {
			return err
		}
	}
	if err := d.activateBundle(ctx, out); err != nil || !d.withdrawPorts {
		return err
	}
	if err := removePortProxy(ctx, nil, d.Project); err != nil {
		return fmt.Errorf("check the published ports and retry forj deploy --publish none: %w", err)
	}
	return nil
}

// activateBundle keeps Compose attached until the controller can release the lock.
func (d selectedDeployment) activateBundle(ctx context.Context, out io.Writer) error {
	cmd, err := d.command(ctx, d.args)
	if err != nil {
		return err
	}
	return runComposeChange(ctx, cmd, out)
}
