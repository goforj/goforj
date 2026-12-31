package deploy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"goforj.dev/internal/compose"
	"goforj.dev/project"
	"gopkg.in/yaml.v3"
)

// handoffExclusion explains the same decision to the preview and the operator
// replacing a live App. An empty reason still requires a working route on the host.
func (s deploymentStack) handoffExclusion(override bool) string {
	switch {
	case s.Domain == "":
		return "there is no managed HTTPS domain"
	case override:
		return "a Compose override is active"
	case s.legacyProxy:
		return "the existing proxy cannot switch upstreams"
	case !slices.Equal(s.Roles[project.DefaultAppName].Roles, []string{"http"}):
		return "the default App must run only HTTP"
	case len(s.Migrations) == 0:
		return ""
	}
	// Only a single generated HTTP App has an unambiguous migration and promotion order.
	migration := "migrate_" + project.DefaultAppName
	if _, declared := s.Services[migration]; len(s.Apps) == 1 && declared && slices.Equal(s.Migrations, []string{migration}) {
		return ""
	}
	return "migrations require a single generated HTTP App"
}

// handoffWarning describes the interruption risk without predicting a duration.
func handoffWarning(reason string) string {
	return "No HTTPS handoff because " + reason + ". Replacing the App can interrupt requests."
}

// handoffIdentity keeps container creation and recovery scoped to the same Project.
func (s deploymentStack) handoffIdentity() (string, string) {
	return ingressAlias(s.Name, "-handoff"), "dev.goforj.handoff=" + s.Name
}

// httpPort returns the default App's internal listener, independent of host port mappings.
func (s deploymentStack) httpPort() string {
	return s.Services[project.DefaultAppName]["environment"].(map[string]string)["API_HTTP_PORT"]
}

// handoffRetryCommand preserves the operator's release choice when a handoff needs recovery.
func (s deploymentStack) handoffRetryCommand() string {
	if s.rollbackState != nil {
		return s.work.command("deploy:rollback")
	}
	return s.work.command("deploy")
}

