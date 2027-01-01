package deploy

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
	"goforj.dev/internal/deploy/targets"
)

// captureUseOutput isolates the process streams while checking operator feedback.
func captureUseOutput(t *testing.T, run func() error) (string, string, error) {
	t.Helper()
	stdout, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	defer stdout.Close()
	stderr, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer stderr.Close()
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = stdout, stderr
	defer func() { os.Stdout, os.Stderr = oldOut, oldErr }()
	runErr := run()
	read := func(file *os.File) string {
		t.Helper()
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(file)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	return read(stdout), read(stderr), runErr
}

// requireUseSelection checks the exact private pin observed by a later invocation.
func requireUseSelection(t *testing.T, want targets.Selection) {
	t.Helper()
	got, err := targets.Active()
	if err != nil || got != want {
		t.Fatalf("selection = %+v, %v; want %+v", got, err, want)
	}
}

// TestUsePersistsVerifiedContext checks selection, visible routing and user isolation.
func TestUsePersistsVerifiedContext(t *testing.T) {
	fakeHost(t, "")
	shared, err := os.ReadFile("deploy.yaml")
	if err != nil {
		t.Fatal(err)
	}
	stdout, _, err := captureUseOutput(t, func() error { return (&UseCmd{Target: "production"}).Run(t.Context()) })
	if err != nil || !strings.Contains(stdout, `production · Docker context "fixture"`) {
		t.Fatalf("select: %q, %v", stdout, err)
	}
	want := targets.Selection{Name: "production", Project: "shop-production", Context: "fixture", Daemon: "prod"}
	requireUseSelection(t, want)
	t.Setenv("DOCKER_CONTEXT", "development")
	t.Setenv("DOCKER_HOST", "unix:///development.sock")
	_, stderr, err := captureUseOutput(t, func() error {
		cmd, handled, err := Dispatch([]string{"ps"}, io.Discard)
		if err != nil || !handled || cmd == nil {
			t.Fatalf("persistent inspection: %v, %v, %v", cmd, handled, err)
		}
		if !reflect.DeepEqual(cmd.Args[1:3], []string{"--context", "fixture"}) || !strings.Contains(strings.Join(cmd.Args, " "), "--project-name shop-production") {
			t.Fatalf("inspection lost selected destination: %q", cmd.Args)
		}
		return nil
	})
	if err != nil || !strings.Contains(stderr, `[production] shop · Docker context "fixture"`) {
		t.Fatalf("inspection banner: %q, %v", stderr, err)
	}
	got, err := os.ReadFile("deploy.yaml")
	if err != nil || !bytes.Equal(got, shared) {
		t.Fatalf("personal selection changed shared configuration: %q, %v", got, err)
	}
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	requireUseSelection(t, targets.Selection{})
	if cmd, handled, err := Dispatch([]string{"ps"}, io.Discard); cmd != nil || handled || err != nil {
		t.Fatalf("another user inherited selection: %v, %v, %v", cmd, handled, err)
	}
}

// TestUseListsTargetsOffline keeps selection discovery available with an unreachable daemon.
func TestUseListsTargetsOffline(t *testing.T) {
	fakeHost(t, "")
	t.Setenv("PATH", t.TempDir())
	var first bytes.Buffer
	if err := listTargets(&first); err != nil || !strings.Contains(first.String(), "forj use NAME ps") {
		t.Fatalf("no one-off example for a new checkout: %q, %v", first.String(), err)
	}
	if err := targets.Select(targets.Selection{Name: "production", Project: "shop-production", Context: "fixture", Daemon: "prod"}); err != nil {
		t.Fatal(err)
	}
	stdout, _, err := captureUseOutput(t, func() error { return (&UseCmd{}).Run(t.Context()) })
	if err != nil || !strings.Contains(stdout, "* production") || !strings.Contains(stdout, `Docker context "fixture"`) || !strings.Contains(stdout, "forj use local") || !strings.Contains(stdout, "forj ps") {
		t.Fatalf("offline targets: %q, %v", stdout, err)
	}
	if _, err := os.Stat("docker.log"); !os.IsNotExist(err) {
		t.Fatalf("listing contacted Docker: %v", err)
	}
}

// TestUseSubdirectoryGuidance prevents an empty subdirectory from looking like a fresh Project.
func TestUseSubdirectoryGuidance(t *testing.T) {
	fakeHost(t, "")
	choice := targets.Selection{Name: "production", Project: "shop-production", Context: "fixture", Daemon: "prod"}
	if err := targets.Select(choice); err != nil {
		t.Fatal(err)
	}
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("internal", 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir("internal")
	subdir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	stdout, _, err := captureUseOutput(t, func() error { return (&UseCmd{}).Run(t.Context()) })
	if err == nil || !strings.Contains(err.Error(), "Project root containing .goforj.yml") || stdout != "" {
		t.Fatalf("subdirectory listing: %q, %v", stdout, err)
	}
	if err := (&UseCmd{Target: "local"}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "Project root") {
		t.Fatalf("subdirectory claimed to clear the Project selection: %v", err)
	}
	cmd, handled, err := Dispatch([]string{"use", "production", "ps"}, io.Discard)
	if cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), "Project root containing .goforj.yml") || strings.Contains(err.Error(), "first deployment") {
		t.Fatalf("subdirectory inspection: %v, %v, %v", cmd, handled, err)
	}
	cwd, err := os.Getwd()
	if err != nil || cwd != subdir {
		t.Fatalf("guidance changed execution directory: %q, %v", cwd, err)
	}
	t.Chdir(root)
	requireUseSelection(t, choice)
	if _, err := os.Stat("docker.log"); !os.IsNotExist(err) {
		t.Fatalf("subdirectory guidance contacted Docker: %v", err)
	}
}

