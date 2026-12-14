package makecmd

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// TestResourcePromptDefaults verifies optional answers and dynamic defaults share validation.
func TestResourcePromptDefaults(t *testing.T) {
	out := queuePromptConsole(t, "\nbad\nok\n\n", true)
	m := ResourceMaker{Fields: []ResourceField{
		{Name: "kind", Required: true, Default: func(ResourceValues) string { return "jobs" }},
		{Name: "channel", Label: "Channel", PromptWhenInteractive: true, Validate: func(s string) error {
			if s != "ok" {
				return errors.New("invalid channel")
			}
			return nil
		}},
		{Name: "note", PromptWhenInteractive: true},
	}}
	values, err := m.resolveValues(nil)
	if err != nil || values["kind"] != "jobs" || values["channel"] != "ok" || values["note"] != "" {
		t.Fatalf("unexpected answers %v, error %v", values, err)
	}
	if strings.Count(out.String(), "Channel:") != 2 || !strings.Contains(out.String(), "invalid channel") {
		t.Fatalf("missing retry in %q", out)
	}
}

// TestMakerDependencies keeps the CLI's terminal UI out of generated App binaries.
func TestMakerDependencies(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range strings.Fields(string(out)) {
		if strings.HasPrefix(pkg, "charm.land/bubbletea/") || strings.HasPrefix(pkg, "charm.land/bubbles/") || strings.HasPrefix(pkg, "charm.land/lipgloss/") {
			t.Errorf("makecmd imports %s", pkg)
		}
	}
}
