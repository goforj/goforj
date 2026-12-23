package build

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"goforj.dev/console"
)

// testBuildDisplay keeps the delay deterministic without a real terminal.
func testBuildDisplay(t *testing.T, transient bool) (*buildProgressTTYReporter, *bytes.Buffer) {
	t.Helper()
	var output bytes.Buffer
	r := &buildProgressTTYReporter{
		output:         console.New(console.Config{Stdout: &output, Stderr: &output, Characters: console.ASCII, Color: console.ColorNever}),
		clearOnDone:    transient,
		successMessage: "Built bin/app",
	}
	r.configure([]Step{
		{Name: "generate"},
		{Name: "assets + wire + api-index", activities: []string{"assets", "wire", "api-index"}},
		{Name: "go build"},
	})
	r.timer.Stop()
	t.Cleanup(func() { r.State("done") })
	return r, &output
}

// TestBuildProgressTTYReporterUsesConsoleLoader checks the terminal presentation independently of dev markers.
func TestBuildProgressTTYReporterUsesConsoleLoader(t *testing.T) {
	t.Setenv("FORJ_APP", "app")
	r, out := testBuildDisplay(t, false)
	want := "Generating resources,Preparing assets,Generating Wire,Indexing API,Compiling Go"
	if got := strings.Join(r.stages, ","); got != want {
		t.Fatal(got)
	}
	r.Step(1, 3, "generate")
	r.show()
	r.Step(2, 3, "assets + wire + api-index")
	r.begin("assets")
	r.begin("wire")
	r.end("wire", nil)
	r.begin("api-index")
	r.end("api-index", nil)
	r.end("assets", nil)
	r.Step(3, 3, "go build")
	r.State("done")
	r.State("done")
	if !strings.HasPrefix(out.String(), "- Building app\n+ Built bin/app in ") || strings.Count(out.String(), "\n") != 2 {
		t.Fatal(out.String())
	}
}

// TestBuildProgressTTYReporterClearsOrFails covers completion before the timer, failure ordering and retries.
func TestBuildProgressTTYReporterClearsOrFails(t *testing.T) {
	r, out := testBuildDisplay(t, true)
	r.Step(1, 3, "generate")
	r.State("done")
	r.show()
	if out.Len() != 0 {
		t.Fatal(out.String())
	}
	r, out = testBuildDisplay(t, false)
	r.Step(3, 3, "go build")
	r.State("failed")
	if !strings.HasPrefix(out.String(), "x Build failed during Go compilation after ") {
		t.Fatal(out.String())
	}
	r, out = testBuildDisplay(t, true)
	r.begin("assets")
	r.begin("wire")
	r.end("assets", errors.New("bundle"))
	r.end("wire", errors.New("bindings"))
	r.State("failed")
	if !strings.Contains(out.String(), "asset preparation") {
		t.Fatal(out.String())
	}
	r, out = testBuildDisplay(t, true)
	r.failBeforeDetail("wire")
	r.State("failed")
	if strings.Count(out.String(), "Wire generation") != 1 {
		t.Fatal(out.String())
	}
}

// TestBuildDisplayLabels checks that passthrough arguments stay out of progress output.
func TestBuildDisplayLabels(t *testing.T) {
	for name, want := range map[string]string{
		"templ":                                "Generating templates",
		"templ assets":                         "Preparing assets",
		"build:api-index":                      "Indexing API",
		"compile and start ./cmd/app --secret": "Compiling Go",
	} {
		if got := describeBuildStage(name).label; got != want {
			t.Fatalf("%s: %q", name, got)
		}
	}
	if buildDuration(1270*time.Millisecond) != "1.3s" || buildDuration(120*time.Millisecond) != "120ms" {
		t.Fatal("unexpected precision")
	}
}

// buildTerminal lets the test capture animated frames without a physical terminal.
type buildTerminal struct{ bytes.Buffer }

// Fd supplies the descriptor used by the injected terminal probe.
func (*buildTerminal) Fd() uintptr { return 2 }

// TestBuildParallelFrames verifies the display follows actual worker completion order.
func TestBuildParallelFrames(t *testing.T) {
	var out buildTerminal
	animate := true
	r := &buildProgressTTYReporter{
		output: console.New(console.Config{
			Stdout:            &out,
			Stderr:            &out,
			Characters:        console.ASCII,
			Color:             console.ColorNever,
			AnimationsEnabled: &animate,
			Width:             90,
			LoaderInterval:    time.Hour,
			IsTerminal:        func(int) bool { return true },
		}),
		clearOnDone: true,
	}
	r.configure([]Step{{activities: []string{"assets", "wire", "api-index"}}})
	r.timer.Stop()
	r.begin("assets")
	r.begin("wire")
	r.show()
	r.end("wire", nil)
	r.begin("api-index")
	r.end("assets", nil)
	r.end("api-index", nil)
	r.State("done")
	for _, frame := range []string{
		"* * o   Preparing assets + Generating Wire",
		"* + *   Preparing assets + Indexing API",
		"+ + *   Indexing API",
	} {
		if !strings.Contains(out.String(), frame) {
			t.Fatalf("missing %q in %q", frame, out.String())
		}
	}
}
