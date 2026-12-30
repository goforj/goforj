package deploy

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
)

// TestRecoverImageTags checks that an interrupted update cannot borrow a
// default image for an overridden service or rebuild its verified siblings.
func TestRecoverImageTags(t *testing.T) {
	const base = "FROM scratch\n"
	recipe := imageRecipe(base, "binary")
	label := strings.TrimSpace(strings.Split(recipe, "=")[1])
	if !validDockerID(label) || recipe == imageRecipe(base, "edited") || recipe == imageRecipe("FROM alpine\n", "binary") {
		t.Fatal("the image label must identify both runtime instructions and executable")
	}
	const manifest = "services: {app: {build: ./image-a}, jobs: {build: ./image-b}}"
	for _, tc := range []struct{ name, config, inspect, build, wantErr string }{
		{"verified", "", "echo shop-app:latest $TAG; echo shop-jobs:latest $TAG", "", ""},
		{"partial result", "", "echo shop-jobs:latest $TAG; exit 1", "app", ""},
		{"unlabelled", "", "echo shop-app:latest; echo shop-jobs:latest $TAG", "app", ""},
		{"overridden", `{"services":{"app":{"image":"registry:5000/team/app"},"jobs":{"image":"worker:stable"}}}`,
			"echo shop-app:latest $TAG;echo registry:5000/team/app:latest wrong;echo worker:stable $TAG", "app", ""},
		{"bad config", "invalid", "exit 1", "", "read saved Compose images"},
		{"config command failed", "fail", "exit 1", "", "resolve saved Compose images"},
		{"missing build settings", "", "exit 1", "", "missing.env"},
		{"missing override settings", "{}", "exit 1", "", "missing.env"},
		{"invalid manifest", "", "", "", "read saved image references"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeHost(t, `"image inspect")
TAG=`+label+"\n"+tc.inspect+`;;
"compose --project-name")
case "$*" in
 *"config --format json") test '`+tc.config+`' != fail; echo '`+tc.config+`';;
 *" build "*) args=$*; echo "${args##* build }" >built;;
esac;;`)
			d := composeDeployment{generated: true, Binding: compose.Binding{Project: "shop", Files: []string{"compose.yaml"}}, savedManifest: manifest}
			if tc.config != "" {
				d.Files = append(d.Files, "compose.override.yaml")
			}
			if tc.wantErr == "missing.env" {
				d.EnvFile = "missing.env"
				d.savedManifest = deploymentHeader + "services: {app: {environment: {DB_DRIVER: sqlite}}}"
			}
			r := deploymentRelease{Manifest: manifest, Apps: []string{"app", "jobs"}, work: &releaseWork{artifacts: map[string]artifact{"image-a": {Dockerfile: recipe}, "image-b": {Dockerfile: recipe}}}}
			if tc.name == "invalid manifest" {
				r.Manifest = "services: ["
			}
			err := r.repairImages(t.Context(), d, io.Discard)
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("repair: %v", err)
			}
			built, _ := os.ReadFile("built")
			if strings.TrimSpace(string(built)) != tc.build {
				t.Fatalf("rebuilt %q, want %q", built, tc.build)
			}
			if tc.name == "overridden" {
				log, _ := os.ReadFile("docker.log")
				if !strings.Contains(string(log), "-- registry:5000/team/app:latest worker:stable") {
					t.Fatalf("checked the wrong tags: %s", log)
				}
			}
		})
	}
}