// TestUseFirstDeploymentGuidance keeps the bootstrap hint available from a fresh Project root.
func TestUseFirstDeploymentGuidance(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CI", "")
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	if err := os.WriteFile(".goforj.yml", []byte("project_name: shop\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := listTargets(&out); err != nil || !strings.Contains(out.String(), "first deployment") || !strings.Contains(out.String(), "* local") {
		t.Fatalf("fresh Project listing: %q, %v", out.String(), err)
	}
}

// TestUseStandaloneGuidance preserves independent Compose bindings and portable bundles without source.
func TestUseStandaloneGuidance(t *testing.T) {
	for _, bundle := range []bool{false, true} {
		t.Run(fmt.Sprint("bundle=", bundle), func(t *testing.T) {
			t.Chdir(t.TempDir())
			t.Setenv("CI", "")
			t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
			t.Setenv("PATH", t.TempDir())
			path := "forj.deploy.yml"
			if !bundle {
				if err := os.Mkdir("deploy", 0700); err != nil {
					t.Fatal(err)
				}
				path = "deploy/custom.yml"
			}
			if err := os.WriteFile(path, []byte(deploymentFixture), 0600); err != nil {
				t.Fatal(err)
			}
			var out strings.Builder
			if err := listTargets(&out); err != nil {
				t.Fatalf("standalone listing: %v", err)
			}
			err := missingTarget("missing")
			want := "Available targets: custom"
			if bundle {
				if !strings.Contains(out.String(), "Deployment bundle · shop-prod") || strings.Contains(out.String(), "* local") || !strings.Contains(out.String(), "forj ps") {
					t.Fatalf("misleading bundle destination: %s", out.String())
				}
				want = "in this bundle. Run forj --help here"
			}
			if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "Project root") {
				t.Fatalf("standalone missing target: %v", err)
			}
		})
	}
}

// TestUseStandaloneBinding checks that a binding listed without a source tree
// can be selected, verified across invocations and cleared even after removal.
func TestUseStandaloneBinding(t *testing.T) {
	fakeHost(t, "")
	for _, path := range []string{".goforj.yml", "deploy.yaml"} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("deploy/custom.yml", []byte(deploymentFixture), 0600); err != nil {
		t.Fatal(err)
	}
	if err := (&UseCmd{Target: "custom"}).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	requireUseSelection(t, targets.Selection{Name: "custom", Project: "shop-prod", Binding: "custom.yml", Context: "fixture", Daemon: "prod"})
	cmd, handled, err := Dispatch([]string{"ps"}, io.Discard)
	if err != nil || !handled || cmd == nil || !strings.Contains(strings.Join(cmd.Args, " "), "--project-name shop-prod") {
		t.Fatalf("wrong standalone binding: %v, %v, %v", cmd, handled, err)
	}
	t.Setenv("FORJ_FAKE_DAEMON", "another")
	if _, _, err := Dispatch([]string{"ps"}, io.Discard); err == nil || !strings.Contains(err.Error(), "Docker daemon differs") {
		t.Fatalf("lost the selected daemon: %v", err)
	}
	if err := os.Remove("deploy/custom.yml"); err != nil {
		t.Fatal(err)
	}
	if err := listTargets(io.Discard); err == nil || !strings.Contains(err.Error(), "forj use local") {
		t.Fatalf("missing binding lost recovery instructions: %v", err)
	}
	if err := (&UseCmd{Target: "local"}).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	requireUseSelection(t, targets.Selection{})
}

// TestUseRequiresManagedProject keeps shared source deployments scoped to a
// Project even though operator-owned Compose bindings work without source.
func TestUseRequiresManagedProject(t *testing.T) {
	fakeHost(t, "")
	if err := os.Remove(".goforj.yml"); err != nil {
		t.Fatal(err)
	}
	if err := (&UseCmd{Target: "production"}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "Project root") {
		t.Fatalf("managed selection without a Project: %v", err)
	}
	if _, err := os.Stat("docker.log"); !os.IsNotExist(err) {
		t.Fatalf("managed selection contacted Docker: %v", err)
	}
}

// TestUseBundlePrecedence prevents a saved choice from promising to redirect
// runtime commands that the portable binding always handles first.
func TestUseBundlePrecedence(t *testing.T) {
	fakeHost(t, "")
	if err := os.WriteFile("forj.deploy.yml", []byte(deploymentFixture), 0600); err != nil {
		t.Fatal(err)
	}
	if err := (&UseCmd{Target: "production"}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "bundle") {
		t.Fatalf("selection cannot override a portable bundle: %v", err)
	}
	var out strings.Builder
	if err := listTargets(&out); err != nil || !strings.Contains(out.String(), "Deployment bundle · shop-prod") || strings.Contains(out.String(), "* local") {
		t.Fatalf("listing conflicts with runtime dispatch: %q, %v", out.String(), err)
	}
	requireUseSelection(t, targets.Selection{})
}

// TestUseBrokenBundle avoids suggesting a fresh deployment when the existing binding cannot be read.
func TestUseBrokenBundle(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CI", "")
	t.Setenv("FORJ_CONFIG_DIR", t.TempDir())
	if err := os.WriteFile("forj.deploy.yml", []byte("project: ["), 0600); err != nil {
		t.Fatal(err)
	}
	if err := listTargets(io.Discard); err == nil || !strings.Contains(err.Error(), "forj.deploy.yml") {
		t.Fatalf("invalid bundle was treated as a fresh Project: %v", err)
	}
	if err := (&UseCmd{Target: "custom"}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "forj.deploy.yml") {
		t.Fatalf("invalid bundle was ignored during selection: %v", err)
	}
}

