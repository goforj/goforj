package targets

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// setupProject isolates both the shared configuration and the user's private selection.
func setupProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("FORJ_CONFIG_DIR", filepath.Join(t.TempDir(), "user"))
	return root
}

// writeConfig creates a shared deployment configuration for a validation case.
func writeConfig(t *testing.T, data string) {
	t.Helper()
	if err := os.WriteFile("deploy.yaml", []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
}

// TestLoad validates explicit endpoints and both managed and external routing.
func TestLoad(t *testing.T) {
	setupProject(t)
	cfg, err := Load()
	if err != nil || len(cfg.Targets) != 0 {
		t.Fatalf("absent config = %+v, %v", cfg, err)
	}
	writeConfig(t, "# shared destinations\ntargets:\n  production:\n    host: deploy@host:2222\n    domain: shop.example.com\n    ingress: loopback\n    publish: ['9000:7000', '9001:game:7000/udp']\n  staging:\n    context: default\n    ingress: external\n")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Targets) != 2 || cfg.Targets["production"].Host != "deploy@host:2222" || cfg.Targets["staging"].Context != "default" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

// TestLoadRejectsAmbiguity prevents configuration mistakes from silently changing a destination.
func TestLoadRejectsAmbiguity(t *testing.T) {
	cases := map[string]string{
		"empty":                    "",
		"sequence root":            "[]",
		"unknown root":             "target: {}",
		"duplicate root":           "targets: {}\ntargets: {}",
		"duplicate target":         "targets: {prod: {host: one}, prod: {host: two}}",
		"duplicate field":          "targets: {prod: {host: one, host: two}}",
		"extra document":           "targets: {}\n---\ntargets: {}",
		"empty extra document":     "targets: {}\n---\n",
		"malformed extra document": "targets: {}\n---\n[",
		"null targets":             "targets:",
		"unknown field":            "targets: {prod: {host: one, hostname: two}}",
		"missing endpoint":         "targets: {prod: {domain: shop.example.com}}",
		"null target":              "targets: {prod: null}",
		"numeric scalar":           "targets: {prod: {host: 123}}",
		"null field":               "targets: {prod: {host: one, context: null}}",
		"boolean key":              "targets: {true: {host: one}}",
		"alias":                    "targets: {prod: &dest {host: one}, stage: *dest}",
		"merge":                    "targets: {prod: {<<: {host: one}}}",
		"invalid syntax":           "targets: [",
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			setupProject(t)
			writeConfig(t, data)
			if _, err := Load(); err == nil {
				t.Fatal("accepted invalid configuration")
			}
		})
	}
}

