package deploy

import (
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/creack/pty"
)

// TestDeploymentTerminal keeps tee useful during setup while leaving unattended commands prompt-free.
func TestDeploymentTerminal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX terminal fixture")
	}
	master, terminal, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer terminal.Close()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	stdin, stdout, stderr := os.Stdin, os.Stdout, os.Stderr
	defer func() { os.Stdin, os.Stdout, os.Stderr = stdin, stdout, stderr }()
	os.Stdin, os.Stdout, os.Stderr = terminal, w, terminal
	t.Setenv("CI", "")
	if !deploymentTerminal() {
		t.Error("piped stdout suppressed the interactive destination prompt")
	}
	t.Setenv("CI", "true")
	if deploymentTerminal() {
		t.Error("prompted in CI")
	}
	t.Setenv("CI", "")
	os.Stdin = r
	if deploymentTerminal() {
		t.Error("prompted with piped stdin")
	}
	os.Stdin, os.Stderr = terminal, w
	if deploymentTerminal() {
		t.Error("prompted with piped stderr")
	}
}

// TestDeploymentPromptSelection protects unattended deployments and saved local selections.
func TestDeploymentPromptSelection(t *testing.T) {
	empty := deploymentTarget{}
	cmd := Cmd{}
	if !cmd.firstRun(empty) || cmd.firstRun(deploymentTarget{Project: "local"}) || cmd.firstRun(deploymentTarget{Host: "remote"}) {
		t.Fatal("unexpected first deployment detection")
	}
	for _, c := range []Cmd{{DryRun: true}, {JSON: true}, {NoInteraction: true}, {Revision: "sha"}, {Host: "host"}, {Domain: "a.test"}, {Ingress: "external"}, {Provision: true}, {GrantDockerAccess: true}} {
		if c.firstRun(empty) {
			t.Fatalf("unexpected prompt for %+v", c)
		}
	}
}

// TestDeploymentPrompt exercises terminal cancellation without touching the developer's Docker context.
func TestDeploymentPrompt(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, tc := range []struct {
		input string
		web   bool
		want  string
	}{
		{"", false, "cancelled"}, {"\n", true, "cancelled"}, {"\n", false, ""}, {"\n\n", true, ""},
		{"bad host\n", true, "cancelled"}, {"\ninvalid\n", true, "cancelled"}, {"\nSHOP.example.com.\n", true, ""},
	} {
		var out strings.Builder
		c := Cmd{}
		err := c.askDestination(t.Context(), "shop", tc.web, strings.NewReader(tc.input), &out)
		if (err != nil) != (tc.want != "") || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%q: %v", tc.input, err)
		}
		if strings.Contains(out.String(), "point DNS") != strings.Contains(out.String(), "Public domain for HTTPS") ||
			strings.Contains(out.String(), "Public domain") != strings.Contains(out.String(), "Let's Encrypt is the default") {
			t.Fatalf("unexpected HTTPS guidance: %s", out.String())
		}
		if !tc.web && strings.Contains(out.String(), "Public domain") || strings.Contains(tc.input, "SHOP") && c.Domain != "shop.example.com" {
			t.Fatalf("%q: %s %s", tc.input, c.Domain, out.String())
		}
	}
}