// TestUseListsStaleSelectionOffline prevents a branch change from making an
// unverified destination look like the one the operator selected.
func TestUseListsStaleSelectionOffline(t *testing.T) {
	setupManagedHelp(t)
	for _, tc := range []struct {
		project, host, dockerContext, binding string
	}{
		{project: "shop-staging", host: "ops@previous"},
		{project: "shop-staging", dockerContext: "previous"},
		{project: "other-staging", host: "ops@staging"},
		{project: "shop-staging", host: "ops@staging", binding: "staging.yml"},
	} {
		choice := targets.Selection{Name: "staging", Project: tc.project, Host: tc.host, Context: tc.dockerContext, Binding: tc.binding, Daemon: "saved"}
		if err := targets.Select(choice); err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		if err := listTargets(&out); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"staging", "selection changed", "forj use staging", "forj use local"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("missing %q in %s", want, out.String())
			}
		}
		if strings.Contains(out.String(), "ops@staging") || strings.Contains(out.String(), "ops@previous") {
			t.Fatalf("stale listing advertised an unverified destination: %s", out.String())
		}
		requireUseSelection(t, choice)
	}
}

// TestManagedTargetChoices keeps inspection errors useful on a fresh checkout
// without recommending an accidental deployment to a misspelled destination.
func TestManagedTargetChoices(t *testing.T) {
	setupManagedHelp(t)
	for _, tc := range []struct {
		name string
		want string
	}{
		{"", "choose a deployment target"},
		{"stagign", `no target "stagign"`},
	} {
		err := (&StatusCmd{Target: tc.name}).Run(t.Context())
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "qa-eu, staging") || strings.Contains(err.Error(), "--host") {
			t.Errorf("status for %q: %v", tc.name, err)
		}
	}
	if err := os.Remove("deploy.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := (&StatusCmd{}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "forj deploy --dry-run") || strings.Contains(err.Error(), "--host") {
		t.Fatalf("first deployment: %v", err)
	}
	if err := (&Cmd{Target: "qa", DryRun: true}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "forj deploy --target qa --host USER@HOST --dry-run") {
		t.Fatalf("preview of a new target: %v", err)
	}
	if err := targets.Select(targets.Selection{Name: "qa", Project: "shop-qa", Host: "ops@qa", Daemon: "previous"}); err != nil {
		t.Fatal(err)
	}
	if err := (&StatusCmd{}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "forj use local") || strings.Contains(err.Error(), "--host") {
		t.Fatalf("removed target: %v", err)
	}
}

// TestUseOneOffPreservesSelection allows explicit inspection without recording a personal choice.
func TestUseOneOffPreservesSelection(t *testing.T) {
	fakeHost(t, "")
	previous := targets.Selection{Name: "staging", Project: "shop-staging", Host: "ops@staging", Daemon: "staging-daemon"}
	if err := targets.Select(previous); err != nil {
		t.Fatal(err)
	}
	_, stderr, err := captureUseOutput(t, func() error {
		cmd, handled, err := Dispatch([]string{"use", "production", "ps"}, io.Discard)
		if err != nil || !handled || cmd == nil {
			t.Fatalf("one-off inspection: %v, %v, %v", cmd, handled, err)
		}
		return nil
	})
	if err != nil || !strings.Contains(stderr, "[production]") {
		t.Fatalf("one-off banner: %q, %v", stderr, err)
	}
	requireUseSelection(t, previous)
}

// TestUseUnsafeCommandsRequireConsent rejects redirected input for explicit and implicit writes.
func TestUseUnsafeCommandsRequireConsent(t *testing.T) {
	for _, args := range [][]string{
		{"restart"}, {"down"}, {"migrate"}, {"custom:write", "--dry-run"},
		{"use", "production", "restart"}, {"use", "production", "down"},
		{"use", "production", "custom:write", "--help"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			fakeHost(t, "")
			selection := targets.Selection{Name: "production", Project: "shop-production", Context: "fixture", Daemon: "prod"}
			if err := targets.Select(selection); err != nil {
				t.Fatal(err)
			}
			_, stderr, err := captureUseOutput(t, func() error {
				cmd, handled, err := Dispatch(args, io.Discard)
				if cmd != nil || !handled {
					t.Fatalf("unsafe command escaped: %v, %v", cmd, handled)
				}
				return err
			})
			if err == nil || !strings.Contains(err.Error(), "Confirmation required") || !strings.Contains(stderr, "[production]") {
				t.Fatalf("unsafe command: stderr=%q, error=%v", stderr, err)
			}
			if _, err := os.Stat("changes"); !os.IsNotExist(err) {
				t.Fatalf("unapproved command reached Compose: %v", err)
			}
			requireUseSelection(t, selection)
		})
	}
}

// TestUseUnattendedExplicitChange verifies the automation opt-in reaches the selected stack.
func TestUseUnattendedExplicitChange(t *testing.T) {
	fakeHost(t, "")
	t.Setenv("CI", "true")
	_, stderr, err := captureUseOutput(t, func() error {
		cmd, handled, err := Dispatch([]string{"use", "production", "--no-interaction", "restart"}, io.Discard)
		if cmd != nil || !handled {
			t.Fatalf("mutation escaped host lock: %v, %v", cmd, handled)
		}
		return err
	})
	if err != nil || !strings.Contains(stderr, "[production]") {
		t.Fatalf("explicit unattended mutation: %q, %v", stderr, err)
	}
	changes, err := os.ReadFile("changes")
	if err != nil || !strings.Contains(string(changes), "--project-name shop-production") || !strings.Contains(string(changes), "restart") {
		t.Fatalf("mutation destination: %q, %v", changes, err)
	}
	if _, err := os.Stat("owner"); !os.IsNotExist(err) {
		t.Fatalf("mutation left host lock: %v", err)
	}
	requireUseSelection(t, targets.Selection{})
}

