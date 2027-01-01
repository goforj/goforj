package deploy

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixtureHostRecord supplies only host-owned settings and immutable build references.
func fixtureHostRecord() hostRecord {
	digest := strings.Repeat("a", 64)
	r := deploymentRelease{
		ID: digest, Project: "shop", Daemon: "daemon", Apps: []string{"app"},
		Manifest: deploymentHeader + "services: {app: {build: ./image-" + digest + "}}\n",
		Binding:  deploymentHeader + "project: shop\nfiles: [compose.yaml]\nenv_file: .env\napps: {app: {service: app, binary: /app}}\n",
	}
	return hostRecord{
		Version: 1, Project: r.Project, Target: "production", Module: "example.com/shop", Daemon: r.Daemon,
		History: deploymentHistory{Active: r}, Environment: []byte("KEY=value"),
		Artifacts: map[string]artifact{"image-" + digest: {Binary: digest, Dockerfile: "FROM scratch"}},
	}
}

// fixtureHTTPRecord adds a routable App to the host fixture without Docker or SSH.
func fixtureHTTPRecord() hostRecord {
	s := fixtureHostRecord()
	build := strings.Repeat("a", 64)
	s.History.Active.Manifest = deploymentHeader + "name: shop\nservices:\n  app:\n    build: ./image-" + build + "\n    labels:\n      dev.goforj.build: " + build + "\n    environment: {API_HTTP_PORT: '3000'}\n"
	return s
}

