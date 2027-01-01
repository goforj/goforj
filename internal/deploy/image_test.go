package deploy

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goforj.dev/internal/compose"
)

// TestReleaseImageNames reproduces the same implicit Compose tag in both
// target orders. Repeating an identical build must leave its image stable.
func TestReleaseImageNames(t *testing.T) {
	tags := make(map[string]bool)
	for _, pair := range [][2]string{{"shop-qa", "east-app"}, {"shop-qa-east", "app"}, {"shop-qa", portProxyService}} {
		stack := newDeploymentStack(pair[0])
		svc := pair[1]
		stack.Services[svc] = map[string]any{}
		for _, build := range []string{"./image-a", "./image-b"} {
			stack.setImage(svc, build, "arm64")
			service := stack.Services[svc]
			tag := service["image"].(string)
			if tags[tag] || tag != releaseImageName(stack.Name, svc, build) || service["pull_policy"] != "never" {
				t.Fatalf("ambiguous or pullable image for %s/%s: %v", stack.Name, svc, service)
			}
			tags[tag] = true
		}
	}
}

// TestReleaseArtifactIdentity models a retagged container with the expected
// Compose build label and an executable from a different deployment.
func TestReleaseArtifactIdentity(t *testing.T) {
	record := fixtureHostRecord()
	r := &record.History.Active
	build := strings.Repeat("a", 64)
	name := "image-" + build
	tag := releaseImageName(r.Project, "app", "./"+name)
	r.Manifest = deploymentHeader + fmt.Sprintf("services: {app: {build: ./%s, image: %s, labels: {dev.goforj.build: %s}}}", name, tag, build)
	r.ID = buildSetID(map[string]string{"app": build})
	saved := artifact{Binary: build, Dockerfile: imageRecipe("FROM scratch\n", build)}
	record.Artifacts[name] = saved
	before, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := record.validate(destination{project: r.Project, name: record.Target, module: record.Module}, r.Daemon); err != nil {
		t.Fatal(err)
	}
	after, err := json.Marshal(record)
	if err != nil || string(before) != string(after) || !slices.Equal(r.imageTags, []string{tag}) {
		t.Fatalf("record validation changed persisted data or lost a generated tag: %v", err)
	}
	for _, tc := range []struct{ label, state string }{
		{saved.imageLabel(), "current"}, {"", "unverified"}, {strings.Repeat("b", 64), "unverified"},
	} {
		raw := fmt.Sprintf(`{"service":"app","state":"running","build":"%s","artifact":"%s"}`, build, tc.label)
		services, err := deploymentServices(raw, r.Apps)
		if err != nil {
			t.Fatal(err)
		}
		status := deploymentStatus{Services: services}
		status.observeRelease(*r)
		trusted := tc.state == "current"
		if status.LiveState != tc.state || (status.LiveRelease != "") != trusted || (r.verifyServices(services) == nil) != trusted || matchesReleases(services, *r, *r) != trusted {
			t.Fatalf("wrong artifact decision for %q: status %s, live ID %s", tc.label, status.LiveState, status.LiveRelease)
		}
		var hint strings.Builder
		status.printRecovery(&hint, r.Apps)
		if strings.Contains(hint.String(), "forj use production up") == trusted {
			t.Fatalf("incorrect image repair hint: %q", hint.String())
		}
	}
}

