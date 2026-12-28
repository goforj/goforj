package deploy

import (
	"slices"
	"testing"
)

// TestConsoleArguments keeps copied commands as literal argv, without a second shell.
func TestConsoleArguments(t *testing.T) {
	for _, tc := range []struct {
		line string
		want []string
	}{
		{`task --json "{\"name\":\"Ada\"}"`, []string{"task", "--json", `{"name":"Ada"}`}},
		{`task "a\\b" "\$HOME" '\$HOME'`, []string{"task", `a\b`, "$HOME", `\$HOME`}},
		{`app echo '' "" a\ b 'x y'z`, []string{"app", "echo", "", "", "a b", "x yz"}},
		{`app echo '$(date)' *.yml "$HOME"`, []string{"app", "echo", "$(date)", "*.yml", "$HOME"}},
		{`forj app about`, []string{"app", "about"}},
		{`task "a|b" '&&' "file\.go"`, []string{"task", "a|b", "&&", `file\.go`}},
		{`  `, nil},
	} {
		got, err := consoleArgs(tc.line)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%q gave %q, %v, want %q", tc.line, got, err, tc.want)
		}
	}
	for _, line := range []string{"down && ps", "logs | tail", "up > file", "deploy; exit", "restart $(date)", `echo 'open`, `echo "open`, `echo unfinished\`} {
		if _, err := consoleArgs(line); err == nil {
			t.Errorf("accepted %q", line)
		}
	}
}