// TestHostRecordValidation rejects corrupt or redirected host state before it can choose local paths or a daemon.
func TestHostRecordValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*hostRecord)
		want string
	}{
		{"valid", func(*hostRecord) {}, ""},
		{"target collision", func(s *hostRecord) { s.Target = "other-production" }, "different target or Go module"},
		{"project collision", func(s *hostRecord) { s.Module = "example.com/another-shop" }, "different target or Go module"},
		{"version", func(s *hostRecord) { s.Version++ }, "does not match"},
		{"project", func(s *hostRecord) { s.Project = "other" }, "does not match"},
		{"daemon", func(s *hostRecord) { s.Daemon = "other" }, "does not match"},
		{"missing daemon", func(s *hostRecord) { s.Daemon = "" }, "does not match"},
		{"missing artifacts", func(s *hostRecord) { s.Artifacts = nil }, "does not match"},
		{"empty history", func(s *hostRecord) { s.History = deploymentHistory{} }, "no active or pending"},
		{"withdrawn ports", func(s *hostRecord) {
			s.PortsWithdrawn = true
			s.History.Active.Publish = "9000:app:3000/tcp"
		}, "still publishes withdrawn ports"},
		{"missing settings", func(s *hostRecord) { s.Environment = nil }, "missing production settings"},
		{"release project", func(s *hostRecord) { s.History.Active.Project = "other" }, "invalid saved release"},
		{"release daemon", func(s *hostRecord) { s.History.Active.Daemon = "other" }, "invalid saved release"},
		{"release ID", func(s *hostRecord) { s.History.Active.ID = "invalid" }, "invalid saved release"},
		{"manifest ownership", func(s *hostRecord) { s.History.Active.Manifest = "services: {}" }, "invalid saved release"},
		{"binding ownership", func(s *hostRecord) { s.History.Active.Binding = "project: shop" }, "invalid saved release"},
		{"binding syntax", func(s *hostRecord) { s.History.Active.Binding += "files: [" }, "invalid saved Compose binding"},
		{"binding project", func(s *hostRecord) {
			s.History.Active.Binding = strings.Replace(s.History.Active.Binding, "project: shop", "project: other", 1)
		}, "invalid saved Compose binding"},
		{"binding host", func(s *hostRecord) { s.History.Active.Binding += "host: docker@other.test\n" }, "invalid saved Compose binding"},
		{"binding settings path", func(s *hostRecord) {
			s.History.Active.Binding = strings.Replace(s.History.Active.Binding, "env_file: .env", "env_file: /tmp/other.env", 1)
		}, "invalid saved Compose binding"},
		{"binding files", func(s *hostRecord) {
			s.History.Active.Binding = strings.Replace(s.History.Active.Binding, "[compose.yaml]", "[../compose.yaml]", 1)
		}, "invalid saved Compose binding"},
		{"binding App", func(s *hostRecord) {
			s.History.Active.Binding = strings.Replace(s.History.Active.Binding, "binary: /app", "binary: app", 1)
		}, "absolute binary path"},
		{"manifest syntax", func(s *hostRecord) { s.History.Active.Manifest += "services: [" }, "read saved build references"},
		{"unsafe build path", func(s *hostRecord) {
			s.History.Active.Manifest = deploymentHeader + "services: {app: {build: ../outside}}"
		}, "invalid saved build reference"},
		{"missing artifact", func(s *hostRecord) { clear(s.Artifacts) }, "missing saved build reference"},
		{"invalid artifact digest", func(s *hostRecord) {
			s.Artifacts["image-"+strings.Repeat("a", 64)] = artifact{Binary: "bad", Dockerfile: "FROM scratch"}
		}, "missing saved build reference"},
		{"missing Dockerfile", func(s *hostRecord) {
			s.Artifacts["image-"+strings.Repeat("a", 64)] = artifact{Binary: strings.Repeat("a", 64)}
		}, "missing saved build reference"},
		{"previous release", func(s *hostRecord) { s.History.Previous = s.History.Active; s.History.Previous.ID = "bad" }, "invalid saved release"},
		{"pending release", func(s *hostRecord) {
			s.Pending = &pendingRelease{Release: s.History.Active, Environment: []byte("KEY=next")}
			s.Pending.Release.ID = "bad"
		}, "invalid saved release"},
		{"pending missing release", func(s *hostRecord) { s.Pending = &pendingRelease{Environment: []byte("KEY=next")} }, "invalid pending release"},
		{"pending missing settings", func(s *hostRecord) { s.Pending = &pendingRelease{Release: s.History.Active} }, "invalid pending release"},
		{"withdraw during rollback", func(s *hostRecord) {
			s.Pending = &pendingRelease{Release: s.History.Active, Environment: s.Environment, WithdrawPorts: true, Rollback: true}
		}, "invalid request to withdraw"},
		{"publish while withdrawing", func(s *hostRecord) {
			s.Pending = &pendingRelease{Release: s.History.Active, Environment: s.Environment, WithdrawPorts: true}
			s.Pending.Release.Publish = "8443:app:3000/tcp"
		}, "invalid request to withdraw"},
		{"pending first release", func(s *hostRecord) {
			s.Pending = &pendingRelease{Release: s.History.Active, Environment: s.Environment}
			s.History = deploymentHistory{}
			s.Environment = nil
		}, ""},
		{"binding override", func(s *hostRecord) {
			s.History.Active.Binding = strings.Replace(s.History.Active.Binding, "[compose.yaml]", "[compose.yaml, compose.override.yaml]", 1)
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := fixtureHostRecord()
			tc.edit(&record)
			err := record.validate(destination{project: "shop", name: "production", module: "example.com/shop"}, "daemon")
			if (err != nil) != (tc.want != "") || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("validate: %v, want %q", err, tc.want)
			}
		})
	}
}