// activateRouted keeps the public route independent of Compose's stop-before-start replacement.
func (s deploymentStack) activateRouted(ctx context.Context, args []string, previous, next deploymentRelease, verbose bool, activate func(images []handoffImage, prepared *exec.Cmd) error) error {
	regular := func() error {
		if err := next.checkInputs(); err != nil {
			return err
		}
		if err := activate(nil, nil); err != nil {
			return err
		}
		return s.proxyRoute(ctx, args, "publish")
	}
	if s.Domain == "" {
		return regular()
	}
	_, err := os.Stat(filepath.Join(s.work.directory(), "compose.override.yaml"))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if reason := s.handoffExclusion(err == nil); reason != "" {
		if previous.Domain != "" {
			deploymentProgress.Warnf("%s", handoffWarning(reason))
		}
		return regular()
	}
	upstream, err := s.activeUpstream(ctx, args)
	if err != nil {
		return err
	}
	if upstream == "" {
		if previous.Domain != "" {
			deploymentProgress.Warnf("%s", handoffWarning("the proxy has no active route for this domain"))
		}
		return regular()
	}
	name, label := s.handoffIdentity()
	port := s.httpPort()
	if strings.HasPrefix(upstream, name+":") && upstream != name+":"+port {
		return fmt.Errorf("HTTPS for %s still points to %s. Restore the previous HTTP port and retry %s before replacing the temporary App", s.Domain, upstream, s.handoffRetryCommand())
	}
	find := func() (string, error) {
		return proxyDocker(ctx, args, "ps", "-aq", "--no-trunc", "--filter", "name=^/"+name+"$", "--filter", "label="+label)
	}
	id, err := find()
	if err != nil {
		return err
	}
	if id != "" && upstream != name+":"+port {
		// A previous client can stop after switching back but before retiring its candidate.
		if err := s.drainHandoff(ctx, args, upstream); err != nil {
			return err
		}
		if err := retireHandoff(ctx, args, id); err != nil {
			return err
		}
		id = ""
	}
	if id == "" && previous.sameTarget(next) && previous.Manifest == next.Manifest {
		return regular()
	}
	var images []handoffImage
	var migrated *exec.Cmd
	if id == "" {
		if len(s.Migrations) > 0 || s.work != nil {
			resolve := compose.ResolveInputs
			if s.work != nil {
				resolve = compose.ReleaseInputs
			}
			s.handoffInputs, err = resolve([]byte(next.Manifest), filepath.Join(s.work.directory(), ".env"), len(args) > 0)
			if err != nil {
				return err
			}
		}
		// Route discovery can outlast a settings edit. Check the migration inputs against the original release.
		if err := next.checkInputs(); err != nil {
			return err
		}
		var tags []string
		images, tags = s.handoffImages(next)
		if len(tags) > 0 {
			defer removeHandoffTags(ctx, args, tags...)
		}
		if len(s.Migrations) > 0 {
			migrated, err = s.prepareMigratedHandoff(ctx, args, images, next.runtimeServices(), verbose)
			if err != nil {
				return err
			}
		}
		if err := s.startHandoff(ctx, args, images, next, verbose); err != nil {
			return err
		}
		id, err = find()
		if err != nil {
			return err
		}
		if !validDockerID(id) {
			return errors.New("expected one handoff container")
		}
		if err := waitHandoff(ctx, args, id, port); err != nil {
			if verbose {
				err = errors.Join(err, handoffLogs(ctx, args, id))
			} else if s.rollbackState == nil {
				err = fmt.Errorf("%w\nRetry with --verbose to see the temporary App's last 20 log lines", err)
			}
			return errors.Join(err, retireHandoff(ctx, args, id))
		}
		if err := next.checkInputs(); err != nil {
			return errors.Join(err, retireHandoff(ctx, args, id))
		}
		if _, err := proxyDocker(ctx, args, "exec", proxyContainer, "ingress", "register", "--project", s.Name, "--domain", s.Domain, "--upstream", name+":"+port); err != nil {
			return fmt.Errorf("switch HTTPS to %s, retry %s to reconcile the route: %w", name, s.handoffRetryCommand(), err)
		}
	} else if !validDockerID(id) {
		return errors.New("expected one handoff container")
	}
	return s.replaceBehindHandoff(ctx, args, id, name, func() error {
		if err := next.checkInputs(); err != nil {
			return err
		}
		// On an interrupted deployment the existing candidate may have different inputs.
		return activate(images, migrated)
	})
}

// handoffImage pairs a Compose service with its private build until the HTTP readiness check passes.
type handoffImage struct {
	service string
	tag     string
}

// reusesRollbackImages distinguishes a verified set of retained images from
// a rollback probe that built just the temporary HTTP image.
func (s deploymentStack) reusesRollbackImages() bool {
	return s.rollbackState != nil && len(s.rollbackState.images) > 0
}

// handoffImages isolates partial builds. The migration shares the HTTP image, and rollback
// owns the tag it already inspected. Only newly allocated tags need cleanup here.
func (s deploymentStack) handoffImages(next deploymentRelease) ([]handoffImage, []string) {
	if s.reusesRollbackImages() {
		return s.rollbackState.images, nil
	}
	var images []handoffImage
	var tags []string
	var app string
	if s.rollbackState != nil {
		app = s.rollbackState.image
	} else {
		app = newHandoffTag()
		tags = append(tags, app)
	}
	for _, service := range next.runtimeServices() {
		if service != project.DefaultAppName {
			tag := newHandoffTag()
			images = append(images, handoffImage{service, tag})
			tags = append(tags, tag)
		}
	}
	return append(images, handoffImage{project.DefaultAppName, app}), tags
}