// TestDeploymentDockerChoice keeps the pinned context visible until the operator selects SSH.
func TestDeploymentDockerChoice(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", "ssh://example.invalid")
	const docker = `#!/bin/sh
test "$*" = "context show" || exit 1
echo called >>calls
echo "$CHOICE"
`
	if err := os.WriteFile("docker", []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	if got := deploymentDockerChoice(t.Context(), ""); got != "the host selected by DOCKER_HOST" {
		t.Fatal(got)
	}
	t.Setenv("DOCKER_CONTEXT", "lab-2")
	if got := deploymentDockerChoice(t.Context(), ""); !strings.Contains(got, "both DOCKER_HOST and DOCKER_CONTEXT") {
		t.Fatal(got)
	}
	t.Setenv("DOCKER_HOST", "")
	if got := deploymentDockerChoice(t.Context(), ""); got != `Docker context "lab-2"` {
		t.Fatal(got)
	}
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("CHOICE", "lab-2")
	var out strings.Builder
	var cmd Cmd
	ctx, err := pinDockerContext(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := deploymentDockerChoice(ctx, "ops@server"); got != "ops@server" {
		t.Fatalf("explicit SSH target was hidden by the local context: %s", got)
	}
	if err := cmd.askDestination(ctx, "shop", false, strings.NewReader("bad host\n\n"), &out); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile("calls"); err != nil || string(b) != "called\n" || strings.Count(out.String(), `Enter for Docker context "lab-2"`) != 2 {
		t.Fatalf("unexpected prompt %q, calls %q, error %v", out.String(), b, err)
	}
	for _, value := range []string{"", "ssh://example.invalid", "lab\nunexpected"} {
		t.Setenv("CHOICE", value)
		if _, err := pinDockerContext(t.Context(), ""); err == nil {
			t.Fatalf("accepted unsafe context %q", value)
		}
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := pinDockerContext(t.Context(), ""); err == nil {
		t.Fatal("accepted missing Docker")
	}
}

// TestDeploymentInstallConsent verifies that changing any host package requires affirmative input.
func TestDeploymentInstallConsent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX SSH fixture")
	}
	const ssh = `#!/bin/sh
if [ "$1" != "-T" ]; then exit 1; fi
if [ "$MODE" = ready ] || [ -e installed ]; then echo ready
elif [ "$MODE" = incomplete ]; then echo incomplete
elif [ "$#" -gt 10 ]; then echo "$*" >installed; echo "package details"; if [ "$MODE" = failed ]; then exit 1; fi
elif [ "$MODE" = compose ]; then echo docker-compose debian 13 x86_64 1000
else echo fresh debian 13 x86_64 1000
fi`
	for _, tc := range []struct{ mode, answer, want string }{
		{"ready", "", ""}, {"incomplete", "", "Compose plugin"}, {"fresh", "", "cancelled"}, {"fresh", "\n", "cancelled"},
		{"compose", "\n", "cancelled"}, {"compose", "no\n", "cancelled"}, {"compose", "y\n", ""},
		{"fresh", "no\n", "cancelled"}, {"fresh", "yes\n", ""}, {"fresh", "Y\n", ""}, {"failed", "yes\n", "install Docker"}, {"verbose", "y\n", ""},
	} {
		t.Run(tc.mode+strings.TrimSpace(tc.answer), func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			t.Setenv("PATH", dir)
			t.Setenv("MODE", tc.mode)
			if err := os.WriteFile("ssh", []byte(ssh), 0700); err != nil {
				t.Fatal(err)
			}
			c := Cmd{Verbose: tc.mode == "verbose"}
			var out strings.Builder
			err := c.askDestination(t.Context(), "shop", false, strings.NewReader("user@host\n"+tc.answer), &out)
			if (err != nil) != (tc.want != "") || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%v %s", err, out.String())
			}
			grants := tc.mode == "fresh" || tc.mode == "failed" || tc.mode == "verbose"
			if grants != strings.Contains(out.String(), "root-equivalent") || c.Host != "user@host" {
				t.Fatal(out.String())
			}
			if tc.mode == "compose" && (!strings.Contains(out.String(), "only the Compose plugin (docker-compose)") ||
				!strings.Contains(out.String(), "Apply these changes on user@host and deploy? [y/N]")) {
				t.Fatal(out.String())
			}
			raw, err := os.ReadFile("installed")
			if strings.Contains(out.String(), "package details") != (tc.mode == "failed" || tc.mode == "verbose") {
				t.Fatal(out.String())
			}
			if tc.mode == "compose" && tc.want == "" {
				if err != nil || !strings.HasSuffix(strings.TrimSpace(string(raw)), "sudo -n sh -s -- keep docker-compose") ||
					!strings.Contains(out.String(), "Installing Docker Compose on user@host") || !strings.Contains(out.String(), "Docker and Compose are ready") {
					t.Fatalf("install: %s, %v, %s", raw, err, out.String())
				}
			} else if tc.mode == "verbose" || tc.mode == "failed" || tc.mode == "fresh" && tc.want == "" {
				if err != nil || !strings.Contains(string(raw), "sudo -n sh -s -- grant") {
					t.Fatal(string(raw), err)
				}
			} else if !os.IsNotExist(err) {
				t.Fatal("unexpected installation")
			}
		})
	}
}

// TestDeploymentPromptRetry keeps corrections local to the field that failed validation.
func TestDeploymentPromptRetry(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX SSH fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	if err := os.WriteFile("ssh", []byte("#!/bin/sh\necho ready\n"), 0700); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	var cmd Cmd
	in := strings.NewReader("bad host\ndeploy@host\nhttps://shop.example.com\nSHOP.example.com\n")
	if err := cmd.askDestination(t.Context(), "shop", true, in, &out); err != nil {
		t.Fatal(err)
	}
	if cmd.Host != "deploy@host" || cmd.Domain != "shop.example.com" {
		t.Fatalf("unexpected destination %+v", cmd)
	}
	for _, hint := range []string{"expected an SSH host", "without a scheme"} {
		if !strings.Contains(out.String(), hint) {
			t.Fatalf("unexpected prompt for %q in %s", hint, out.String())
		}
	}
}