// TestHostRecordDependencies checks stored descriptors without consulting
// the next operator's files or trusting the integrity of a host-side path.
func TestHostRecordDependencies(t *testing.T) {
	for _, spec := range []string{
		"secrets: {config: {file: /outside}}",
		"configs: {config: {file: '../outside'}}",
		"services: {extra: {env_file: customer.env}}",
		"services: {extra: {label_file: /outside}}",
		"services: {extra: {build: ./unknown}}",
		"services: {extra: {build: {context: ./config, ssh: [default]}}}",
		"services: {extra: {credential_spec: {file: local}}}",
		"services: {extra: {extends: {file: local}}}",
		"services: {extra: {develop: {watch: []}}}",
		"services: {extra: {env_file: '$LOCAL'}}",
		"services: {}\n---\ninclude: another.yaml",
		"include: another.yaml",
	} {
		t.Run(spec, func(t *testing.T) {
			state := fixtureHostRecord()
			state.Override = []byte(spec)
			if err := state.validate(destination{project: "shop", name: "production", module: "example.com/shop"}, "daemon"); err == nil {
				t.Fatal("invalid active override accepted")
			}
			state.Pending = &pendingRelease{Release: state.History.Active, Environment: state.Environment, Override: state.Override}
			state.Override = nil
			if err := state.validate(destination{project: "shop", name: "production", module: "example.com/shop"}, "daemon"); err == nil {
				t.Fatal("invalid pending override accepted")
			}
			state.Pending = nil
			state.History.Active.Manifest += "\n" + spec
			if err := state.validate(destination{project: "shop", name: "production", module: "example.com/shop"}, "daemon"); err == nil {
				t.Fatal("invalid host manifest accepted")
			}
		})
	}
	state := fixtureHostRecord()
	state.Override = []byte("services: {app: {env_file: operator.env}}")
	state.Files = overrideFiles{"operator.env": {Data: []byte("VALUE=host")}}
	if err := state.validate(destination{project: "shop", name: "production", module: "example.com/shop"}, "daemon"); err != nil {
		t.Fatal(err)
	}
	first := settingsDigest(state.Environment, state.Override, state.Files)
	state.Files["operator.env"] = overrideFile{Data: []byte("VALUE=changed")}
	if first == settingsDigest(state.Environment, state.Override, state.Files) {
		t.Fatal("changed dependency kept the original settings identity")
	}
}

// TestReleaseContextPublication keeps a bad pending release from partially
// replacing the evidence used to inspect the current and previous builds.
func TestReleaseContextPublication(t *testing.T) {
	record := fixtureHTTPRecord()
	record.Target = "stage-east"
	record.History.Previous = record.History.Active
	record.Pending = &pendingRelease{
		Release: record.History.Active, Environment: []byte("KEY=next"),
		Override: []byte("services: {app: {image: example:next}}"),
	}
	d := destination{project: record.Project, name: record.Target, module: record.Module}
	releases := []*deploymentRelease{&record.History.Active, &record.History.Previous, &record.Pending.Release}
	work := &releaseWork{dir: "private-workspace"}
	for _, r := range releases {
		r.releaseContext = releaseContext{target: "old", work: work, imageTags: []string{"stale"}}
	}
	record.Pending.Release.Binding = "invalid"
	if err := record.validate(d, record.Daemon); err == nil {
		t.Fatal("accepted an invalid pending binding")
	}
	for _, r := range releases {
		if r.target != "old" || r.view != nil || r.artifactLabels != nil || r.overrides != nil {
			t.Fatal("published a partially validated context")
		}
	}
	record.Pending.Release.Binding = record.History.Active.Binding
	before, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := record.validate(d, record.Daemon); err != nil {
		t.Fatal(err)
	}
	for _, r := range releases {
		if r.target != d.name || r.view == nil || r.work != work || len(r.imageTags) != 0 || r.artifactLabels == nil {
			t.Fatal("release inherited stale evidence or lost its target or workspace")
		}
		if r.overrides["app"].image != (r == &record.Pending.Release) {
			t.Fatal("pending image override crossed the release boundary")
		}
	}
	after, err := json.Marshal(record)
	if err != nil || !bytes.Equal(before, after) || bytes.Contains(after, []byte("private-workspace")) {
		t.Fatalf("command state escaped into the saved record: %v", err)
	}
}