// retainHandoffImages pins verified container image IDs because Compose tags can change independently of the live release.
func (r deploymentRelease) retainHandoffImages(ctx context.Context, args []string, images []handoffImage) ([]handoffImage, error) {
	if !validDockerID(r.ID) {
		return nil, errors.New("previous release has no verified build identity")
	}
	ids, err := proxyDocker(ctx, args, "ps", "-aq", "--no-trunc", "--filter", "label=com.docker.compose.project="+r.Project,
		"--filter", "label=com.docker.compose.oneoff=False")
	if err != nil || ids == "" {
		return nil, errors.Join(err, errors.New("previous release containers are unavailable"))
	}
	const format = `{"image":{{json .Image}},` +
		`"project":{{json (index .Config.Labels "com.docker.compose.project")}},` +
		`"service":{{json (index .Config.Labels "com.docker.compose.service")}},` +
		`"build":{{json (index .Config.Labels "dev.goforj.build")}},` +
		`"artifact":{{json (index .Config.Labels "` + artifactLabel + `")}},` +
		`"state":{{json .State.Status}},` +
		`"oneoff":{{json (index .Config.Labels "com.docker.compose.oneoff")}}}`
	query := append([]string{"inspect", "--type", "container", "--format", format, "--"}, strings.Fields(ids)...)
	raw, err := proxyDocker(ctx, args, query...)
	if err != nil {
		return nil, err
	}
	var services []serviceStatus
	byService := make(map[string]string)
	for line := range strings.Lines(raw) {
		var row struct{ Image, Project, Service, Build, Artifact, State, Oneoff string }
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return nil, err
		}
		digest, ok := strings.CutPrefix(row.Image, "sha256:")
		if row.Project != r.Project || row.Oneoff != "False" || !ok || !validDockerID(digest) ||
			byService[row.Service] != "" && byService[row.Service] != row.Image {
			return nil, errors.New("previous release container images are inconsistent")
		}
		byService[row.Service] = row.Image
		services = append(services, serviceStatus{Service: row.Service, State: row.State, build: row.Build, artifact: row.Artifact})
	}
	if id, state := r.identifyRelease(services); state != "" || id != r.ID {
		return nil, errors.New("previous release container identities do not match the saved release")
	}
	var previous []handoffImage
	for _, image := range images {
		if byService[image.service] == "" {
			removeHandoffImages(ctx, args, previous)
			return nil, fmt.Errorf("previous release has no verified image for %s", image.service)
		}
		saved := handoffImage{service: image.service, tag: "forj.local/recovery:" + rand.Text()}
		if _, err := proxyDocker(ctx, args, "image", "tag", byService[image.service], saved.tag); err != nil {
			removeHandoffImages(ctx, args, previous)
			return nil, fmt.Errorf("retain previous image for %s: %w", image.service, err)
		}
		previous = append(previous, saved)
	}
	return previous, nil
}

// restoreHandoffImages prefers verified original images and rebuilds checked saved inputs if image restoration fails.
func (r deploymentRelease) restoreHandoffImages(ctx context.Context, args []string, images []handoffImage, run releaseRunner) error {
	if len(images) == 0 {
		if err := r.fetchBuilds(ctx); err != nil {
			return err
		}
		return run(ctx, r, "deploy")
	}
	err := r.promoteHandoff(ctx, args, images)
	if err == nil {
		err = run(ctx, r, "up")
	}
	if err == nil || errors.Is(err, errComposeExitUnconfirmed) {
		return err
	}
	// Reuse the original recovery deadline and recheck inputs before a fallback build.
	fallback := r.checkInputs()
	if fallback == nil {
		fallback = r.fetchBuilds(ctx)
	}
	if fallback == nil {
		fallback = run(ctx, r, "deploy")
	}
	if fallback != nil {
		return errors.Join(err, fallback)
	}
	return nil
}

// needsHandoffRecovery keeps the replacement serving until a failed recovery
// or an unconfirmed Compose write can be reconciled with the Docker host.
func needsHandoffRecovery(err error) bool {
	return errors.Is(err, errRecoveryIncomplete) || errors.Is(err, errComposeExitUnconfirmed)
}

// finishHandoffRecovery preserves exact image references whenever recovery cannot complete safely.
func finishHandoffRecovery(ctx context.Context, args []string, images []handoffImage, activationErr error) error {
	if needsHandoffRecovery(activationErr) && len(images) > 0 {
		var refs []string
		for _, image := range images {
			refs = append(refs, image.service+"="+image.tag)
		}
		return errors.Join(activationErr, fmt.Errorf("retained previous images on the Docker host: %s", strings.Join(refs, ", ")))
	}
	removeHandoffImages(ctx, args, images)
	return activationErr
}

// removeHandoffImages releases retained image references after promotion or recovery finishes.
func removeHandoffImages(ctx context.Context, args []string, images []handoffImage) {
	var tags []string
	for _, image := range images {
		tags = append(tags, image.tag)
	}
	if len(tags) > 0 {
		removeHandoffTags(ctx, args, tags...)
	}
}