// TestUseCIRequiresExplicitTarget prevents a personal selection from becoming local execution.
func TestUseCIRequiresExplicitTarget(t *testing.T) {
	fakeHost(t, "")
	selection := targets.Selection{Name: "production", Project: "shop-production", Context: "fixture", Daemon: "prod"}
	if err := targets.Select(selection); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CI", "true")
	if cmd, handled, err := Dispatch([]string{"ps"}, io.Discard); cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), "CI") {
		t.Fatalf("CI inherited personal target or fell through: %v, %v, %v", cmd, handled, err)
	}
	if err := (&UseCmd{Target: "production"}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "CI") {
		t.Fatalf("CI persisted selection: %v", err)
	}
	if err := (&UseCmd{Target: "local"}).Run(t.Context()); err == nil || !strings.Contains(err.Error(), "forj use NAME ps") {
		t.Errorf("CI cleared a personal selection: %v", err)
	}
	var listing strings.Builder
	if err := listTargets(&listing); err != nil || strings.Contains(listing.String(), "* ") || !strings.Contains(listing.String(), "forj use NAME COMMAND") {
		t.Errorf("CI offered a persistent target: %q, %v", listing.String(), err)
	}
	if cmd, handled, err := Dispatch([]string{"use", "production", "ps"}, io.Discard); cmd == nil || !handled || err != nil {
		t.Fatalf("CI explicit inspection: %v, %v, %v", cmd, handled, err)
	}
	requireUseSelection(t, selection)
}

// TestUseStaleSelectionFailsClosed checks destination changes before local commands can run.
func TestUseStaleSelectionFailsClosed(t *testing.T) {
	for _, problem := range []string{"transport", "daemon", "missing config", "broken config", "offline"} {
		t.Run(problem, func(t *testing.T) {
			fakeHost(t, "")
			selection := targets.Selection{Name: "production", Project: "shop-production", Context: "fixture", Daemon: "prod"}
			if err := targets.Select(selection); err != nil {
				t.Fatal(err)
			}
			want := ""
			switch problem {
			case "transport":
				if err := os.WriteFile("deploy.yaml", []byte("targets:\n  production:\n    host: ops@another\n"), 0600); err != nil {
					t.Fatal(err)
				}
				want = "destination"
			case "daemon":
				t.Setenv("FORJ_FAKE_DAEMON", "replacement")
				want = "Docker daemon changed"
			case "missing config":
				if err := os.Remove("deploy.yaml"); err != nil {
					t.Fatal(err)
				}
				want = "deployment"
			case "broken config":
				if err := os.WriteFile("deploy.yaml", []byte("targets: ["), 0600); err != nil {
					t.Fatal(err)
				}
				want = "deploy.yaml"
			case "offline":
				t.Setenv("PATH", t.TempDir())
				want = "Docker"
			}
			cmd, handled, err := Dispatch([]string{"ps"}, io.Discard)
			if cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("stale selection fell through: %v, %v, %v; want %q", cmd, handled, err, want)
			}
			requireUseSelection(t, selection)
			if _, _, err := captureUseOutput(t, func() error { return (&UseCmd{Target: "local"}).Run(t.Context()) }); err != nil {
				t.Fatalf("could not clear stale selection: %v", err)
			}
			requireUseSelection(t, targets.Selection{})
		})
	}
}

// TestUseFailedSelectionPreservesPreviousPin keeps a failed connection from replacing a working choice.
func TestUseFailedSelectionPreservesPreviousPin(t *testing.T) {
	fakeHost(t, "")
	previous := targets.Selection{Name: "staging", Project: "shop-staging", Host: "ops@staging", Daemon: "staging-daemon"}
	if err := targets.Select(previous); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	if err := (&UseCmd{Target: "production"}).Run(t.Context()); err == nil {
		t.Fatal("unreachable target selected")
	}
	requireUseSelection(t, previous)
}

// TestUseCustomBindingPinsDaemon preserves hand-written Compose destinations.
func TestUseCustomBindingPinsDaemon(t *testing.T) {
	fakeHost(t, "")
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("deploy/staging.yml", []byte(deploymentFixture), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := captureUseOutput(t, func() error { return (&UseCmd{Target: "staging"}).Run(t.Context()) }); err != nil {
		t.Fatal(err)
	}
	requireUseSelection(t, targets.Selection{Name: "staging", Project: "shop-prod", Binding: "staging.yml", Context: "fixture", Daemon: "prod"})
	cmd, handled, err := Dispatch([]string{"ps"}, io.Discard)
	if cmd == nil || !handled || err != nil || !strings.Contains(strings.Join(cmd.Args, " "), "--project-name shop-prod") {
		t.Fatalf("custom binding inspection: %v, %v, %v", cmd, handled, err)
	}
	t.Setenv("FORJ_FAKE_DAEMON", "other")
	if cmd, handled, err := Dispatch([]string{"ps"}, io.Discard); cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), "daemon") {
		t.Fatalf("custom daemon pin bypassed: %v, %v, %v", cmd, handled, err)
	}
}

