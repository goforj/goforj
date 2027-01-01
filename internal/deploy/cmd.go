package deploy

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"

	"goforj.dev/command"
	"goforj.dev/internal/provision"
)

// Cmd selects a Docker destination independently of the portable artifacts.
type Cmd struct {
	dockerContext     string
	Target            string
	EnvFile           string
	Publish           []string
	DryRun            bool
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
func (c *Cmd) Define(cmd *command.Command) {
	cmd.Name("deploy").Group("deploy").Summary("Deploy this Project with Docker Compose")
	cmd.Description(`Usage
  forj deploy                   Choose a host once, then ship changes
  forj deploy --dry-run         Preview Apps, routing and migrations
  forj use --help               Learn how to select a target

After deployment
  forj deploy:status            Check health, URLs and rollback
  forj deploy:settings          Save a private copy with --out DIR
  forj use production           Select this deployment for runtime commands
  forj use production --help    List service controls
  forj deploy:unroute           Remove managed HTTPS and keep the App running

Examples
  forj deploy --host deploy@server.example.com --domain shop.example.com
  forj deploy --publish 9000:7000/tcp --publish 9000:7000/udp
  forj use production about
  forj use production logs -f

New HTTPS hosts use GoForj Ingress. Existing hosts keep their managed proxy.
Use forj deploy:unroute to withdraw HTTPS. Pass --domain to restore it.
Repeat --publish for the full set of ports or use --publish none to close them.
Omit --publish to keep the host's saved mappings, including partial withdrawals.
Switching to --ingress loopback keeps a saved domain public.`)
	cmd.Flag(&c.Target).Help("Selected target or the only target in deploy.yaml")
	cmd.Flag(&c.EnvFile).Help("Supply production settings for this deployment, replacing the host copy")
	cmd.Flag(&c.DryRun).Help("Preview without builds, file changes or host access")
	cmd.Flag(&c.NoInteraction).Help("Skip prompts with --target, or --host for a new destination")
	cmd.Flag(&c.Host).Help("SSH destination [user@]host[:port]. Existing deployments still require confirmation")
	cmd.Flag(&c.Revision).Help("Require a clean checkout at this full Git commit ID")
	cmd.Flag(&c.Domain).Help("Serve the default App over HTTPS on ports 80 and 443")
	cmd.Flag(&c.Ingress).In("loopback", "external").Help("Bind HTTP to loopback (default) or use an external proxy")
	deploymentPublishFlag(cmd, &c.Publish)
	cmd.Flag(&c.Provision).Help("With --host, install Docker or a missing Compose plugin")
	cmd.Flag(&c.GrantDockerAccess).Help("With --provision, grant root-equivalent Docker access")
	cmd.Flag(&c.JSON).Help("Write JSON to stdout and progress to stderr")
	cmd.Flag(&c.Verbose).Help("Show Docker output and logs when readiness fails")
}

// Run keeps previews offline. The host supplies production settings and the
// previous release once the operator has confirmed the destination.
func (c *Cmd) Run(ctx context.Context) error {
	policy := existingTarget
	if c.Host != "" || c.Target == "" {
		policy = newTargetAllowed
	}
	d, err := resolveDestination(c.Target, policy)
	if err != nil {
		return err
	}
	return c.deployTo(ctx, d)
}

// deployTo keeps the verified destination and daemon pin through activation,
// including when a signed delivery updates a dedicated checkout.
func (c *Cmd) deployTo(ctx context.Context, d destination) (runErr error) {
	if err := verifyDeploymentRevision(ctx, c.Revision); err != nil {
		return err
	}
	requested := *c
	if err := d.configure(c); err != nil {
		return err
	}
	c.Target = d.name
	c.dockerContext = d.shared.Context
	var preview *deploymentPlan
	if c.DryRun || !d.configured {
		if err := d.resolveRouting(c, hostRecord{}); err != nil {
			return err
		}
		var err error
		preview, err = c.previewPlan(ctx)
		if err != nil {
			return err
		}
		preview.savedHost = d.configured
		preview.keepHTTPS = requested.Ingress == "loopback" && requested.Domain == "" && c.Domain != ""
		if err := preview.configureRouting(*c); err != nil {
			return err
		}
		if c.DryRun {
			requested.DryRun = false
			if d.configured {
				requested.Target = d.name
			}
			return preview.preview(os.Stdout, *c, requested.deployCommand(), requested.firstRun(d.configured))
		}
	}
	ctx, h, err := c.openForDeploy(ctx, d, requested, preview)
	if err != nil {
		return err
	}
	ctx, stop := deploymentSignals(ctx)
	defer stop()
	if err := h.resolveRouting(c, h.record); err != nil {
		return err
	}
	if err := c.reconcilePending(ctx, h); err != nil {
		return err
	}
	if err := h.sourceInputs(c.EnvFile); err != nil {
		return err
	}
	applied := false
	defer func() {
		runErr = errors.Join(runErr, h.work.close())
		if applied {
			runErr = afterActivation(runErr)
		}
	}()
	plan, err := c.prepareRelease(ctx, h)
	if err != nil {
		return err
	}
	if err := c.apply(ctx, plan, h); err != nil {
		return err
	}
	applied = true
	return c.report(ctx, plan, h)
}

// openForDeploy checks consent before touching a configured host and again
// when a new destination turns out to have a release. Only first deployments
// use the offline preview to offer the SSH and HTTPS prompts.
func (c *Cmd) openForDeploy(ctx context.Context, d destination, requested Cmd, preview *deploymentPlan) (context.Context, *hostDeployment, error) {
	guided := c.firstRun(d.configured) && deploymentTerminal()
	// An empty checkout must never turn the caller's ambient Docker settings
	// into permission to replace an existing deployment on that daemon.
	bootstrapContext := !d.configured && !guided && requested.Host == ""
	if bootstrapContext && (requested.NoInteraction || !deploymentTerminal()) {
		return ctx, nil, fmt.Errorf("choose a deployment destination before continuing. Run forj deploy interactively, pass --host USER@HOST, or set targets.%s.context in deploy.yaml and use --target %s --no-interaction", d.name, d.name)
	}
	unattended := requested.Target != "" && requested.NoInteraction
	confirmed := false
	if d.configured && !unattended {
		if err := requested.approveDeploy(d, d.label()); err != nil {
			return ctx, nil, err
		}
		confirmed = true
	}
	if err := checkDeploymentCompose(ctx); err != nil {
		return ctx, nil, err
	}
	ctx, err := d.transport(ctx)
	if err != nil {
		return ctx, nil, err
	}
	if guided {
		if err := c.askDestination(ctx, preview.projectName, preview.defaultHTTP(), os.Stdin, os.Stderr); err != nil {
			return ctx, nil, err
		}
		d.shared.Host = c.Host
	} else if bootstrapContext {
		if err := requested.approveDeploy(d, deploymentDockerChoice(ctx, "")); err != nil {
			return ctx, nil, err
		}
		confirmed = true
	}
	if c.Provision {
		// A selected target already has a daemon. Verify it before allowing
		// package changes, then recheck the connection after provisioning.
		if d.selected.Daemon != "" {
			if _, err := d.inspect(ctx); err != nil {
				return ctx, nil, err
			}
		}
		if err := provision.Deploy(ctx, c.Host, provision.Options{Grant: c.GrantDockerAccess, Verbose: c.Verbose}, os.Stderr); err != nil {
			return ctx, nil, err
		}
	}
	if !confirmed {
		c.reportDestination(ctx, d.configured, guided)
	}
	h, err := d.loadHost(ctx)
	if err != nil {
		return ctx, nil, err
	}
	// Choosing a host during setup does not authorize replacing an existing
	// release. A fresh clone may be missing its shared targets file.
	if !confirmed && !unattended && h.record.hasRelease() {
		if err := requested.approveDeploy(d, deploymentDockerChoice(ctx, c.Host)); err != nil {
			return ctx, nil, err
		}
	}
	return ctx, h, nil
}

// reconcilePending lets a confirmed retry finish the saved release even when
// the current source cannot build. An unfinished release leaves the lock before
// source preparation and is checked again by apply after compilation.
func (c Cmd) reconcilePending(ctx context.Context, h *hostDeployment) (runErr error) {
	if h.record.Pending == nil {
		return nil
	}
	releaseLock, err := c.lockRelease(ctx, h)
	if err != nil {
		return err
	}
	defer func() { runErr = h.unlock(runErr, releaseLock) }()
	return h.recoverPending(ctx)
}

// lockRelease rechecks the same revision and listener ownership under the
// host lock whether the caller is recovering an activation or starting one.
func (c Cmd) lockRelease(ctx context.Context, h *hostDeployment) (func() error, error) {
	unlock, err := h.lock(ctx, lockDeploy)
	if err != nil {
		return nil, err
	}
	if err := verifyDeploymentRevision(ctx, c.Revision); err != nil {
		return nil, h.unlock(err, unlock)
	}
	if len(c.Publish) == 0 {
		if err := checkSavedPorts(ctx, h.engine.args, h.project, h.name); err != nil {
			return nil, h.unlock(err, unlock)
		}
	}
	return unlock, nil
}

// prepareRelease removes the isolated build checkout before changing live services.
func (c Cmd) prepareRelease(ctx context.Context, h *hostDeployment) (_ *deploymentPlan, runErr error) {
	source, cleanup, err := c.buildSource(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { runErr = errors.Join(runErr, cleanup()) }()
	plan, err := planTargetInputs(source, h.name, h.work, "")
	if err != nil {
		return nil, err
	}
	if plan.Name != h.project {
		return nil, errors.New("Project name changed during deployment. Review .goforj.yml and retry")
	}
	if err := plan.configureRouting(c); err != nil {
		return nil, err
	}
	plan.reportChanges()
	if !plan.override {
		if err := plan.checkContainerNames(ctx, h.engine.args); err != nil {
			return nil, err
		}
		if err := checkPortConflicts(ctx, h.engine.args, plan.Name, slices.Sorted(maps.Keys(plan.Listeners))); err != nil {
			return nil, err
		}
	}
	if err := plan.build(ctx, h.engine.arch); err != nil {
		return nil, err
	}
	return plan, nil
}

// apply releases the host lock before optional port and certificate checks.
func (c Cmd) apply(ctx context.Context, plan *deploymentPlan, h *hostDeployment) (runErr error) {
	engine := h.engine
	stack := plan.deploymentStack
	releaseLock, err := c.lockRelease(ctx, h)
	if err != nil {
		return err
	}
	defer func() {
		applied := runErr == nil
		runErr = h.unlock(runErr, releaseLock)
		if applied {
			runErr = afterActivation(runErr)
		}
	}()
	if err := plan.checkExistingVolumes(ctx, engine.args); err != nil {
		return err
	}
	if err := h.recoverPending(ctx); err != nil {
		return err
	}
	history, err := h.record.forUpdate(ctx, engine, stack.Name, plan.apps)
	if err != nil {
		return err
	}
	if c.Domain != "" {
		deploymentProgress.Actionf("Preparing shared HTTPS for %s on ports 80 and 443", c.Domain)
	}
	if err := stack.prepareProxy(ctx, engine.args, engine.arch, history.Active.Domain); err != nil {
		return err
	}
	if pending, err := history.Active.pendingWithdrawal(ctx, engine.args, stack.Domain); err != nil {
		return err
	} else if pending {
		return fmt.Errorf("the proxy is still connected after withdrawing HTTPS for %s. Retry %s before replacing the App", history.Active.Domain, deploymentCommand(h.name, "deploy:unroute"))
	}
	if err := stack.stampBuilds(history.Active); err != nil {
		return err
	}
	if err := plan.render(); err != nil {
		return err
	}
	release, err := stack.release(engine.id)
	if err != nil {
		return err
	}
	if len(stack.Migrations) > 0 {
		deploymentProgress.Infof("Keep schema changes compatible with the running release. %s", migrationRollbackReason)
	}
	release.Revision = c.Revision
	if err := h.stage(ctx, pendingRelease{Release: release, WithdrawPorts: slices.Equal(c.Publish, []string{"none"})}); err != nil {
		return err
	}
	return c.activateStaged(ctx, stack, h, history)
}

// activateStaged records the destination before the first migration can fail.
// The host already owns the release, so ordinary inspection commands can find it.
func (c Cmd) activateStaged(ctx context.Context, stack *deploymentStack, h *hostDeployment, history deploymentHistory) error {
	if err := h.remember(ctx, c); err != nil {
		return fmt.Errorf("release staged but the target was not recorded. Check deploy.yaml before retrying: %w", err)
	}
	deploymentProgress.Actionf("Starting %s", stack.Name)
	if err := history.deploy(ctx, h.engine.args, stack, h.record.Pending.Release, c.Verbose, runOnHost(c.Host, c.Verbose)); err != nil {
		if h.configured && history.Active.Project == "" {
			if len(stack.Migrations) > 0 {
				return fmt.Errorf("%w\nInspect services with %s ps -a before retrying %s", err, runtimePrefix(h.name), deploymentCommand(h.name, "deploy"))
			}
			return fmt.Errorf("%w\n%s", err, h.firstReleaseHint())
		}
		return err
	}
	return h.finish(ctx)
}

// requireDeploymentProject keeps source commands out of unrelated directories.
func requireDeploymentProject() error {
	if _, err := os.Stat(".goforj.yml"); err != nil {
		if os.IsNotExist(err) {
			return errors.New("run this command from the GoForj Project root containing .goforj.yml")
		}
		return err
	}
	return nil
}
