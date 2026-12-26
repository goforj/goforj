package help

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"goforj.dev/command"
	"goforj.dev/console"
)

// TestFlagLayout checks both the hanging description and the narrow stacked layout.
func TestFlagLayout(t *testing.T) {
	old := console.Default()
	t.Cleanup(func() { console.SetDefault(old) })
	for _, width := range []int{32, 54, 80} {
		console.SetDefault(console.New(console.Config{Width: width, Color: console.ColorNever}))
		var out bytes.Buffer
		PrintCommandHelp(&out, &command.Help{Summary: "Build an App and all configured frontend assets"})
		renderHelpRows(&out, []helpRow{{name: "-d, --output-dir", help: "Directory for generated files in the selected App package."}}, "  ")
		for _, line := range strings.Split(out.String(), "\n") {
			if console.VisibleWidth(line) > width {
				t.Errorf("width %d exceeded by %q", width, line)
			}
		}
		if got := strings.Join(strings.Fields(out.String()), " "); got != "Build an App and all configured frontend assets -d, --output-dir Directory for generated files in the selected App package." {
			t.Errorf("unexpected wrap at %d: %q", width, got)
		}
	}
}

// TestUsageBeforeOptions keeps the quick start above long option tables without duplicating examples.
func TestUsageBeforeOptions(t *testing.T) {
	for _, tc := range []struct {
		detail string
		flags  bool
		order  []string
	}{
		{"Usage\n  forj deploy\n\nOther options\n  forj deploy:render", true, []string{"Usage", "forj deploy\n", "Options", "--host", "Other options", "forj deploy:render"}},
		{"Usage\n  forj deploy", false, []string{"Usage", "forj deploy"}},
		{"After flags", true, []string{"--host", "After flags"}},
	} {
		node := command.Help{Summary: "Deploy", Description: tc.detail}
		if tc.flags {
			node.Flags = []command.Input{{Name: "host", Help: "Select a host"}}
		}
		var out strings.Builder
		PrintCommandHelp(&out, &node)
		text := out.String()
		last := -1
		for _, part := range tc.order {
			index := strings.Index(text, part)
			if index <= last || strings.Count(text, part) != 1 {
				t.Fatalf("unexpected help order for %q: %s", part, text)
			}
			last = index
		}
		if !tc.flags && strings.Contains(text, "Options") {
			t.Fatal(text)
		}
	}
}

// TestDelegatedSuggestion checks that unknown App commands can point back to the launcher.
func TestDelegatedSuggestion(t *testing.T) {
	t.Setenv("FORJ_NATIVE_COMMAND_NAMES", "build,dev,new")
	cause := errors.New("unexpected argument buid")
	err := CommandParseError(nil, "buid", cause)
	if !errors.Is(err, cause) || err.Error() != "Unknown command \"buid\"\nDid you mean \"build\"?" {
		t.Fatal(err)
	}
}

// TestDeclaredHelp checks typed choices and examples across all three App layouts.
func TestDeclaredHelp(t *testing.T) {
	node := command.Help{Name: "send", Path: "shop send", Summary: "Send a file", Description: "Read a file from disk.",
		Args:     []command.Input{{Name: "internal-id", Hidden: true}, {Name: "path", Help: "File to send"}},
		Examples: []command.Example{{Description: "Send a CSV", Command: "shop send --format csv"}},
		Flags:    []command.Input{{Name: "format", Choices: []string{"csv", "json"}}, {Name: "token", Sensitive: true, Choices: []string{"redacted"}}},
	}
	for _, render := range []func(io.Writer, *command.Help){PrintCommandHelp, PrintGuidedCommandHelp, PrintExternalCLICommandHelp} {
		var out bytes.Buffer
		render(&out, &node)
		text := out.String()
		for _, want := range []string{"File to send", "Read a file from disk.", "[csv, json]", "Send a CSV", "shop send --format csv"} {
			if strings.Count(text, want) != 1 {
				t.Errorf("expected one %q in %q", want, text)
			}
		}
		for _, private := range []string{"internal-id", "redacted"} {
			if strings.Contains(text, private) {
				t.Errorf("unexpected %q in %q", private, text)
			}
		}
	}
	if got := commandExample(&node, "send"); got != "shop send --format csv" {
		t.Fatal(got)
	}
}