// TestUsePortableBundleKeepsItsBinding checks a bundle uses its own deployment in a selected checkout.
func TestUsePortableBundleKeepsItsBinding(t *testing.T) {
	fakeHost(t, "")
	if err := targets.Select(targets.Selection{Name: "missing", Project: "shop-missing", Context: "fixture", Daemon: "prod"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("forj.deploy.yml", []byte(compose.GeneratedHeader+deploymentFixture), 0600); err != nil {
		t.Fatal(err)
	}
	cmd, handled, err := Dispatch([]string{"ps"}, io.Discard)
	if cmd == nil || !handled || err != nil || !strings.Contains(strings.Join(cmd.Args, " "), "--project-name shop-prod") {
		t.Fatalf("bundle lost its deployment: %v, %v, %v", cmd, handled, err)
	}
}

// TestUseSelectionIsCheckoutScoped keeps another working copy local for the same user.
func TestUseSelectionIsCheckoutScoped(t *testing.T) {
	fakeHost(t, "")
	if err := targets.Select(targets.Selection{Name: "production", Project: "shop-production", Context: "fixture", Daemon: "prod"}); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, ".goforj.yml"), []byte("project_name: shop\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(other)
	requireUseSelection(t, targets.Selection{})
	if cmd, handled, err := Dispatch([]string{"ps"}, io.Discard); cmd != nil || handled || err != nil {
		t.Fatalf("another checkout inherited selection: %v, %v, %v", cmd, handled, err)
	}
}

// TestConfirmProjectRequiresCompleteLine rejects EOF and incomplete confirmation.
func TestConfirmProjectRequiresCompleteLine(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  bool
	}{
		{"shop-production\n", true}, {" shop-production \r\n", true},
		{"", false}, {"shop-production", false}, {"yes\n", false},
		{"shop\n", false}, {"SHOP-PRODUCTION\n", false},
		{"\nshop-production\n", false}, {"shop-production other\n", false},
	} {
		t.Run(strings.ReplaceAll(tc.input, "\n", "\\n"), func(t *testing.T) {
			err := confirmProject(strings.NewReader(tc.input), "shop-production")
			if (err == nil) != tc.want {
				t.Fatalf("confirmation %q: %v", tc.input, err)
			}
		})
	}
}

// TestUseImplicitUnattendedApprovalRequiresTarget checks automation cannot approve an inherited selection.
func TestUseImplicitUnattendedApprovalRequiresTarget(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		_, stderr, err := captureUseOutput(t, func() error {
			return approveOperation("production", "shop", `Docker context "fixture"`, explicit, true, "Running restart can interrupt service", "forj use production --no-interaction restart")
		})
		if (err == nil) != explicit || !strings.Contains(stderr, `[production] shop · Docker context "fixture"`) {
			t.Fatalf("explicit=%v: stderr=%q, error=%v", explicit, stderr, err)
		}
	}
}

