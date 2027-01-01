package provision

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// TestSSHArgs ensures no part of an SSH destination can become an option or remote command.
func TestSSHArgs(t *testing.T) {
	for _, host := range []string{"", "-V", "x@y@z", "a b", "host:0", "host:65536", "host:bad", "host:22/command"} {
		if _, err := SSHArgs(host); err == nil {
			t.Errorf("accepted %q", host)
		}
	}
	args, err := SSHArgs("deploy@box.example:2222")
	if err != nil || !reflect.DeepEqual(args[len(args)-3:], []string{"-p", "2222", "deploy@box.example"}) {
		t.Fatalf("unexpected SSH arguments %q: %v", args, err)
	}
}

// TestInstallation checks the privilege boundary independently of the remote package manager.
func TestInstallation(t *testing.T) {
	for _, state := range []string{"existing", "inaccessible", "incomplete", "unknown", "fresh debian 12 x86_64 0", "fresh ubuntu 24.04 i386 0", "docker-compose;other debian 13 x86_64 0"} {
		if _, err := installation(state, true, false, io.Discard); err == nil {
			t.Errorf("accepted %q", state)
		}
	}
	for _, distro := range []string{"debian 13", "ubuntu 24.04"} {
		for _, arch := range []string{"x86_64", "aarch64"} {
			prefix := "fresh " + distro + " " + arch + " "
			args, err := installation(prefix+"0", false, false, io.Discard)
			if err != nil || strings.Join(args, " ") != "sh -s -- keep fresh" {
				t.Fatalf("root %q: %v %v", prefix, args, err)
			}
			if _, err := installation(prefix+"1000", false, false, io.Discard); err == nil {
				t.Fatal("granted access implicitly")
			}
			if _, err := installation(prefix+"1000", false, true, io.Discard); err != nil {
				t.Fatal(err)
			}
			args, err = installation(prefix+"1000", true, false, io.Discard)
			if err != nil || strings.Join(args, " ") != "sudo -n sh -s -- grant fresh" {
				t.Fatalf("non-root %q: %v %v", prefix, args, err)
			}
		}
	}
}

// TestHost checks the exact number of SSH phases, including failures after installation.
func TestHost(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX SSH fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	const fixture = `#!/bin/sh
set -eu
cat > input
if grep -q apt-get input; then
    echo install >> calls
    if test "$MODE" = compose-changed; then exit 75; fi
    test "$MODE" != failed && test "$MODE" != compose-failed
elif test -e calls; then
    echo verify >> calls
    case "$MODE" in
        unreachable) exit 1 ;;
        bad) echo inaccessible ;;
        compose-unverified) echo incomplete ;;
        *) echo ready ;;
    esac
else
    echo check >> calls
    case "$MODE" in
        offline) exit 255 ;;
        ready) echo ready ;;
        compose*) echo docker-compose-v2 ubuntu 24.04 x86_64 1000 ;;
        *) echo fresh debian 13 x86_64 0 ;;
    esac
fi
`
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode  string
		fail  bool
		calls string
	}{
		{"ready", false, "check"},
		{"offline", true, "check"},
		{"dry", false, "check"},
		{"failed", true, "check install"},
		{"bad", true, "check install verify"},
		{"unreachable", true, "check install verify"},
		{"fresh", false, "check install verify"},
		{"compose-dry", false, "check"},
		{"compose", false, "check install verify"},
		{"compose-failed", true, "check install"},
		{"compose-changed", true, "check install"},
		{"compose-unverified", true, "check install verify"},
		{"compose-declined", true, "check"},
		{"compose-approved", false, "check install verify"},
	} {
		t.Setenv("MODE", tc.mode)
		var err error
		if tc.mode == "compose-declined" || tc.mode == "compose-approved" {
			confirm := func() error {
				if tc.mode == "compose-declined" {
					return io.EOF
				}
				return nil
			}
			err = Deploy(t.Context(), "box", Options{Confirm: confirm}, io.Discard)
		} else {
			err = Host(t.Context(), "deploy@box:2222", strings.HasSuffix(tc.mode, "dry"), false, io.Discard)
		}
		if tc.mode == "compose-changed" && (err == nil || !strings.Contains(err.Error(), "forj host:provision deploy@box:2222 --dry-run")) {
			t.Fatalf("missing destination in stale plan recovery: %v", err)
		}
		got, readErr := os.ReadFile("calls")
		if readErr != nil || (err != nil) != tc.fail || strings.Join(strings.Fields(string(got)), " ") != tc.calls {
			t.Errorf("%s: calls %q, error %v, read %v", tc.mode, got, err, readErr)
		}
		if err := os.Remove("calls"); err != nil {
			t.Fatal(err)
		}
	}
	if err := Host(t.Context(), "-x", false, false, io.Discard); err == nil {
		t.Fatal("invalid destination accepted")
	}
}

