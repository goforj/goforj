package deploy

import (
	"slices"
	"strings"
	"testing"
)

// TestServiceFlagArity checks independent CLI expectations so metadata cannot silently change accepted options.
func TestServiceFlagArity(t *testing.T) {
	for _, tc := range []struct {
		op         string
		flag       string
		takesValue bool
	}{
		{"up", "--build", false},
		{"up", "--pull", true},
		{"up", "--scale", true},
		{"up", "--wait-timeout", true},
		{"deploy", "--build", false},
		{"deploy", "--pull", true},
		{"deploy", "--scale", true},
		{"deploy", "--wait-timeout", true},
		{"ps", "-a", false},
		{"ps", "--all", false},
		{"ps", "--format", true},
		{"ps", "-q", false},
		{"ps", "--quiet", false},
		{"logs", "-f", false},
		{"logs", "--follow", false},
		{"logs", "--tail", true},
		{"logs", "--since", true},
	} {
		t.Run(tc.op+"/"+tc.flag, func(t *testing.T) {
			policy, _ := operationPolicy(tc.op)
			option, ok := policy.flag(tc.flag)
			if !ok {
				t.Fatal("flag missing from operation policy")
			}
			if got := option.takesValue; got != tc.takesValue {
				t.Fatalf("takes value = %v, want %v", got, tc.takesValue)
			}
			d := selectedDeployment{}
			if err := d.validateOperation([]string{tc.op, tc.flag}); (err != nil) != tc.takesValue {
				t.Fatalf("bare flag validation = %v, requires value = %v", err, tc.takesValue)
			}
			if tc.takesValue {
				for _, args := range [][]string{
					{tc.op, tc.flag, "1"},
					{tc.op, tc.flag + "=1"},
				} {
					if err := d.validateOperation(args); err != nil {
						t.Errorf("valid value %q: %v", args, err)
					}
				}
				for _, args := range [][]string{
					{tc.op, tc.flag + "="},
					{tc.op, tc.flag, "--unknown"},
				} {
					if err := d.validateOperation(args); err == nil || !strings.Contains(err.Error(), tc.flag+" requires a value") {
						t.Errorf("missing value %q: %v", args, err)
					}
				}
			} else if err := d.validateOperation([]string{tc.op, tc.flag + "=false"}); err != nil {
				t.Errorf("inline boolean compatibility: %v", err)
			}
		})
	}
	policy, _ := operationPolicy("logs")
	if _, ok := policy.flag("--unknown"); ok {
		t.Fatal("unknown flag acquired operation privileges")
	}
}

// TestServiceFlagCompletionSpellings preserves alias suppression, value skipping and suggestion ordering.
func TestServiceFlagCompletionSpellings(t *testing.T) {
	d := selectedDeployment{}
	d.Apps = map[string]struct {
		Service string
		Binary  string
	}{"app": {Service: "api"}}
	for _, tc := range []struct {
		args string
		want []string
	}{
		{"ps -a", []string{"--help", "--format", "-q", "--quiet", "api"}},
		{"ps --all", []string{"--help", "--format", "-q", "--quiet", "api"}},
		{"ps -q", []string{"--help", "-a", "--all", "--format", "api"}},
		{"ps --quiet", []string{"--help", "-a", "--all", "--format", "api"}},
		{"ps --all=false", []string{"--help", "--format", "-q", "--quiet", "api"}},
		{"ps --format api", []string{"--help", "-a", "--all", "-q", "--quiet", "api"}},
		{"ps --format=api", []string{"--help", "-a", "--all", "-q", "--quiet", "api"}},
		{"logs -f", []string{"--help", "--tail", "--since", "api"}},
		{"logs --follow", []string{"--help", "--tail", "--since", "api"}},
		{"logs --since api", []string{"--help", "-f", "--follow", "--tail", "api"}},
		{"logs --since=api", []string{"--help", "-f", "--follow", "--tail", "api"}},
		{"logs --tail", nil},
		{"ps --format", nil},
	} {
		t.Run(tc.args, func(t *testing.T) {
			if got := d.operationCompletions(strings.Fields(tc.args)); !slices.Equal(got, tc.want) {
				t.Fatalf("completion = %q, want %q", got, tc.want)
			}
		})
	}
}