// TestSelectionStatus resolves stale selections offline, including malformed or missing targets.
func TestSelectionStatus(t *testing.T) {
	h := fakeHost(t, "")
	pin := targets.Selection{Name: h.name, Project: h.project, Context: h.shared.Context, Daemon: h.engine.id}
	if selected, err := SelectionStatus(); err != nil || selected.Name != "" {
		t.Fatalf("unexpected default: %+v, %v", selected, err)
	}
	if err := targets.Select(pin); err != nil {
		t.Fatal(err)
	}
	if selected, err := SelectionStatus(); err != nil || selected != pin {
		t.Fatalf("unrecognized destination: %+v, %v", selected, err)
	}
	for _, data := range []string{"targets: {production: {context: elsewhere}}", "targets: {staging: {context: fixture}}", "targets: ["} {
		if err := os.WriteFile("deploy.yaml", []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if selected, err := SelectionStatus(); err == nil || selected != pin {
			t.Fatalf("stale pin lost or accepted: %+v, %v", selected, err)
		}
	}
	t.Setenv("CI", "true")
	if selected, err := SelectionStatus(); err != nil || selected.Name != "" {
		t.Fatalf("CI observed personal selection: %+v, %v", selected, err)
	}
	if _, err := os.Stat("docker.log"); !os.IsNotExist(err) {
		t.Fatalf("target help contacted Docker: %v", err)
	}
}

// TestSelectedConsentSyntax keeps service and App syntax distinct from source deployment flags.
func TestSelectedConsentSyntax(t *testing.T) {
	h := fakeHost(t, "")
	if err := targets.Select(targets.Selection{Name: h.name, Project: h.project, Context: h.shared.Context, Daemon: h.engine.id}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ line, hint string }{
		{"down", "forj use production --no-interaction down"},
		{"use production down --no-interaction", "forj use production --no-interaction COMMAND"},
		{"down --target production --no-interaction", "forj use production --no-interaction COMMAND"},
		{"restart app", "forj use production --no-interaction COMMAND"},
		{"app task --private=unlisted", "forj use production --no-interaction COMMAND"},
		{"app down --private=unlisted", "forj use production -- app down"},
	} {
		_, stderr, err := captureUseOutput(t, func() error {
			_, _, err := Dispatch(strings.Fields(tc.line), io.Discard)
			return err
		})
		if err == nil || !strings.Contains(err.Error(), tc.hint) || strings.Contains(err.Error()+stderr, "unlisted") {
			t.Fatalf("incorrect automation guidance for %q: %s, %v", tc.line, stderr, err)
		}
	}
	var help strings.Builder
	if _, _, err := Dispatch([]string{"down", "--help"}, &help); err != nil || !strings.Contains(help.String(), "forj use production --no-interaction down") {
		t.Fatalf("missing approval example in offline help: %s, %v", help.String(), err)
	}
	for _, op := range []string{"deploy:rollback", "deploy:unroute"} {
		_, _, err := captureUseOutput(t, func() error { return h.approve(op, "", false, "Check destination") })
		if err == nil || !strings.Contains(err.Error(), "forj "+op+" --target production --no-interaction") {
			t.Fatalf("invalid source hint for %s: %v", op, err)
		}
	}
}

// TestUseListingMissingSelectionOffersRecovery gives an actionable error without contacting Docker.
func TestUseListingMissingSelectionOffersRecovery(t *testing.T) {
	fakeHost(t, "")
	if err := targets.Select(targets.Selection{Name: "removed", Project: "shop-removed", Context: "fixture", Daemon: "prod"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	stdout, _, err := captureUseOutput(t, func() error { return (&UseCmd{}).Run(t.Context()) })
	if err == nil || !strings.Contains(err.Error(), "forj use local") || !strings.Contains(stdout, "production") {
		t.Fatalf("missing-selection listing: %q, %v", stdout, err)
	}
	if _, err := os.Stat("docker.log"); !os.IsNotExist(err) {
		t.Fatalf("missing-selection listing contacted Docker: %v", err)
	}
}

// TestSelectedCommandScope keeps help and root flags on the same verified
// destination as a normal invocation, without inheriting that choice in authoring tools.
func TestSelectedCommandScope(t *testing.T) {
	h := fakeHost(t, "")
	if err := targets.Select(targets.Selection{Name: h.name, Project: h.project, Context: h.shared.Context, Daemon: h.engine.id}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"help", "about"}, " /app help about"},
		{[]string{"use", "production", "--", "app", "--help"}, " /app --help"},
		{[]string{"about", "--help"}, " /app about --help"},
		{[]string{"-x", "ps"}, " --file - ps"},
		{[]string{"--x=true", "ps"}, " --file - ps"},
		{[]string{"--dev", "logs", "-f"}, " --file - logs -f --tail=100"},
		{[]string{"--dev=false", "use", "production", "ps"}, " --file - ps"},
	} {
		cmd, handled, err := Dispatch(tc.args, io.Discard)
		if !handled || err != nil || cmd == nil || !strings.HasSuffix(strings.Join(cmd.Args, " "), tc.want) {
			t.Fatalf("%v: %v handled=%t error=%v", tc.args, cmd, handled, err)
		}
	}
	t.Setenv("FORJ_FAKE_DAEMON", "different")
	for _, args := range [][]string{{"resources:migrate", "--apply"}, {"help", "resources:migrate"}, {"help", "build"}, {"make:controller", "Shop"}, {"dev"}} {
		if cmd, handled, err := Dispatch(args, io.Discard); cmd != nil || handled || err != nil {
			t.Fatalf("local %v reached deployment: %v %v %v", args, cmd, handled, err)
		}
	}
}

// TestSelectionPinsComposeProject prevents checkout edits from silently
// redirecting an already selected runtime command to a different App.
func TestSelectionPinsComposeProject(t *testing.T) {
	h := fakeHost(t, "")
	if err := targets.Select(targets.Selection{Name: h.name, Project: h.project, Context: h.shared.Context, Daemon: h.engine.id}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".goforj.yml", []byte("project_name: ledger\nmodule_name: example.com/ledger\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, handled, err := Dispatch([]string{"ps"}, io.Discard); !handled || err == nil || !strings.Contains(err.Error(), "Compose project") {
		t.Fatalf("reached a renamed project: %v", err)
	}
	if err := os.Remove("deploy.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("deploy/production.yml", []byte(deploymentFixture), 0600); err != nil {
		t.Fatal(err)
	}
	if _, handled, err := Dispatch([]string{"ps"}, io.Discard); !handled || err == nil || !strings.Contains(err.Error(), "Compose project") {
		t.Fatalf("reached a substituted binding: %v", err)
	}
	if _, err := os.Stat("docker.log"); !os.IsNotExist(err) {
		t.Fatal("unexpected host access")
	}
}

// TestUnconfiguredDeployConsent protects a fresh clone or branch without deploy.yaml
// from deploying to whichever Docker daemon the calling process happens to use.
func TestUnconfiguredDeployConsent(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	t.Setenv("DOCKER_CONTEXT", "another-project")
	for _, ci := range []string{"", "true"} {
		t.Setenv("CI", ci)
		for _, cmd := range []Cmd{{}, {NoInteraction: true}, {JSON: true}, {Domain: "shop.test"}} {
			_, _, err := captureUseOutput(t, func() error { return cmd.Run(t.Context()) })
			if err == nil || !strings.Contains(err.Error(), "targets.production.context") {
				t.Fatalf("unattended bootstrap reached Docker with CI=%q: %v", ci, err)
			}
		}
	}
}

// TestExistingHostConsent requires approval even when a fresh checkout has
// no deploy.yaml and the host is still completing its first deployment.
func TestExistingHostConsent(t *testing.T) {
	h := fakeHost(t, `"compose version") echo 2.30;;`)
	if err := os.Remove("deploy.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".goforj.yml", []byte("project_name: shop\nmodule_name: example.com/shop\nrender:\n  components: [cli, web_api]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, pending := range []bool{false, true} {
		if pending {
			h.record.Pending = &pendingRelease{Release: h.record.History.Active, Environment: h.record.Environment}
			h.record.History = deploymentHistory{}
			writeFakeHost(t, h)
		}
		for _, cmd := range []Cmd{{Host: "ops@fixture"}, {Host: "ops@fixture", NoInteraction: true}, {Host: "ops@fixture", Target: h.name}} {
			_, stderr, err := captureUseOutput(t, func() error { return cmd.Run(t.Context()) })
			if err == nil || !strings.Contains(err.Error(), "Confirmation required") || strings.Count(stderr, "[production] shop · ops@fixture") != 1 {
				t.Fatalf("pending=%v, target=%q, unattended=%v: %q %v", pending, cmd.Target, cmd.NoInteraction, stderr, err)
			}
		}
	}
	if _, err := os.Stat("changes"); !os.IsNotExist(err) {
		t.Fatal("unapproved deploy reached Compose")
	}
}

// TestSharedHostConsent prevents an SSH login override from approving a
// mutation on whichever target happens to be selected.
func TestSharedHostConsent(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	if err := (targets.Config{}).Save("staging", targets.Target{Host: "deploy@server"}); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []Cmd{{Host: "me@server"}, {Host: "me@server", NoInteraction: true}} {
		_, stderr, err := captureUseOutput(t, func() error { return cmd.Run(t.Context()) })
		if err == nil || !strings.Contains(err.Error(), "Confirmation required") || !strings.Contains(stderr, "me@server") {
			t.Fatalf("SSH login override approved an implicit deployment: %q %v", stderr, err)
		}
	}
}

// TestImplicitDeployConsent checks that unattended deployment cannot turn a
// developer's saved choice into approval, even if it is the only shared target.
func TestImplicitDeployConsent(t *testing.T) {
	h := fakeHost(t, "")
	for _, active := range []bool{false, true} {
		if active {
			if err := targets.Select(targets.Selection{Name: h.name, Project: h.project, Context: h.shared.Context, Daemon: h.engine.id}); err != nil {
				t.Fatal(err)
			}
		}
		for _, cmd := range []*Cmd{{}, {NoInteraction: true}, {JSON: true}, {Target: h.name}} {
			_, stderr, err := captureUseOutput(t, func() error { return cmd.Run(t.Context()) })
			if err == nil || !strings.Contains(err.Error(), "Confirmation required") || !strings.Contains(stderr, "[production] shop") {
				t.Fatalf("implicit consent, selected=%t: %q %v", active, stderr, err)
			}
		}
	}
	if _, err := os.Stat("docker.log"); !os.IsNotExist(err) {
		t.Fatal("unapproved deployment contacted Docker")
	}
	err := (&Cmd{Target: h.name, NoInteraction: true}).Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), "docker compose version") {
		t.Fatalf("explicit request must reach the Docker preflight: %v", err)
	}
}

// TestExplicitTargetUsesSelectedPin prevents a named deployment from bypassing
// the same daemon check that protects runtime commands. Reselection is explicit.
func TestExplicitTargetUsesSelectedPin(t *testing.T) {
	h := fakeHost(t, "")
	stale := targets.Selection{Name: h.name, Context: h.shared.Context, Project: h.project, Daemon: "previous"}
	if err := targets.Select(stale); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", h.name} {
		if _, _, err := openDeployment(t.Context(), name); err == nil || !strings.Contains(err.Error(), "Docker daemon changed") {
			t.Fatalf("target %q bypassed selection: %v", name, err)
		}
	}
	t.Setenv("CI", "true")
	if _, _, err := openDeployment(t.Context(), h.name); err != nil {
		t.Fatalf("CI inherited the interactive pin: %v", err)
	}
	t.Setenv("CI", "")
	if err := (&UseCmd{Target: h.name}).Run(t.Context()); err != nil {
		t.Fatalf("cannot verify replacement: %v", err)
	}
	stale.Daemon = h.engine.id
	requireUseSelection(t, stale)
}