// promoteHandoff makes each checked image available to Compose without another build.
func (r deploymentRelease) promoteHandoff(ctx context.Context, args []string, images []handoffImage) error {
	var manifest releaseManifest
	if err := yaml.Unmarshal([]byte(r.Manifest), &manifest); err != nil {
		return fmt.Errorf("read release image names: %w", err)
	}
	for _, image := range images {
		destination := manifest.imageName(r.Project, image.service)
		if image.tag == destination {
			continue
		}
		if _, err := proxyDocker(ctx, args, "image", "tag", image.tag, destination); err != nil {
			return fmt.Errorf("promote image for %s: %w", image.service, err)
		}
	}
	return nil
}

// newHandoffTag separates the candidate from all operator and Compose image names.
func newHandoffTag() string {
	return "forj.local/handoff:" + rand.Text()
}

// removeHandoffTags releases the private names in one Docker call, even after a partial build.
func removeHandoffTags(ctx context.Context, args []string, tags ...string) {
	clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	// The completed migration container may still reference this private tag.
	_, _ = proxyDocker(clean, args, append([]string{"image", "rm", "--force", "--no-prune"}, tags...)...)
}

// replaceBehindHandoff keeps the candidate alive until both the replacement and route are confirmed.
func (s deploymentStack) replaceBehindHandoff(ctx context.Context, args []string, id, name string, activate func() error) error {
	if err := s.drainHandoff(ctx, args, name); err != nil {
		return err
	}
	activationErr := activate()
	if activationErr != nil {
		if needsHandoffRecovery(activationErr) {
			return fmt.Errorf("%w\nKept %s for HTTPS until recovery completes", activationErr, name)
		}
		// A failed activation may have restored the old release. A TCP listener alone is not readiness.
		ready, err := proxyDocker(ctx, args, "ps", "-q",
			"--filter", "label=com.docker.compose.project="+s.Name,
			"--filter", "label=com.docker.compose.service="+project.DefaultAppName,
			"--filter", "label=com.docker.compose.oneoff=False",
			"--filter", "health=healthy")
		if err != nil || len(strings.Fields(ready)) != 1 {
			return errors.Join(activationErr, err, fmt.Errorf("kept %s for HTTPS until a healthy service is available, retry %s", name, s.handoffRetryCommand()))
		}
	}
	if err := s.proxyRoute(ctx, args, "publish"); err != nil {
		return errors.Join(activationErr, fmt.Errorf("kept %s for HTTPS, retry %s: %w", name, s.handoffRetryCommand(), err))
	}
	if err := s.drainHandoff(ctx, args, webAlias(s.Name)); err != nil {
		return errors.Join(activationErr, err)
	}
	if s.rollbackState != nil {
		s.rollbackState.candidate = id
		return errors.Join(activationErr, stopHandoff(ctx, args, id))
	}
	return errors.Join(activationErr, retireHandoff(ctx, args, id))
}

// activeUpstream uses the host registry because fresh CI checkouts have no release history.
func (s deploymentStack) activeUpstream(ctx context.Context, args []string) (string, error) {
	route, err := projectRoute(ctx, args, s.Name)
	if err != nil || route.Domain != s.Domain {
		return "", err
	}
	return route.Upstream, nil
}

// handoffCommand prevents Compose run --build from replacing the service tag before readiness.
func (s deploymentStack) handoffCommand(ctx context.Context, args []string, images []handoffImage, options ...string) *exec.Cmd {
	base := []string{"compose", "-p", s.Name, "-f", "compose.yaml"}
	services := s.handoffInputs.Overrides
	if len(images) > 0 {
		services = make(map[string]map[string]any)
		useImage := func(service, tag string) {
			spec := map[string]any{"image": tag, "pull_policy": "never"}
			maps.Copy(spec, s.handoffInputs.Overrides[service])
			services[service] = spec
		}
		for _, image := range images {
			useImage(image.service, image.tag)
			if image.service == project.DefaultAppName {
				for _, service := range s.Migrations {
					useImage(service, image.tag)
				}
			}
		}
	}
	if len(services) > 0 {
		base = append(base, "-f", "-")
	}
	cmd := compose.Docker(ctx, args, append(base, options...)...)
	cmd.Dir = s.work.directory()
	if s.handoffInputs.Env != nil {
		cmd.Env = s.handoffInputs.Env
	} else if s.work != nil {
		cmd.Env = compose.ReleaseEnvironment(cmd.Env)
	}
	if len(services) > 0 {
		override, _ := json.Marshal(map[string]any{"services": services})
		cmd.Stdin = strings.NewReader(string(override))
	}
	return cmd
}