// TestAppDisplayName keeps operator settings out of generated descriptors and
// gives a named App its own default when no display name is configured.
func TestAppDisplayName(t *testing.T) {
	writePreviewFixture(t, "cli, web_api, database_sqlite")
	settings := "APP_NAME=Shop\nINVOICES_APP_NAME='Shop Receivables'\n"
	if err := os.WriteFile("production.env", []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	plan, err := planTargetInputs(".", "production", nil, "production.env")
	if err != nil {
		t.Fatal(err)
	}
	for _, service := range []string{"app", "migrate_app", "invoices"} {
		name := strings.TrimPrefix(service, "migrate_")
		env := plan.Services[service]["environment"].(map[string]string)
		if env["FORJ_APP"] != name || !slices.Equal(plan.Services[service]["env_file"].([]string), []string{".env"}) {
			t.Fatalf("lost identity or settings for %s", service)
		}
		for key := range env {
			if key == "APP_NAME" || strings.HasSuffix(key, "_APP_NAME") {
				t.Errorf("%s overrides the production display name %s", service, key)
			}
		}
		if !strings.Contains(appDockerfile(name), fmt.Sprintf("\nENV APP_NAME=%q\n", name)) {
			t.Errorf("missing display name fallback for %s", name)
		}
	}
}

// TestSavedBuildOverrides keeps generated-image checks for an alias while
// letting a replacement Dockerfile define its own executable and labels.
func TestSavedBuildOverrides(t *testing.T) {
	for _, tc := range []struct {
		name, override  string
		custom, renamed bool
	}{
		{"environment", "environment: {REGION: test}", false, false},
		{"alias", "image: team/app:stable", false, true},
		{"context", "build: ./custom", true, false},
		{"renamed build", "image: team/app:stable, build: {context: ./custom}", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := fixtureHostRecord()
			r := &record.History.Active
			build := strings.Repeat("a", 64)
			name := "image-" + build
			tag := releaseImageName(r.Project, "app", "./"+name)
			r.Manifest = deploymentHeader + fmt.Sprintf("services: {app: {build: ./%s, image: %s, labels: {dev.goforj.build: %s}}}", name, tag, build)
			r.ID = buildSetID(map[string]string{"app": build})
			record.Artifacts[name] = artifact{Binary: build, Dockerfile: imageRecipe("FROM scratch\n", build)}
			record.Override = []byte("services: {app: {" + tc.override + "}}")
			if tc.custom {
				record.Files = overrideFiles{"custom/Dockerfile": {Data: []byte("FROM scratch\n")}}
			}
			if err := record.validate(destination{project: r.Project, name: record.Target, module: record.Module}, r.Daemon); err != nil {
				t.Fatal(err)
			}
			services := []serviceStatus{{Service: "app", State: "running", build: build}}
			if (r.verifyServices(services) == nil) != tc.custom || slices.Contains(r.imageTags, tag) == tc.renamed {
				t.Fatalf("unexpected verification or cleanup for %s", tc.override)
			}
			if tc.custom {
				if err := r.repairImages(t.Context(), composeDeployment{}, io.Discard); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// TestRetireImages preserves references shared with a rollback or an interrupted deployment.
func TestRetireImages(t *testing.T) {
	h := fakeHost(t, `"image rm") echo "$*" >>changes;;`)
	h.record.History.Active.imageTags = []string{"active"}
	h.record.History.Previous.imageTags = []string{"previous"}
	h.record.Pending = &pendingRelease{Release: deploymentRelease{releaseContext: releaseContext{imageTags: []string{"pending"}}}}
	kept := []string{"active", "previous", "pending"}
	h.retireImages(t.Context(), kept)
	h.retireImages(t.Context(), append(kept, "unused"))
	removed, err := os.ReadFile("changes")
	if err != nil || string(removed) != "image rm --no-prune unused\n" {
		t.Fatalf("wrong images retired: %s, %v", removed, err)
	}
}

// TestRecoverImageTags checks that an interrupted update cannot borrow a
// default image for an overridden service or rebuild its verified siblings.
func TestRecoverImageTags(t *testing.T) {
	const base = "FROM scratch\n"
	recipe := imageRecipe(base, "binary")
	label := strings.TrimSpace(strings.Split(recipe, "=")[1])
	if !validDockerID(label) || recipe == imageRecipe(base, "edited") || recipe == imageRecipe("FROM alpine\n", "binary") {
		t.Fatal("the image label must identify both runtime instructions and executable")
	}
	app := fmt.Sprintf("image-%x", sha256.Sum256([]byte(recipe+"app")))
	jobs := "image-" + strings.Repeat("b", 64)
	manifest := fmt.Sprintf("services: {app: {build: ./%s}, jobs: {build: ./%s}}", app, jobs)
	for _, tc := range []struct{ name, config, inspect, build, wantErr string }{
		{"verified", "", "echo shop-app:latest $TAG; echo shop-jobs:latest $TAG", "", ""},
		{"partial result", "", "echo shop-jobs:latest $TAG; exit 1", "app", ""},
		{"wrong rebuild", "", "echo shop-jobs:latest $TAG", "app", "rebuilt image for app does not match"},
		{"missing blob", "", "echo shop-app:latest $TAG", "", "failed verification"},
		{"unlabelled", "", "echo shop-app:latest; echo shop-jobs:latest $TAG", "app", ""},
		{"overridden", `{"services":{"app":{"image":"registry:5000/team/app"},"jobs":{"image":"worker:stable"}}}`,
			"echo shop-app:latest $TAG;echo registry:5000/team/app:latest wrong;echo worker:stable $TAG", "app", ""},
		{"conflicting override", `{"services":{"app":{"image":"shared"},"jobs":{"image":"shared"}}}`, "exit 1", "", "multiple saved builds use shared:latest"},
		{"bad config", "invalid", "exit 1", "", "read saved Compose images"},
		{"config command failed", "fail", "exit 1", "", "resolve saved Compose images"},
		{"missing build settings", "", "exit 1", "", "missing.env"},
		{"missing override settings", "{}", "exit 1", "", "missing.env"},
		{"invalid manifest", "", "", "", "read saved image references"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := fakeHost(t, `"image inspect")
TAG=`+label+`
if [ -f built ] && [ "$SCENARIO" != 'wrong rebuild' ]; then
  echo shop-app:latest $TAG
  echo registry:5000/team/app:latest $TAG
  exit 0
fi
`+tc.inspect+`;;
"compose --project-name")
case "$*" in
 *"config --format json") test '`+tc.config+`' != fail; echo '`+tc.config+`';;
 *" build "*) args=$*; echo "${args##* build }" >built;;
esac;;`)
			t.Setenv("SCENARIO", tc.name)
			d := composeDeployment{generated: true, Binding: compose.Binding{Project: "shop", Files: []string{"compose.yaml"}}, savedManifest: manifest}
			if tc.config != "" {
				d.Files = append(d.Files, "compose.override.yaml")
			}
			if tc.wantErr == "missing.env" {
				d.EnvFile = "missing.env"
				d.savedManifest = deploymentHeader + "services: {app: {environment: {DB_DRIVER: sqlite}}}"
			}
			saved := artifact{Dockerfile: recipe, Binary: fmt.Sprintf("%x", sha256.Sum256([]byte("app")))}
			r := deploymentRelease{Manifest: manifest, Apps: []string{"app", "jobs"}}
			r.work = &releaseWork{dir: t.TempDir(), store: h.store, artifacts: map[string]artifact{app: saved, jobs: saved}}
			if tc.name == "conflicting override" {
				r.work.artifacts[jobs] = artifact{Dockerfile: imageRecipe(base, "other")}
			}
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
			if _, err := os.Stat(filepath.Join(r.work.dir, jobs)); tc.name != "missing blob" && !os.IsNotExist(err) {
				t.Fatalf("downloaded a verified sibling: %v", err)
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

// TestManagedUpDownloads distinguishes verified reuse, explicit rebuilds and
// repairs. The Compose switch can be repeated or supplied as a boolean value.
func TestManagedUpDownloads(t *testing.T) {
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("app")))
	saved := artifact{Binary: digest, Dockerfile: imageRecipe("FROM scratch\n", digest)}
	name := fmt.Sprintf("image-%x", sha256.Sum256([]byte(saved.Dockerfile+"app")))
	tag := releaseImageName("shop-production", "app", "./"+name)
	for _, tc := range []struct {
		flags                string
		moved, fetch, repair bool
	}{
		{"", false, false, false},
		{"--build=false", false, false, false},
		{"--build", false, true, false},
		{"--build=true", false, true, false},
		{"--build=false --build", false, true, false},
		{"", true, true, true},
		{"--build=false", true, true, true},
		{"--build --build=0", true, true, true},
	} {
		t.Run(fmt.Sprintf("%s/moved=%t", tc.flags, tc.moved), func(t *testing.T) {
			h := fakeHost(t, `"ps -a")
case "$4" in name=*) exit 0;; esac
echo '{"service":"app","state":"running","build":"AAAA"}';;
"image inspect")
if [ "$MOVED" = true ] && [ ! -f built ]; then echo "$TAG wrong";else echo "$TAG $LABEL";fi;;
"compose --project-name")
case "$*" in *" build app") : >built;; esac;;`)
			t.Setenv("MOVED", fmt.Sprint(tc.moved))
			t.Setenv("TAG", tag)
			t.Setenv("LABEL", saved.imageLabel())
			r := &h.record.History.Active
			r.Manifest = deploymentHeader + fmt.Sprintf("services: {app: {build: ./%s, image: %s, labels: {dev.goforj.build: %s}}}", name, tag, strings.Repeat("a", 64))
			h.record.Artifacts = map[string]artifact{name: saved}
			writeFakeHost(t, h)
			args := append([]string{"up", "app"}, strings.Fields(tc.flags)...)
			_, err := h.runtime(compose.WithDockerContext(t.Context(), "fixture"), h.managedCommand(args, true, true), io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			calls, err := os.ReadFile("docker.log")
			if err != nil {
				t.Fatal(err)
			}
			log := string(calls)
			fetched := strings.Contains(log, `dd iflag=fullblock if="$p"`)
			repaired := strings.Contains(log, " build app\n")
			if fetched != tc.fetch || repaired != tc.repair || !strings.Contains(log, " up --detach --wait app") {
				t.Fatalf("got fetch=%t repair=%t; expected fetch=%t repair=%t and up", fetched, repaired, tc.fetch, tc.repair)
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
			if err != nil || build < 0 || (up >= 0) == tc.fail || up >= 0 && build >= up {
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
