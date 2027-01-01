package deploy

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// TestOneOffRelease protects the boundary between checkout builds and runtime commands.
func TestOneOffRelease(t *testing.T) {
	setupManagedHelp(t)
	for _, tc := range []struct{ in, want string }{
		{"use qa-eu deploy:status --json", "deploy:status --target qa-eu --json"},
		{"use staging --no-interaction deploy:status", "deploy:status --target staging"},
		{"use staging deploy --dry-run", "deploy --target staging --dry-run"},
		{"--dev use staging -x deploy:settings --out dir", "deploy:settings --target staging --out dir"},
		{"use staging deploy:ci --branch main", "deploy:ci --target staging --branch main"},
		{"use staging deploy:listen --help", "deploy:listen --target staging --help"},
		{"use staging help deploy:rollback", "deploy:rollback --target staging --help"},
		{"use staging --no-interaction deploy:unroute", "deploy:unroute --target staging --no-interaction"},
		{"use staging --no-interaction deploy:rollback --json", "deploy:rollback --target staging --no-interaction --json"},
		{"use staging --no-interaction deploy --json", "deploy --target staging --no-interaction --json"},
		{"use staging deploy:rollback", "deploy:rollback --target staging"},
		{"use staging deploy:render", ""}, {"use staging --no-interaction", ""},
		{"use staging -- deploy:status", ""}, {"use staging app deploy:status", ""},
		{"use staging build", ""}, {"use staging ps", ""}, {"use custom deploy", ""},
		{"use local deploy", ""}, {"use staging", ""}, {"deploy --target staging", ""},
	} {
		got, err := OneOffRelease(strings.Fields(tc.in))
		if err != nil || !slices.Equal(got, strings.Fields(tc.want)) {
			t.Errorf("%s = %q, %v, want %q", tc.in, got, err, tc.want)
		}
	}
	args := []string{"use", "staging", "deploy", "--env-file", "two words.env"}
	got, err := OneOffRelease(args)
	if err != nil || !slices.Equal(got, []string{"deploy", "--target", "staging", "--env-file", "two words.env"}) {
		t.Fatalf("settings path changed: %q, %v", got, err)
	}
}

// TestOneOffReleaseRefusesAmbiguity prevents a second target from redirecting a change.
func TestOneOffReleaseRefusesAmbiguity(t *testing.T) {
	setupManagedHelp(t)
	for _, flag := range []string{"--target staging", "--target=staging", "-target=staging"} {
		got, err := OneOffRelease(strings.Fields("use qa-eu --no-interaction deploy:rollback " + flag))
		if got != nil || err == nil || !strings.Contains(err.Error(), "already selects") {
			t.Errorf("second target %s: %q, %v", flag, got, err)
		}
	}
	if err := os.WriteFile("deploy.yaml", []byte("targets: ["), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := OneOffRelease([]string{"use", "staging", "deploy"}); got != nil || err == nil {
		t.Fatalf("invalid config: %q, %v", got, err)
	}
}
