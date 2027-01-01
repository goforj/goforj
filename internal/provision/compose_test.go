package provision

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestComposePlan keeps working Docker logins out of the group grant path even with an explicit grant.
func TestComposePlan(t *testing.T) {
	for _, tc := range []struct {
		uid   string
		grant bool
		want  string
	}{
		{"0", false, "sh -s -- keep docker-compose"},
		{"1000", false, "sudo -n sh -s -- keep docker-compose"},
		{"1000", true, "sudo -n sh -s -- keep docker-compose"},
	} {
		var out strings.Builder
		args, err := installation("docker-compose debian 13 aarch64 "+tc.uid, tc.grant, false, &out)
		if err != nil || strings.Join(args, " ") != tc.want || strings.Contains(out.String(), "root-equivalent") {
			t.Fatalf("plan %v: %v %s", args, err, out.String())
		}
	}
}

// TestComposeScripts runs the actual inspection and locked installer with no access to host package tools.
func TestComposeScripts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX provisioning scripts")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "usr/bin")
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	grep, err := exec.LookPath("grep")
	if err != nil {
		t.Fatal(err)
	}
	write(bin+"/docker", `#!/bin/sh
case "$*" in
    "--context default info") exit 0 ;;
    "--context default info --format "*)
        if [ "$MODE" = broken ]; then echo present; fi
        test "$MODE" != offline ;;
    *) exit 1 ;;
esac
`)
	write(bin+"/dpkg-query", `#!/bin/sh
case "$1" in
    -S) echo "$OWNER: $2" ;;
    -W) if [ "$MODE" = installed ]; then echo installed; else echo not-installed; fi ;;
    *) exit 1 ;;
esac
`)
	write(bin+"/flock", "#!/bin/sh\nexit 0\n")
	write(bin+"/apt-get", `#!/bin/sh
echo "apt-get $*"
if [ "$1" = --trivial-only ] && [ "$MODE" = dependencies ]; then exit 1; fi
`)
	write(bin+"/uname", "#!/bin/sh\necho x86_64\n")
	write(bin+"/id", "#!/bin/sh\necho 1000\n")
	if err := os.Symlink(grep, bin+"/grep"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir+"/run", 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	paths := strings.NewReplacer("/usr/", dir+"/usr/", "/etc/", dir+"/etc/", "/run/", dir+"/run/", "/var/", dir+"/var/")
	run := func(script string, args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), "/bin/sh", append([]string{"-s", "--"}, args...)...)
		cmd.Stdin = strings.NewReader(paths.Replace(runtimeScript + "\n" + script))
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	for _, tc := range []struct{ os, version, owner, mode, want string }{
		{"debian", "13", "docker-cli", "", "docker-compose"},
		{"ubuntu", "24.04", "docker.io", "", "docker-compose-v2"},
		{"debian", "13", "docker-ce-cli", "", "docker-compose-plugin"},
		{"ubuntu", "24.04", "docker-ce-cli", "", "docker-compose-plugin"},
		{"debian", "13", "custom", "", "incomplete"},
		{"debian", "13", "docker-cli", "installed", "incomplete"},
		{"debian", "13", "docker-cli", "broken", "incomplete"},
		{"debian", "13", "docker-cli", "offline", "incomplete"},
		{"debian", "13", "docker-cli", "standalone", "incomplete"},
	} {
		t.Run(tc.os+"/"+tc.owner+"/"+tc.mode, func(t *testing.T) {
			write(dir+"/etc/os-release", "ID="+tc.os+"\nVERSION_ID="+tc.version+"\n")
			t.Setenv("OWNER", tc.owner)
			t.Setenv("MODE", tc.mode)
			if tc.mode == "standalone" {
				write(bin+"/docker-compose", "#!/bin/sh\nexit 1\n")
				t.Cleanup(func() { os.Remove(bin + "/docker-compose") })
			}
			got, err := run(inspectScript)
			if tc.want == "incomplete" {
				if err != nil || got != tc.want {
					t.Fatalf("unsafe repair: %q, %v", got, err)
				}
				return
			}
			if err != nil || got != tc.want+" "+tc.os+" "+tc.version+" x86_64 1000" {
				t.Fatalf("inspection: %q, %v", got, err)
			}
			got, err = run(aptScript, "keep", tc.want)
			if err != nil || strings.Count(got, "apt-get ") != 2 ||
				!strings.HasSuffix(got, "apt-get --trivial-only --no-upgrade --no-remove --no-install-recommends install "+tc.want) {
				t.Fatalf("unexpected installation: %q, %v", got, err)
			}
			t.Setenv("MODE", "installed")
			got, err = run(aptScript, "keep", tc.want)
			if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != hostChangedStatus || strings.Contains(got, "apt-get") {
				t.Fatalf("applied stale plan: %q, %v", got, err)
			}
			t.Setenv("MODE", "dependencies")
			got, err = run(aptScript, "keep", tc.want)
			if err == nil || !strings.Contains(got, "apt-get -s --no-install-recommends install "+tc.want) {
				t.Fatalf("missing apt recovery command: %q, %v", got, err)
			}
		})
	}
	if got, err := run(aptScript, "keep", "unknown"); err == nil || !strings.Contains(got, "Unknown installation plan") {
		t.Fatalf("unexpected installer: %q, %v", got, err)
	}
}