// TestReleaseViewIsolation verifies that status and mutation commands can
// share parsed files without changing saved state or each other's inputs.
func TestReleaseViewIsolation(t *testing.T) {
	record := fixtureHTTPRecord()
	record.History.Active.Binding += "migrations: [migrate_app]\n"
	before, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	d := destination{project: record.Project, name: record.Target, module: record.Module}
	if err := record.validate(d, record.Daemon); err != nil {
		t.Fatal(err)
	}
	r := record.History.Active
	if r.view == nil {
		t.Fatal("validated release lacks a parsed view")
	}
	first, err := r.composeBinding("one")
	if err != nil {
		t.Fatal(err)
	}
	first.Files[0] = "one.yaml"
	first.Migrations[0] = "one"
	delete(first.Apps, "app")
	second, err := r.parsedBinding()
	if err != nil || second.Host != "" || second.Files[0] != "compose.yaml" || second.Migrations[0] != "migrate_app" || second.Apps["app"].Binary != "/app" {
		t.Fatalf("shared binding was modified: %+v, %v", second, err)
	}
	stack, err := r.ingressStack()
	if err != nil {
		t.Fatal(err)
	}
	stack.Services["app"]["environment"].(map[string]string)["API_HTTP_PORT"] = "4000"
	manifest, err := r.parsedManifest()
	if err != nil || manifest.Services["app"].Environment["API_HTTP_PORT"] != "3000" {
		t.Fatal("routing edits changed the saved release")
	}
	after, err := json.Marshal(record)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("loading a release changed its wire format: %v", err)
	}

	r.Binding = "bad: ["
	r.Manifest = "services: ["
	if _, err := r.parsedBinding(); err == nil {
		t.Fatal("trusted stale binding after replacing its source")
	}
	if _, err := r.parsedManifest(); err == nil {
		t.Fatal("trusted stale manifest after replacing its source")
	}
}