// TestPendingUp restores the verified build before Compose can reuse a tag
// that moved during a failed migration or partial image promotion.
func TestPendingUp(t *testing.T) {
	for _, tc := range []struct {
		name          string
		pending, fail bool
	}{
		{"ordinary restart", false, false},
		{"failed deploy", true, false},
		{"rebuild failed", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := fakeHost(t, `"ps -a")
case "$4" in name=*) exit 0;; esac
echo '{"service":"app","state":"running","build":"AAAA"}';;
"compose --project-name")
test -f owner
echo "$*" >>changes
case "$*" in *" build app") test ! -f fail-build;; esac;;`)
			if tc.pending {
				h.record.Pending = &pendingRelease{Release: h.record.History.Active, Environment: h.record.Environment}
				writeFakeHost(t, h)
			}
			if tc.fail {
				if err := os.WriteFile("fail-build", nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			ctx := compose.WithDockerContext(t.Context(), "fixture")
			_, err := h.runtime(ctx, h.managedCommand([]string{"up", "app"}, true, true), io.Discard)
			if tc.fail && (err == nil || !strings.Contains(err.Error(), "rebuild the saved release")) || !tc.fail && err != nil {
				t.Fatalf("unexpected recovery result: %v", err)
			}
			calls, err := os.ReadFile("changes")
			build, up := strings.Index(string(calls), " build app\n"), strings.Index(string(calls), " up --detach --wait app\n")
			if err != nil || (build >= 0) != tc.pending || (up >= 0) == tc.fail || up >= 0 && build >= up {
				t.Fatalf("unexpected Compose order: %s, %v", calls, err)
			}
			if _, err := os.Stat("owner"); !os.IsNotExist(err) {
				t.Fatal("recovery stranded the deployment lock")
			}
		})
	}
}

// TestDeploymentTransfer lists portable build leftovers without consulting or deleting host recovery data.
func TestDeploymentTransfer(t *testing.T) {
	t.Chdir(t.TempDir())
	build := func(letter string) string { return "image-" + strings.Repeat(letter, 64) }
	current, active, previous, extra, ports := build("a"), build("b"), build("c"), build("d"), build("e")
	stack := newDeploymentStack("shop")
	for _, name := range []string{"app", "migrate_app", portProxyService, "db"} {
		stack.Services[name] = map[string]any{}
	}
	stack.setImage("app", "./"+current, "amd64")
	stack.setImage(portProxyService, "./"+ports, "amd64")
	p := deploymentPlan{deploymentStack: &stack}
	files := p.transferFiles()
	if !slices.Equal(files, []string{".env", "compose.yaml", "forj.deploy.yml", current, ports}) {
		t.Fatal(files)
	}
	p.override = true
	if !slices.Contains(p.transferFiles(), "compose.override.yaml") {
		t.Fatal("missing override")
	}
	if got := unreferencedBuilds(files); len(got) != 0 {
		t.Fatal(got)
	}
	for _, name := range []string{current, active, previous, ports, extra, "image-manual", "work"} {
		if err := os.MkdirAll(filepath.Join(deploymentDir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if got := unreferencedBuilds(files); !slices.Equal(got, []string{active, previous, extra}) {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(deploymentDir, extra)); err != nil {
		t.Fatal(err)
	}
}

// TestDeploymentImageRecovery exercises partial copies of an existing portable release.
func TestDeploymentImageRecovery(t *testing.T) {
	const base, app = "FROM scratch\nCOPY app /app\n", "test executable"
	recipe := imageRecipe(base, fmt.Sprintf("%x", sha256.Sum256([]byte(app))))
	dir := t.TempDir()
	image := fmt.Sprintf("./image-%x", sha256.Sum256([]byte(recipe+app)))
	target := filepath.Join(dir, image)
	if _, err := stageDeploymentImage(dir, dir, filepath.Join(dir, "missing"), base); !os.IsNotExist(err) {
		t.Fatalf("staging a missing binary: %v", err)
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	stage := func() error {
		t.Helper()
		src, err := os.MkdirTemp(dir, ".build-")
		if err != nil {
			t.Fatal(err)
		}
		binary := filepath.Join(src, "binary")
		write(binary, app)
		got, err := stageDeploymentImage(dir, src, binary, base)
		if err == nil && got != image {
			t.Fatalf("image name changed from %q to %q", image, got)
		}
		return err
	}
	if err := stage(); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(target, "notes"), "keep")
	for _, missing := range [][]string{nil, {"app"}, {"Dockerfile"}, {"Dockerfile", "app"}} {
		for _, name := range missing {
			if err := os.Remove(filepath.Join(target, name)); err != nil {
				t.Fatal(err)
			}
		}
		if err := stage(); err != nil {
			t.Fatalf("repair %v: %v", missing, err)
		}
		for name, want := range map[string]string{"app": app, "Dockerfile": recipe, "notes": "keep"} {
			if got, err := os.ReadFile(filepath.Join(target, name)); err != nil || string(got) != want {
				t.Fatalf("after restoring %v, %s = %q: %v", missing, name, got, err)
			}
		}
	}
	// A changed Dockerfile must block the repair before it adds a missing executable.
	dockerfile := filepath.Join(target, "Dockerfile")
	binary := filepath.Join(target, "app")
	write(dockerfile, "local edit")
	if err := os.Remove(binary); err != nil {
		t.Fatal(err)
	}
	if err := stage(); err == nil || !strings.Contains(err.Error(), "Move the directory aside") {
		t.Fatalf("expected a recovery instruction for a modified image, got %v", err)
	}
	if _, err := os.Stat(binary); !os.IsNotExist(err) {
		t.Fatalf("partially repaired a changed context: %v", err)
	}
	if got, err := os.ReadFile(dockerfile); err != nil || string(got) != "local edit" {
		t.Fatalf("lost a local edit: %q, %v", got, err)
	}
	write(dockerfile, recipe)
	write(binary, "")
	if err := stage(); err == nil || !strings.Contains(err.Error(), "nonempty regular file") {
		t.Fatalf("accepted a truncated executable: %v", err)
	}
}

// TestDeploymentImageConflicts keeps non-file entries and other directories out of a repair.
func TestDeploymentImageConflicts(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := deploymentImageName(dir, ""); !os.IsNotExist(err) {
		t.Fatalf("missing staging file: %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "Dockerfile"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := installDeploymentImage(t.TempDir(), dir); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("accepted a directory as a Dockerfile: %v", err)
	}
	dest := filepath.Join(dir, "occupied")
	if err := os.WriteFile(dest, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := installDeploymentImage(t.TempDir(), dest); err == nil || !strings.Contains(err.Error(), "image directory") {
		t.Fatalf("accepted a file as an image context: %v", err)
	}
	if got, err := os.ReadFile(dest); err != nil || string(got) != "keep" {
		t.Fatalf("overwrote the conflicting file: %q, %v", got, err)
	}
}