// TestClientInstallation keeps the original approval boundary when only the engine is missing.
func TestClientInstallation(t *testing.T) {
	const state = "client debian 13 x86_64 "
	var out strings.Builder
	if args, err := installation(state+"1000", false, true, &out); err != nil || len(args) > 0 || !strings.Contains(out.String(), "Keep the installed Docker CLI") {
		t.Fatalf("dry run: %v %v %s", args, err, out.String())
	}
	if _, err := installation(state+"1000", false, false, io.Discard); err == nil {
		t.Fatal("unexpected group grant")
	}
	if _, err := installation("client ubuntu 24.04 x86_64 0", true, false, io.Discard); err == nil {
		t.Fatal("unverified package layout accepted")
	}
	for uid, want := range map[string]string{"0": "sh -s -- keep client", "1000": "sudo -n sh -s -- grant client"} {
		args, err := installation(state+uid, true, false, io.Discard)
		if err != nil || strings.Join(args, " ") != want {
			t.Fatalf("uid %s: %v %v", uid, args, err)
		}
	}
}

// TestRuntimeInspection runs the embedded probe with isolated package, service and data paths.
func TestRuntimeInspection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX provisioning scripts")
	}
	for _, tc := range []struct{ name, tools, owner, marker, want string }{
		{"empty", "", "", "", "fresh"},
		{"client", "docker", "docker-cli", "", "client"},
		{"client with compose", "docker docker-compose", "docker-cli", "", "client"},
		{"custom client", "docker", "custom", "", "existing"},
		{"standalone compose", "docker-compose", "", "", "existing"},
		{"daemon", "docker dockerd", "docker-cli", "", "existing"},
		{"containerd", "containerd", "", "", "existing"},
		{"podman", "podman", "", "", "existing"},
		{"data", "docker", "docker-cli", "/var/lib/docker", "existing"},
		{"socket", "docker", "docker-cli", "/run/docker.sock", "existing"},
		{"unit", "docker", "docker-cli", "/usr/lib/systemd/system/docker.service", "existing"},
		{"config", "docker", "docker-cli", "/etc/docker", "existing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			bin := dir + "/usr/bin"
			if err := os.MkdirAll(bin, 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)
			t.Setenv("OWNER", tc.owner)
			write := func(path, body string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0700); err != nil {
					t.Fatal(err)
				}
			}
			for _, tool := range strings.Fields(tc.tools) {
				write(bin+"/"+tool, "#!/bin/sh\nexit 1\n")
			}
			write(bin+"/dpkg-query", `#!/bin/sh
case "$2" in
 */docker-compose) echo "docker-compose: $2" ;;
 *) echo "$OWNER: $2" ;;
esac
`)
			if tc.marker != "" {
				if strings.HasSuffix(tc.marker, "docker") {
					if err := os.MkdirAll(dir+tc.marker, 0700); err != nil {
						t.Fatal(err)
					}
				} else {
					write(dir+tc.marker, "")
				}
			}
			script := strings.NewReplacer("/usr/", dir+"/usr/", "/etc/", dir+"/etc/", "/var/", dir+"/var/", "/run/", dir+"/run/").Replace(runtimeScript)
			cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", script+"\ninstallation_kind")
			output, err := cmd.CombinedOutput()
			if err != nil || strings.TrimSpace(string(output)) != tc.want {
				t.Fatalf("expected %s, got %s: %v", tc.want, output, err)
			}
		})
	}
}
