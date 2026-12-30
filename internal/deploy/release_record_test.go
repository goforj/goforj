package deploy

import (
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