// prepareMigratedHandoff builds the candidate under a private tag, keeping the active App intact
// until both migration and readiness succeed. Promotion uses the normal service tag.
func (s deploymentStack) prepareMigratedHandoff(ctx context.Context, args []string, images []handoffImage, builds []string, verbose bool) (*exec.Cmd, error) {
	plan := compose.MigrationPlan{
		Inputs:        s.handoffInputs,
		BuildServices: builds,
		ShowLogs:      verbose,
		LogsCommand:   runtimePrefix(s.work.targetName()) + " logs",
		Compose:       func(options ...string) *exec.Cmd { return s.handoffCommand(ctx, args, images, options...) },
		Docker:        func(options ...string) *exec.Cmd { return compose.Docker(ctx, args, options...) },
		Run:           func(cmd *exec.Cmd) error { return activateDeployment(ctx, cmd, verbose) },
	}
	runtime, err := plan.Prepare(s.Migrations, slices.Sorted(maps.Keys(s.Services)))
	if err != nil {
		return nil, err
	}
	return s.handoffCommand(ctx, args, nil, runtime...), nil
}

// startHandoff builds independent images together before routing any requests to the candidate.
func (s deploymentStack) startHandoff(ctx context.Context, args []string, images []handoffImage, next deploymentRelease, verbose bool) error {
	deploymentProgress.Actionf("Checking replacement for %s before switching HTTPS", s.Domain)
	name, label := s.handoffIdentity()
	options := []string{"run"}
	if s.reusesRollbackImages() {
		options = append(options, "--pull", "never")
	} else if len(s.Migrations) == 0 && len(images) > 1 {
		build := []string{"build"}
		for _, image := range images {
			if s.rollbackState == nil || image.service != project.DefaultAppName {
				build = append(build, image.service)
			}
		}
		if err := activateDeployment(ctx, s.handoffCommand(ctx, args, images, build...), verbose); err != nil {
			return fmt.Errorf("build replacement services: %w", err)
		}
		if err := next.checkInputs(); err != nil {
			return err
		}
	} else if s.rollbackState == nil && len(s.Migrations) == 0 {
		options = append(options, "--build")
	}
	options = append(options, "--no-deps", "--detach", "--name", name, "--label", label)
	if s.rollbackState != nil {
		options = append(options, "--label", next.rollbackLabel())
	}
	options = append(options, project.DefaultAppName)
	cmd := s.handoffCommand(ctx, args, images, options...)
	return activateDeployment(ctx, cmd, verbose)
}

// handoffLogs captures startup diagnostics before removing the temporary container.
func handoffLogs(ctx context.Context, args []string, id string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := compose.Docker(ctx, args, "logs", "--tail", "20", id)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("read temporary App logs: %w", err)
	}
	return nil
}

// checkRollbackApp asks the saved binary which processes it starts before allowing a second instance.
func (s *deploymentStack) checkRollbackApp(ctx context.Context, args []string, image string, retained []handoffImage) bool {
	// The about report's "app" field is an operator-defined display name.
	// The generated service pins FORJ_APP to the process whose roles we need.
	env, _ := s.Services[project.DefaultAppName]["environment"].(map[string]string)
	if env["FORJ_APP"] != project.DefaultAppName {
		return false
	}
	options := []string{"--progress", "quiet", "run"}
	if len(retained) > 0 {
		options = append(options, "--pull", "never")
	} else {
		options = append(options, "--build")
	}
	options = append(options, "--rm", "--no-deps", "-T", project.DefaultAppName, "about", "--json")
	cmd := s.handoffCommand(ctx, args, []handoffImage{{project.DefaultAppName, image}}, options...)
	raw, err := cmd.Output()
	var report struct {
		Build struct{ Components []string }
	}
	if err != nil || json.Unmarshal(raw, &report) != nil || !slices.Contains(report.Build.Components, "http") {
		return false
	}
	for _, component := range report.Build.Components {
		switch component {
		case "http", "ui", "cache", "storage", "events", "mail", "lighthouse", "metrics", "observability", "grafana", "demo":
		default:
			return false
		}
	}
	s.rollbackState = &rollbackSwitch{image: image, images: retained}
	s.Roles[project.DefaultAppName] = deploymentAppReport{Roles: []string{"http"}}
	return true
}

