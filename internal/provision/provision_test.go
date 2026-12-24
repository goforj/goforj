package provision

import (
	"io"
	"os"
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
	for _, state := range []string{"existing", "inaccessible", "incomplete", "unknown", "fresh debian 12 x86_64 0", "fresh ubuntu 24.04 i386 0"} {
		if _, err := installation(state, true, false, io.Discard); err == nil {
			t.Errorf("accepted %q", state)
		}
	}
	for _, distro := range []string{"debian 13", "ubuntu 24.04"} {
		for _, arch := range []string{"x86_64", "aarch64"} {
			prefix := "fresh " + distro + " " + arch + " "
			args, err := installation(prefix+"0", false, false, io.Discard)
			if err != nil || strings.Join(args, " ") != "sh -s -- keep" {
				t.Fatalf("root %q: %v %v", prefix, args, err)
			}
			if _, err := installation(prefix+"1000", false, false, io.Discard); err == nil {
				t.Fatal("granted access implicitly")
			}
			if _, err := installation(prefix+"1000", false, true, io.Discard); err != nil {
				t.Fatal(err)
			}
			args, err = installation(prefix+"1000", true, false, io.Discard)
			if err != nil || strings.Join(args, " ") != "sudo -n sh -s -- grant" {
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
    test "$MODE" != failed
elif test -e calls; then
    echo verify >> calls
    case "$MODE" in
        unreachable) exit 1 ;;
        bad) echo inaccessible ;;
        *) echo ready ;;
    esac
else
    echo check >> calls
    case "$MODE" in
        offline) exit 255 ;;
        ready) echo ready ;;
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
	} {
		t.Setenv("MODE", tc.mode)
		err := Host(t.Context(), "box", tc.mode == "dry", false, io.Discard)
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