// TestValidateName reserves local and excludes names that escape Compose or filesystem boundaries.
func TestValidateName(t *testing.T) {
	for _, name := range []string{"production", "stage-2", "preview_3", "0", strings.Repeat("a", 63)} {
		if err := ValidateName(name); err != nil {
			t.Errorf("valid %q: %v", name, err)
		}
	}
	for _, name := range []string{"", "local", "Production", "../prod", "-prod", "_prod", "prod/a", "prod\n", strings.Repeat("a", 64)} {
		if err := ValidateName(name); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
}

// TestTargetValidation covers every routing validation branch without contacting Docker.
func TestTargetValidation(t *testing.T) {
	cases := map[string]Target{
		"reserved name":         {Host: "one"},
		"missing transport":     {},
		"two transports":        {Host: "one", Context: "default"},
		"invalid context":       {Context: "../prod"},
		"long context":          {Context: strings.Repeat("a", 256)},
		"invalid SSH":           {Host: "-option"},
		"invalid port":          {Host: "host:0"},
		"shared URI":            {Host: "tcp://host:2375"},
		"invalid ingress":       {Host: "one", Ingress: "pooled"},
		"external domain":       {Host: "one", Domain: "shop.example.com", Ingress: "external"},
		"domain scheme":         {Host: "one", Domain: "https://shop.example.com"},
		"short domain":          {Host: "one", Domain: "localhost"},
		"IP domain":             {Host: "one", Domain: "127.0.0.1"},
		"long domain":           {Host: "one", Domain: strings.Repeat("a", 254) + ".com"},
		"long label":            {Host: "one", Domain: strings.Repeat("a", 64) + ".com"},
		"empty label":           {Host: "one", Domain: "shop..com"},
		"bad protocol":          {Host: "one", Publish: []string{"9000:7000/http"}},
		"too many parts":        {Host: "one", Publish: []string{"1:2:3:4"}},
		"no port":               {Host: "one", Publish: []string{""}},
		"zero port":             {Host: "one", Publish: []string{"0:7000"}},
		"large port":            {Host: "one", Publish: []string{"65536:7000"}},
		"port formatting":       {Host: "one", Publish: []string{"09000:7000"}},
		"target port":           {Host: "one", Publish: []string{"9000:no"}},
		"reserved port":         {Host: "one", Publish: []string{"80:7000"}},
		"reserved TLS port":     {Host: "one", Publish: []string{"443:7000"}},
		"reserved admin port":   {Host: "one", Publish: []string{"18081:7000"}},
		"bad app":               {Host: "one", Publish: []string{"9000:../app:7000"}},
		"long app":              {Host: "one", Publish: []string{"9000:" + strings.Repeat("a", 129) + ":7000"}},
		"unsafe app underscore": {Host: "one", Publish: []string{"9000:game_server:7000"}},
		"unsafe app separator":  {Host: "one", Publish: []string{"9000:game--server:7000"}},
		"localhost app":         {Host: "one", Publish: []string{"9000:localhost:7000"}},
		"duplicate listener":    {Host: "one", Publish: []string{"9000:7000", "9000:game:7001/tcp"}},
		"mixed none":            {Host: "one", Publish: []string{"none", "9000"}},
	}
	for name, target := range cases {
		t.Run(name, func(t *testing.T) {
			key := "prod"
			if name == "reserved name" {
				key = "local"
			}
			if err := validateTarget(key, target); err == nil {
				t.Fatalf("accepted invalid target %+v", target)
			}
		})
	}
	for _, target := range []Target{{Host: "one"}, {Context: "default"}, {Host: "one", Domain: "Shop.example.com."}, {Host: "one", Publish: []string{"none"}}, {Host: "one", Publish: []string{"9000", "9000:7000/udp"}}} {
		if err := validateTarget("prod", target); err != nil {
			t.Errorf("valid target %+v: %v", target, err)
		}
	}
}

// TestSavePreservesExistingSettings checks stale snapshots, idempotence and conflicting additions.
func TestSavePreservesExistingSettings(t *testing.T) {
	setupProject(t)
	writeConfig(t, "# team destinations\ntargets:\n  # keep this destination\n  production: {host: 'deploy@host'} # production comment\n")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Save("staging", Target{Context: "default"}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Save("preview", Target{Host: "preview"}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile("deploy.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, comment := range []string{"# team destinations", "# keep this destination", "# production comment", "'deploy@host'"} {
		if !strings.Contains(string(before), comment) {
			t.Errorf("lost %q in %s", comment, before)
		}
	}
	if err := cfg.Save("production", Target{Host: "deploy@host", Publish: []string{}}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Save("production", Target{Host: "other"}); err == nil {
		t.Fatal("overwrote conflicting destination")
	}
	after, err := os.ReadFile("deploy.yaml")
	if err != nil || string(before) != string(after) {
		t.Fatalf("conflict or idempotence changed file: %v", err)
	}
	loaded, err := Load()
	if err != nil || len(loaded.Targets) != 3 {
		t.Fatalf("saved config %+v, %v", loaded, err)
	}
}

// TestSaveNewAndInvalid covers creation, blocked storage and invalid existing files.
func TestSaveNewAndInvalid(t *testing.T) {
	setupProject(t)
	cfg := Config{}
	if err := cfg.Save("prod", Target{Host: "one"}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Save("local", Target{Host: "one"}); err == nil {
		t.Fatal("saved reserved target")
	}
	if err := os.RemoveAll("_data"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("_data", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Save("stage", Target{Host: "one"}); err == nil {
		t.Fatal("ignored blocked lock storage")
	}
	if err := os.Remove("_data"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join("_data", "forj", "deploy-targets.lock"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Save("stage", Target{Host: "one"}); err == nil {
		t.Fatal("ignored invalid lock file")
	}
	if err := os.RemoveAll("_data"); err != nil {
		t.Fatal(err)
	}
	writeConfig(t, "unknown: {}")
	if err := cfg.Save("stage", Target{Host: "one"}); err == nil {
		t.Fatal("replaced invalid config")
	}
	writeConfig(t, "{}")
	if err := cfg.Save("stage", Target{Host: "one"}); err != nil {
		t.Fatal(err)
	}
}

// TestSelectionLifecycle checks private persistence, clearing and isolation across checkouts.
func TestSelectionLifecycle(t *testing.T) {
	root := setupProject(t)
	if got, err := Active(); err != nil || got != (Selection{}) {
		t.Fatalf("absent: %+v %v", got, err)
	}
	want := Selection{Name: "prod", Project: "shop-prod", Host: "deploy@one", Daemon: "daemon-a"}
	if err := Select(want); err != nil {
		t.Fatal(err)
	}
	if got, err := Active(); err != nil || got != want {
		t.Fatalf("selection: %+v %v", got, err)
	}
	path, err := selectionPath()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		path string
		mode os.FileMode
	}{{path, 0600}, {filepath.Dir(path), 0700}} {
		info, err := os.Stat(item.path)
		if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != item.mode) {
			t.Fatalf("permissions %s: %v %v", item.path, info, err)
		}
	}
	other := t.TempDir()
	t.Chdir(other)
	if got, err := Active(); err != nil || got != (Selection{}) {
		t.Fatalf("cross-checkout bleed: %+v %v", got, err)
	}
	t.Chdir(root)
	t.Run("symlink alias", func(t *testing.T) {
		alias := filepath.Join(t.TempDir(), "alias")
		makeSymlink(t, root, alias)
		t.Chdir(alias)
		if got, err := Active(); err != nil || got != want {
			t.Fatalf("symlink alias: %+v %v", got, err)
		}
	})
	for _, name := range []string{"local", ""} {
		if err := Select(Selection{Name: name}); err != nil {
			t.Fatal(err)
		}
		if got, err := Active(); err != nil || got != (Selection{}) {
			t.Fatalf("cleared: %+v %v", got, err)
		}
	}
}

// TestSelectionTransport accepts explicit Docker transports and refuses endpoints carrying secrets.
func TestSelectionTransport(t *testing.T) {
	setupProject(t)
	valid := []Selection{
		{Name: "prod", Project: "shop-prod", Context: "default", Daemon: "id"},
		{Name: "prod", Project: "shop-prod", Context: "desktop-linux", Daemon: "id"},
	}
	for _, host := range []string{"deploy@host:2222", "ssh://deploy@host:2222", "tcp://host:2375", "tcp://[::1]:2376", "unix:///var/run/docker.sock", "npipe:////./pipe/docker_engine"} {
		valid = append(valid, Selection{Name: "prod", Project: "shop-prod", Host: host, Daemon: "id"})
	}
	for _, want := range valid {
		if err := Select(want); err != nil {
			t.Errorf("valid %+v: %v", want, err)
			continue
		}
		if got, err := Active(); err != nil || got != want {
			t.Errorf("got %+v %v, want %+v", got, err, want)
		}
	}
	for _, host := range []string{"ssh://user:secret@host", "tcp://user@host:2375", "tcp://host:2375?token=secret", "tcp://host:2375#secret", "tcp://host", "tcp://host:0", "tcp://:2375", "tcp://host:2375/path", "tcp://host:2375\n", "ssh://host/path", "ssh://-option", "unix://host/path", "unix:///", "unix:relative", "https://host:2376", "://%"} {
		if err := Select(Selection{Name: "prod", Project: "shop-prod", Host: host, Daemon: "id"}); err == nil {
			t.Errorf("accepted unsafe endpoint %q", host)
		}
	}
	for _, selection := range []Selection{{Name: "prod", Project: "shop-prod", Binding: "../shop.yml", Host: "host", Daemon: "id"}, {Name: "prod", Host: "host", Daemon: "id"}, {Name: "prod", Project: "shop-prod", Host: "host"}, {Name: "prod", Project: "shop-prod", Host: "host", Daemon: " \n"}, {Name: "prod", Project: "shop-prod", Daemon: "id"}, {Name: "prod", Project: "shop-prod", Host: "host", Context: "default", Daemon: "id"}, {Name: "../prod", Host: "host", Daemon: "id"}} {
		if err := Select(selection); err == nil {
			t.Errorf("accepted invalid selection %+v", selection)
		}
	}
}

// TestActiveRejectsCorruption keeps malformed private state from falling back to local Docker.
func TestActiveRejectsCorruption(t *testing.T) {
	setupProject(t)
	if err := Select(Selection{Name: "prod", Project: "shop-prod", Context: "default", Daemon: "id"}); err != nil {
		t.Fatal(err)
	}
	path, err := selectionPath()
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{"", "name: prod\ncontext: default", "name: prod\nhost: host\ndaemon: id\nunknown: true", "name: prod\nname: stage\nhost: host\ndaemon: id", "name: local\nhost: host\ndaemon: id", "name: prod\nhost: host\ndaemon: id\n---\n{}"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := Active(); err == nil || got != (Selection{}) {
			t.Errorf("accepted corrupt selection %q: %+v %v", data, got, err)
		}
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := Active(); err == nil {
			t.Fatal("accepted public selection file")
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	makeSymlink(t, filepath.Join(t.TempDir(), "missing"), path)
	if _, err := Active(); err == nil {
		t.Fatal("accepted symlink selection")
	}
}

// TestConfigDirectory checks the override contract and the operating system default.
func TestConfigDirectory(t *testing.T) {
	setupProject(t)
	t.Setenv("FORJ_CONFIG_DIR", "relative")
	if _, err := Active(); err == nil {
		t.Fatal("accepted relative config directory")
	}
	if err := Select(Selection{}); err == nil {
		t.Fatal("cleared with relative config directory")
	}
	t.Setenv("FORJ_CONFIG_DIR", "")
	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	path, err := selectionPath()
	if err != nil || !strings.HasPrefix(path, filepath.Join(base, "forj", "deploy-targets")+string(os.PathSeparator)) {
		t.Fatalf("default config directory %q: %v", path, err)
	}
}

// TestLoadRejectsSymlink avoids replacing a shared file outside the Project root.
func TestLoadRejectsSymlink(t *testing.T) {
	setupProject(t)
	other := filepath.Join(t.TempDir(), "destinations.yaml")
	if err := os.WriteFile(other, []byte("targets: {}"), 0644); err != nil {
		t.Fatal(err)
	}
	makeSymlink(t, other, "deploy.yaml")
	if _, err := Load(); err == nil {
		t.Fatal("accepted symlink shared file")
	}
	if err := (Config{}).Save("prod", Target{Host: "one"}); err == nil {
		t.Fatal("replaced symlink shared file")
	}
	got, err := os.ReadFile(other)
	if err != nil || !reflect.DeepEqual(got, []byte("targets: {}")) {
		t.Fatalf("changed external file: %q %v", got, err)
	}
}

// TestSelectRejectsSymlinkDirectory preserves destinations outside private state storage.
func TestSelectRejectsSymlinkDirectory(t *testing.T) {
	setupProject(t)
	path, err := selectionPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(filepath.Dir(path)), 0700); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	if err := os.Chmod(external, 0755); err != nil {
		t.Fatal(err)
	}
	makeSymlink(t, external, filepath.Dir(path))
	if err := Select(Selection{Name: "prod", Project: "shop-prod", Context: "default", Daemon: "id"}); err == nil {
		t.Fatal("accepted symlink state directory")
	}
	if _, err := Active(); err == nil {
		t.Fatal("read symlink state directory as an absent selection")
	}
	info, err := os.Stat(external)
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0755) {
		t.Fatalf("changed external directory permissions: %v %v", info, err)
	}
}

// TestLoadRejectsDanglingSymlink distinguishes a missing configuration from an indirect path.
func TestLoadRejectsDanglingSymlink(t *testing.T) {
	setupProject(t)
	makeSymlink(t, filepath.Join(t.TempDir(), "missing"), "deploy.yaml")
	if _, err := Load(); err == nil {
		t.Fatal("accepted dangling shared configuration symlink")
	}
}

// TestActiveRejectsPublicDirectory fails closed when private state permissions change.
func TestActiveRejectsPublicDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not implement POSIX directory permission bits")
	}
	setupProject(t)
	if err := Select(Selection{Name: "prod", Project: "shop-prod", Context: "default", Daemon: "id"}); err != nil {
		t.Fatal(err)
	}
	path, err := selectionPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := Active(); err == nil {
		t.Fatal("accepted public state directory")
	}
}

// makeSymlink permits Windows runs without the privilege required to create symbolic links.
func makeSymlink(t *testing.T, oldname, newname string) {
	t.Helper()
	if err := os.Symlink(oldname, newname); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symbolic links unavailable: %v", err)
		}
		t.Fatal(err)
	}
}

// TestWindowsSelectionPermissions checks that Windows mode bits allow persisted selections.
func TestWindowsSelectionPermissions(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-specific permission semantics")
	}
	setupProject(t)
	want := Selection{Name: "prod", Project: "shop-prod", Context: "default", Daemon: "id"}
	if err := Select(want); err != nil {
		t.Fatal(err)
	}
	if got, err := Active(); err != nil || got != want {
		t.Fatalf("Windows selection: %+v %v", got, err)
	}
}