// TestOneShotLiveRecovery keeps repair suggestions on the unverified host, even
// when the operator normally works against a different deployment.
func TestOneShotLiveRecovery(t *testing.T) {
	fakeHost(t, `"ps -a") echo '{"project":"shop-production","id":"BBBB","service":"app","state":"running","status":"Up"}';;`)
	selection := targets.Selection{Name: "staging", Project: "shop-staging", Host: "ops@stage", Daemon: "stage"}
	if err := targets.Select(selection); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"restart", "migrate"} {
		cmd, handled, err := Dispatch([]string{"use", "production", "--no-interaction", op}, io.Discard)
		if cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), "forj deploy:status --target production") || !strings.Contains(err.Error(), "forj use production ps -a") || strings.Contains(err.Error(), "forj use production up") {
			t.Fatalf("lost one-shot target for %s: %v, %v, %v", op, cmd, handled, err)
		}
	}
	requireUseSelection(t, selection)
}

// TestCustomSelectionPinsOneShotTransport keeps every command spelling on the verified daemon.
func TestCustomSelectionPinsOneShotTransport(t *testing.T) {
	fakeHost(t, "")
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("deploy/staging.yml", []byte(deploymentFixture), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := captureUseOutput(t, func() error { return (&UseCmd{Target: "staging"}).Run(t.Context()) }); err != nil {
		t.Fatal(err)
	}
	selection, err := targets.Active()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_CONTEXT", "development")
	t.Setenv("DOCKER_HOST", "unix:///development.sock")
	for _, args := range [][]string{{"ps", "--help"}, {"use", "staging", "--help"}} {
		var help strings.Builder
		cmd, handled, err := Dispatch(args, &help)
		if cmd != nil || !handled || err != nil || !strings.Contains(help.String(), `Docker context "fixture"`) || strings.Contains(help.String(), "development") {
			t.Fatalf("%v lost help destination: %q, %v", args, help.String(), err)
		}
	}
	for _, args := range [][]string{{"ps"}, {"use", "staging", "ps"}, {"use", "staging", "--no-interaction", "down"}} {
		cmd, handled, err := Dispatch(args, io.Discard)
		if err != nil || !handled || cmd == nil || !reflect.DeepEqual(cmd.Args[1:3], []string{"--context", "fixture"}) {
			t.Fatalf("%v lost transport: %v, %v, %v", args, cmd, handled, err)
		}
	}
	var out strings.Builder
	if err := listTargets(&out); err != nil || !strings.Contains(out.String(), `staging     Docker context "fixture"`) || strings.Contains(out.String(), "development") {
		t.Fatalf("listing lost transport: %s, %v", out.String(), err)
	}
	t.Setenv("FORJ_FAKE_DAEMON", "replacement")
	for _, args := range [][]string{{"ps"}, {"use", "staging", "ps"}, {"use", "staging", "--no-interaction", "down"}} {
		if cmd, handled, err := Dispatch(args, io.Discard); cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), "daemon") {
			t.Fatalf("%v bypassed daemon pin: %v, %v, %v", args, cmd, handled, err)
		}
	}
	requireUseSelection(t, selection)
}

