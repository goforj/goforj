package deploy

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
)

// TestRollbackImagePreparation keeps verified siblings out of transfers and builds.
func TestRollbackImagePreparation(t *testing.T) {
	t.Setenv("TMPDIR", "/tmp")
	for _, scenario := range []string{"verified", "missing", "mismatched", "bad rebuild", "build failure", "transfer failure", "legacy recipe", "legacy tag", "override"} {
		t.Run(scenario, func(t *testing.T) {
			h := fakeHost(t, `"image inspect")
echo "$JOBS_TAG $JOBS_LABEL"
if [ "$SCENARIO" = verified ] || [ -f built ] && [ "$SCENARIO" != 'bad rebuild' ]; then
 echo "$APP_TAG $APP_LABEL"
elif [ "$SCENARIO" != missing ]; then
 echo "$APP_TAG wrong"
fi;;
"compose --project-name")
case "$*" in
 *" build app") echo app >built; test "$(/bin/cat scenario)" != 'build failure';;
 *) exit 64;;
esac;;`)
			t.Setenv("SCENARIO", scenario)
			if err := os.WriteFile("scenario", []byte(scenario), 0600); err != nil {
				t.Fatal(err)
			}
			if err := h.workingFiles(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = h.work.close() })
			r := h.record.History.Active
			r.Apps = []string{"app", "jobs"}
			r.Manifest = deploymentHeader + "services:\n"
			names := make(map[string]string)
			for _, service := range r.Apps {
				digest := fmt.Sprintf("%x", sha256.Sum256([]byte("app")))
				recipe := imageRecipe("FROM scratch\n# "+service+"\n", digest)
				if scenario == "legacy recipe" && service == "app" {
					recipe = "FROM scratch\n"
				}
				name := fmt.Sprintf("image-%x", sha256.Sum256([]byte(recipe+"app")))
				tag := releaseImageName(r.Project, service, "./"+name)
				if scenario == "legacy tag" && service == "app" {
					tag = r.Project + "-app"
				}
				a := artifact{Binary: digest, Dockerfile: recipe}
				if scenario == "transfer failure" && service == "app" {
					a.Binary = strings.Repeat("c", 64)
				}
				r.work.artifacts[name] = a
				names[service] = name
				r.Manifest += fmt.Sprintf("  %s: {build: ./%s, image: %s}\n", service, name, tag)
				t.Setenv(strings.ToUpper(service)+"_TAG", tag)
				t.Setenv(strings.ToUpper(service)+"_LABEL", a.imageLabel())
			}
			if scenario == "override" {
				if err := os.WriteFile(filepath.Join(r.work.dir, "compose.override.yaml"), []byte("services: {}\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			wantErr := ""
			switch scenario {
			case "bad rebuild":
				wantErr = "rebuilt image for app does not match"
			case "build failure":
				wantErr = "rebuild the saved release"
			case "transfer failure":
				wantErr = "deployment blob checksum mismatch"
			}
			ctx := compose.WithDockerContext(t.Context(), "fixture")
			var images []handoffImage
			var err error
			if wantErr == "" {
				images, err = r.prepareRollbackImages(ctx, "")
			} else {
				history := deploymentHistory{Active: h.record.History.Active, Previous: r}
				err = history.applyRollback(ctx, "", nil, nil)
				for name, want := range history.Active.descriptors() {
					got, readErr := os.ReadFile(filepath.Join(r.work.dir, name))
					if readErr != nil || string(got) != want {
						t.Fatalf("failed preparation replaced active %s: %v", name, readErr)
					}
				}
			}
			if wantErr == "" && err != nil || wantErr != "" && (err == nil || !strings.Contains(err.Error(), wantErr)) {
				t.Fatalf("prepare rollback images: %v", err)
			}
			fallback := scenario == "legacy recipe" || scenario == "legacy tag" || scenario == "override"
			if (len(images) == 0) != (fallback || wantErr != "") {
				t.Fatalf("unexpected reusable images: %v", images)
			}
			log, err := os.ReadFile("docker.log")
			if err != nil {
				t.Fatal(err)
			}
			fetched := strings.Contains(string(log), `dd iflag=fullblock if="$p"`)
			built, _ := os.ReadFile("built")
			wantBuild := !fallback && scenario != "verified" && scenario != "transfer failure"
			if fetched != (scenario != "verified") || (string(built) == "app\n") != wantBuild {
				t.Fatalf("wrong transfer or build set: %s", log)
			}
			if _, err := os.Stat(filepath.Join(r.work.dir, names["jobs"])); os.IsNotExist(err) == fallback {
				t.Fatalf("verified sibling download, fallback=%t: %v", fallback, err)
			}
		})
	}
}

// TestRollbackHandoffImageReuse checks role inspection and startup without rebuilding retained images.
func TestRollbackHandoffImageReuse(t *testing.T) {
	t.Setenv("TMPDIR", "/tmp")
	fakeHost(t, `"compose -p")
case "$*" in
 *" run --pull never --rm --no-deps -T app about --json") echo '{"app":"app","build":{"components":["http"]}}';;
 *" run --pull never --no-deps --detach "*) :;;
 *) exit 64;;
esac;;`)
	stack := handoffStack()
	stack.work = &releaseWork{dir: t.TempDir()}
	images := []handoffImage{{"app", "forj.local/release:app"}, {"worker", "forj.local/release:worker"}}
	if !stack.checkRollbackApp(t.Context(), nil, images[0].tag, images) {
		t.Fatal("could not inspect the retained HTTP image")
	}
	got, cleanup := stack.handoffImages(deploymentRelease{Apps: []string{"app", "worker"}})
	if !slices.Equal(got, images) || len(cleanup) != 0 {
		t.Fatalf("lost retained images or scheduled them for removal: %v, %v", got, cleanup)
	}
	saved := deploymentRelease{Manifest: "services:\n  app: {image: forj.local/release:app}\n  worker: {image: forj.local/release:worker}\n"}
	if err := saved.promoteHandoff(t.Context(), nil, got); err != nil {
		t.Fatalf("retagged a verified image: %v", err)
	}
	if err := stack.startHandoff(t.Context(), nil, got, deploymentRelease{}, false); err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(filepath.Join(os.Getenv("FORJ_FAKE_DIR"), "docker.log"))
	if err != nil || strings.Contains(string(log), "--build") || strings.Contains(string(log), " build ") || strings.Contains(string(log), "image rm") || strings.Contains(string(log), "image tag") || !strings.Contains(string(log), "--pull never --rm") {
		t.Fatalf("rollback rebuilt or removed retained images: %v, %s", err, log)
	}
}

// TestRollbackUsesPreparedImages keeps the regular activation from requesting a second build.
func TestRollbackUsesPreparedImages(t *testing.T) {
	t.Setenv("TMPDIR", "/tmp")
	h := fakeHost(t, "")
	if err := h.workingFiles(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.work.close() })
	r := h.record.History.Active
	stack := newDeploymentStack(r.Project)
	stack.work = r.work
	stack.rollbackState = &rollbackSwitch{images: []handoffImage{{"app", "forj.local/release:saved"}}}
	calls := 0
	err := (deploymentHistory{Active: r}).deploy(t.Context(), nil, &stack, r, false, func(ctx context.Context, _ deploymentRelease, action string) error {
		calls++
		if action != "up" {
			t.Fatalf("prepared rollback requested %s", action)
		}
		return nil
	})
	if err != nil || calls != 1 {
		t.Fatalf("activate prepared rollback: %d calls, %v", calls, err)
	}
}