// TestReleasePublication keeps the previous snapshot available until the host
// confirms a change, even when the new services already passed readiness.
func TestReleasePublication(t *testing.T) {
	h := fakeHost(t, "")
	if err := os.WriteFile("owner", []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	candidate := h.record.History.Active
	candidate.Revision = strings.Repeat("a", 40)
	h.record.Pending = &pendingRelease{Release: candidate, Environment: h.record.Environment}
	writeFakeHost(t, h)
	before := h.snapshot
	checkPending := func() {
		t.Helper()
		data, err := json.Marshal(h.record)
		if err != nil || h.snapshot != before || sha256.Sum256(data) != before {
			t.Fatalf("failed save changed the last confirmed record: %v", err)
		}
	}
	invalid := h.record
	invalid.Daemon = "other"
	if err := h.save(t.Context(), invalid); err == nil {
		t.Fatal("published a different daemon")
	}
	checkPending()
	t.Setenv("FORJ_FAKE_SAVE_FAIL", "1")
	if err := h.finish(t.Context()); !errors.Is(err, errDeploymentResultUnconfirmed) {
		t.Fatalf("lost the recovery signal after activation: %v", err)
	}
	checkPending()
	t.Setenv("FORJ_FAKE_SAVE_FAIL", "")
	if err := h.finish(t.Context()); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(h.record)
	if err != nil || h.record.Pending != nil || h.record.History.Active.Revision != candidate.Revision || h.snapshot == before || h.snapshot != sha256.Sum256(data) {
		t.Fatalf("confirmed release and snapshot diverged: %v", err)
	}
}

// TestRetainBuildsInvalidHistory keeps the complete index when the previous
// release cannot be inspected for rollback dependencies.
func TestRetainBuildsInvalidHistory(t *testing.T) {
	s := fixtureHostRecord()
	s.History.Previous = s.History.Active
	s.History.Previous.Manifest = "services: ["
	s.Artifacts["previous"] = artifact{Binary: "keep"}
	if err := s.retainBuilds(); err == nil || s.Artifacts["previous"].Binary != "keep" {
		t.Fatalf("pruned an unverified release: %v", err)
	}
	h := fakeHost(t, "")
	h.record.Pending = &pendingRelease{Release: s.History.Previous}
	if err := h.finish(t.Context()); !errors.Is(err, errDeploymentResultUnconfirmed) || h.record.Pending == nil {
		t.Fatalf("invalid candidate replaced pending state: %v", err)
	}
}

// TestLostPublicationResponse proves a saved change survives a lost Docker
// response and prevents a stale operator from writing over that change.
func TestLostPublicationResponse(t *testing.T) {
	h := fakeHost(t, `"start --attach") /bin/cat >host.state; exit 1;;`)
	before := h.snapshot
	next := h.record
	next.Withdrawn = true
	if err := h.save(t.Context(), next); err == nil || h.record.Withdrawn || h.snapshot != before {
		t.Fatalf("lost response reported as confirmed: %v", err)
	}
	if err := h.checkLockedState(t.Context()); err == nil || !strings.Contains(err.Error(), "another operator") {
		t.Fatalf("stale record could overwrite host: %v", err)
	}
	_, fresh, err := h.destination.open(t.Context())
	if err != nil || !fresh.record.Withdrawn || fresh.snapshot == before {
		t.Fatalf("new operator could not recover the saved state: %v", err)
	}
}

// TestPruneAfterPublication keeps a confirmed release active even when
// Docker fails to reclaim unreferenced builds after a successful save.
func TestPruneAfterPublication(t *testing.T) {
	h := fakeHost(t, `"start --attach")
 if test -e saved; then : >prune-failed; exit 1; fi
 /bin/cat >host.state; : >saved; exit 0;;`)
	h.record.Artifacts["unused"] = artifact{Binary: strings.Repeat("c", 64)}
	h.record.Pending = &pendingRelease{Release: h.record.History.Active, Environment: h.record.Environment}
	writeFakeHost(t, h)
	if err := h.finish(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("prune-failed"); err != nil {
		t.Fatal("fixture did not reach cleanup")
	}
	_, fresh, err := h.destination.open(t.Context())
	if err != nil || fresh.record.Pending != nil || len(fresh.record.Artifacts) != 1 || fresh.snapshot != h.snapshot {
		t.Fatalf("cleanup invalidated the saved release: %v", err)
	}
}

// TestStagePublicationFailure protects an earlier operator's pending release
// when the build upload succeeds but the state write fails.
func TestStagePublicationFailure(t *testing.T) {
	h := fakeHost(t, `"run --rm") if test ! -f uploaded; then /bin/cat; fi; exit 0;;
"start --attach")
 if test ! -f uploaded; then /bin/cat >uploaded; exit 0; fi
 test "$FORJ_FAKE_SAVE_FAIL" != 1
 /bin/cat >host.state; exit 0;;`)
	prior := &pendingRelease{Release: h.record.History.Active, Environment: h.record.Environment}
	h.record.Pending = prior
	writeFakeHost(t, h)
	before := h.snapshot
	if err := h.workingFiles(); err != nil {
		t.Fatal(err)
	}
	defer h.work.close()
	candidate := h.record.History.Active
	candidate.Revision = strings.Repeat("b", 40)
	image := "image-" + strings.Repeat("c", 64)
	for old := range h.record.Artifacts {
		candidate.Manifest = strings.Replace(candidate.Manifest, old, image, 1)
	}
	dir := filepath.Join(h.work.dir, image)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for file, data := range map[string]string{"app": "new build", "Dockerfile": "FROM scratch\n"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("FORJ_FAKE_SAVE_FAIL", "1")
	err := h.stage(t.Context(), pendingRelease{Release: candidate})
	if err == nil || !strings.Contains(err.Error(), "write deployment state") {
		t.Fatalf("expected publication failure after upload: %v", err)
	}
	if uploaded, err := os.ReadFile("uploaded"); err != nil || string(uploaded) != "new build" {
		t.Fatalf("upload: %q, %v", uploaded, err)
	}
	if h.record.Pending != prior || len(h.record.Artifacts) != 1 || h.snapshot != before {
		t.Fatal("failed stage replaced the prior pending release or its artifacts")
	}
	t.Setenv("FORJ_FAKE_SAVE_FAIL", "")
	if err := h.stage(t.Context(), pendingRelease{Release: candidate}); err != nil {
		t.Fatal(err)
	}
	if h.record.Pending.Release.Revision != candidate.Revision || h.record.Artifacts[image].Binary == "" || h.snapshot == before {
		t.Fatal("successful retry did not publish the new revision and its build")
	}
}