// TestOneShotSelectionRejectsSubstitutions protects the same explicit name from configuration changes.
func TestOneShotSelectionRejectsSubstitutions(t *testing.T) {
	for _, change := range []string{"managed transport", "managed daemon", "managed project", "managed to custom", "custom to managed", "custom project", "custom host"} {
		t.Run(change, func(t *testing.T) {
			h := fakeHost(t, "")
			selection := targets.Selection{Name: h.name, Project: h.project, Context: h.shared.Context, Daemon: h.engine.id}
			if err := os.Mkdir("deploy", 0700); err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(change, "custom") {
				selection.Project, selection.Binding = "shop-prod", "production.yml"
				if err := os.Remove("deploy.yaml"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile("deploy/production.yml", []byte(deploymentFixture), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := targets.Select(selection); err != nil {
				t.Fatal(err)
			}
			path, body := "", ""
			switch change {
			case "managed transport":
				path, body = "deploy.yaml", "targets:\n  production:\n    context: replacement\n"
			case "managed daemon":
				t.Setenv("FORJ_FAKE_DAEMON", "replacement")
			case "managed project":
				path, body = ".goforj.yml", "project_name: ledger\nmodule_name: example.com/ledger\n"
			case "managed to custom":
				if err := os.Remove("deploy.yaml"); err != nil {
					t.Fatal(err)
				}
				path, body = "deploy/production.yml", deploymentFixture
			case "custom to managed":
				path, body = "deploy.yaml", "targets:\n  production:\n    context: fixture\n"
			case "custom project":
				path, body = "deploy/production.yml", strings.ReplaceAll(deploymentFixture, "shop-prod", "ledger-prod")
			case "custom host":
				path, body = "deploy/production.yml", deploymentFixture+"host: ops@replacement\n"
			}
			if path != "" {
				if err := os.WriteFile(path, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			for _, args := range [][]string{{"ps"}, {"use", "production", "ps"}, {"use", "production", "--no-interaction", "down"}} {
				if cmd, handled, err := Dispatch(args, io.Discard); cmd != nil || !handled || err == nil {
					t.Fatalf("%v reached substituted target: %v, %v, %v", args, cmd, handled, err)
				}
			}
			requireUseSelection(t, selection)
		})
	}
}

// TestOneShotCustomSelectionScope keeps fresh explicit commands and CI independent of personal pins.
func TestOneShotCustomSelectionScope(t *testing.T) {
	for _, scope := range []string{"fresh", "different target", "CI"} {
		t.Run(scope, func(t *testing.T) {
			fakeHost(t, "")
			if err := os.Remove("deploy.yaml"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir("deploy", 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile("deploy/production.yml", []byte(deploymentFixture), 0600); err != nil {
				t.Fatal(err)
			}
			if scope != "fresh" {
				name := "staging"
				if scope == "CI" {
					name = "production"
					t.Setenv("CI", "true")
				}
				if err := targets.Select(targets.Selection{Name: name, Project: "other-project", Binding: name + ".yml", Context: "other", Daemon: "other"}); err != nil {
					t.Fatal(err)
				}
			}
			if cmd, handled, err := Dispatch([]string{"use", "production", "ps"}, io.Discard); cmd == nil || !handled || err != nil {
				t.Fatalf("explicit command inherited unrelated pin: %v, %v, %v", cmd, handled, err)
			}
		})
	}
}

// TestCustomSelectionRejectsAmbientHostChange stops raw endpoint pins from following a new environment.
func TestCustomSelectionRejectsAmbientHostChange(t *testing.T) {
	fakeHost(t, "")
	if err := os.Mkdir("deploy", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("deploy/staging.yml", []byte(deploymentFixture), 0600); err != nil {
		t.Fatal(err)
	}
	selection := targets.Selection{Name: "staging", Project: "shop-prod", Binding: "staging.yml", Host: "unix:///production.sock", Daemon: "prod"}
	if err := targets.Select(selection); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_HOST", selection.Host)
	if cmd, handled, err := Dispatch([]string{"use", "staging", "ps"}, io.Discard); cmd == nil || !handled || err != nil {
		t.Fatalf("matching raw endpoint rejected: %v, %v, %v", cmd, handled, err)
	}
	for _, dockerContext := range []string{"", "development"} {
		t.Setenv("DOCKER_HOST", "unix:///development.sock")
		t.Setenv("DOCKER_CONTEXT", dockerContext)
		for _, args := range [][]string{{"ps"}, {"use", "staging", "ps"}, {"use", "staging", "--no-interaction", "down"}} {
			if cmd, handled, err := Dispatch(args, io.Discard); cmd != nil || !handled || err == nil || !strings.Contains(err.Error(), "destination changed") {
				t.Fatalf("%v followed ambient endpoint: %v, %v, %v", args, cmd, handled, err)
			}
		}
		var out strings.Builder
		if err := listTargets(&out); err != nil || !strings.Contains(out.String(), "Check deploy/staging.yml (selection changed)") {
			t.Fatalf("listing did not report stale destination: %s, %v", out.String(), err)
		}
	}
}

// TestLocalDeployDefault keeps the source destination visible without preventing a return to local development.
func TestLocalDeployDefault(t *testing.T) {
	writePreviewFixture(t, "cli, web_api")
	for _, tc := range []struct{ config, want string }{
		{"targets: {}", ""},
		{"targets: {release: {host: user@host}}", "release"},
		{"targets: {production: {host: live}, qa: {host: test}}", ""},
		{"targets: [broken]", ""},
	} {
		if err := os.WriteFile("deploy.yaml", []byte(tc.config), 0600); err != nil {
			t.Fatal(err)
		}
		if got := LocalDeployDefault(); got != tc.want {
			t.Errorf("default for %s = %q, want %q", tc.config, got, tc.want)
		}
		out, _, err := captureUseOutput(t, clearTarget)
		if err != nil || strings.Contains(out, "forj deploy still targets release") != (tc.want != "") {
			t.Fatalf("switch to local: %q %v", out, err)
		}
		if tc.want != "" {
			var listing strings.Builder
			if err := listTargets(&listing); err != nil || !strings.Contains(listing.String(), "forj deploy targets release") {
				t.Fatalf("list: %s, %v", listing.String(), err)
			}
		}
	}
	if err := os.Remove(".goforj.yml"); err != nil {
		t.Fatal(err)
	}
	if got := LocalDeployDefault(); got != "" {
		t.Fatal(got)
	}
}