// validDockerID requires the full hexadecimal ID before using an image or retiring a container.
func validDockerID(id string) bool {
	_, err := hex.DecodeString(id)
	return len(id) == 64 && err == nil
}

// retireHandoff uses the immutable container ID after ingress has moved off the temporary name.
func retireHandoff(ctx context.Context, args []string, id string) error {
	if err := stopHandoff(ctx, args, id); err != nil {
		return err
	}
	return removeStoppedHandoff(ctx, args, id)
}

// removeStoppedHandoff bounds cleanup separately once the old process has finished serving.
func removeStoppedHandoff(ctx context.Context, args []string, id string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	_, err := proxyDocker(ctx, args, "rm", id)
	return err
}

// stopHandoff preserves a rollback's identity until its promotion is recorded locally.
func stopHandoff(ctx context.Context, args []string, id string) error {
	if !validDockerID(id) {
		return errors.New("expected one handoff container")
	}
	ctx = context.WithoutCancel(ctx)
	timeout, err := handoffStopTimeout(ctx, args, id)
	if err != nil {
		return err
	}
	clean, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := compose.Docker(clean, args, "stop", id)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("stop temporary App: %w: %s", composeChangeResult(clean, cmd, err), strings.TrimSpace(string(output)))
	}
	return nil
}

// waitHandoff runs the App's readiness check before allowing ingress to reach the candidate.
func waitHandoff(ctx context.Context, args []string, id, port string) error {
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	for {
		_, err := proxyDocker(ctx, args, "exec", id, "/app", "health", "--url", "http://127.0.0.1:"+port, "--fail")
		if err == nil {
			return nil
		}
		state, inspectErr := proxyDocker(ctx, args, "inspect", "--format", `{{.State.Status}}{{if not .State.Running}} (exit code {{.State.ExitCode}}{{if .State.OOMKilled}}, out of memory{{end}}){{end}}`, id)
		if inspectErr != nil {
			return errors.Join(fmt.Errorf("replacement did not become ready: %w", err), inspectErr)
		}
		if state != "running" {
			return fmt.Errorf("temporary App %s before readiness. HTTPS still points to the previous service", state)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("replacement did not become ready: %w", err)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// drainHandoff reports where new traffic goes even when the command exits before cleanup.
func (s deploymentStack) drainHandoff(ctx context.Context, args []string, serving string) error {
	if err := s.drainIngress(ctx, args); err != nil {
		return fmt.Errorf("%w\nHTTPS for %s points to %s. Leave both containers in place and retry %s after active requests finish", err, s.Domain, serving, s.handoffRetryCommand())
	}
	return nil
}

// drainIngress lets active requests finish before the outgoing App stops.
// Native ingress tracks requests per domain and has no shell or NGINX workers.
func (s deploymentStack) drainIngress(ctx context.Context, args []string) error {
	ctx, cancel := context.WithTimeout(ctx, 38*time.Second)
	defer cancel()
	if s.nativeProxy {
		_, err := proxyDocker(ctx, args, "exec", proxyContainer, "ingress", "drain", "--domain", s.Domain)
		if err != nil {
			return fmt.Errorf("drain ingress for %s: %w", s.Domain, err)
		}
		return nil
	}
	_, err := proxyDocker(ctx, args, "exec", proxyContainer, "sh", "-ec", strings.TrimSpace(`
for i in $(seq 1 330); do
  workers=$(ps -o args)
  if ! echo "$workers" | grep -q '^nginx: worker process is shutting down'; then exit 0; fi
  sleep 0.1
done
exit 1`))
	if err != nil {
		return fmt.Errorf("wait for previous ingress workers: %w", err)
	}
	return nil
}
