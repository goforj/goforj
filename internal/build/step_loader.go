package build

import (
	"fmt"
	"os"
	"sync"
	"time"

	"goforj.dev/console"
	"golang.org/x/term"
)

// buildLoaderDelay keeps short preparations from flashing a transient line.
const buildLoaderDelay = 150 * time.Millisecond

// buildProgressTTYReporter expands the grouped preparation step for people
// without changing the step boundaries consumed by dev or --timings.
type buildProgressTTYReporter struct {
	output         *console.Console
	loader         *console.StepLoader
	started        time.Time
	timer          *time.Timer
	clearOnDone    bool
	successMessage string
	stages         []string
	indexes        map[string]int
	current        string
	mu             sync.Mutex
	failed         string
	finished       bool
}

// newBuildProgressReporter keeps the dev protocol and redirected output independent of terminal layout.
func newBuildProgressReporter(debug bool, opts RunOptions) buildProgressReporter {
	if buildProgressEnabled() {
		return buildProgressMarkerReporter{}
	}
	if debug || opts.Timings || !term.IsTerminal(int(os.Stderr.Fd())) {
		return buildProgressNoop{}
	}
	return &buildProgressTTYReporter{
		output: console.New(console.Config{
			Stdout:         os.Stderr,
			Stderr:         os.Stderr,
			LoaderInterval: 100 * time.Millisecond,
		}),
		clearOnDone:    opts.TransientProgress,
		successMessage: opts.successMessage,
	}
}

// buildStage pairs a live label with the phase named in failure diagnostics.
type buildStage struct {
	label string
	phase string
}

// describeBuildStage keeps arguments and internal identifiers off the status line.
func describeBuildStage(stage string) buildStage {
	switch stage {
	case "generate":
		return buildStage{"Generating resources", "resource generation"}
	case "templ":
		return buildStage{"Generating templates", "template generation"}
	case "templ assets", "assets":
		return buildStage{"Preparing assets", "asset preparation"}
	case "wire":
		return buildStage{"Generating Wire", "Wire generation"}
	case "api-index", "build:api-index":
		return buildStage{"Indexing API", "API indexing"}
	default:
		return buildStage{"Compiling Go", "Go compilation"}
	}
}

// configure reserves a fixed position for each operation before workers start.
func (r *buildProgressTTYReporter) configure(steps []Step) {
	r.indexes = make(map[string]int)
	for _, step := range steps {
		stages := step.activities
		if len(stages) == 0 {
			stages = []string{step.Name}
		}
		for _, stage := range stages {
			r.indexes[stage] = len(r.stages)
			r.stages = append(r.stages, describeBuildStage(stage).label)
		}
	}
	r.started = time.Now()
	r.loader = r.output.StepLoader("Building "+ActiveApp().Name, r.stages...)
	r.timer = time.AfterFunc(buildLoaderDelay, r.show)
}

// show serializes delayed startup with completion, including non-animated terminals.
func (r *buildProgressTTYReporter) show() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.finished {
		// The build owns a dedicated console and must continue if animation is unavailable.
		_ = r.loader.Start()
	}
}

// Step advances sequential work. The parallel preparation workers report their own progress.
func (r *buildProgressTTYReporter) Step(_, _ int, step string) {
	if r.current != "" {
		r.loader.Complete(r.indexes[r.current])
	}
	r.current = ""
	if _, ok := r.indexes[step]; ok {
		r.current = step
		r.begin(step)
	}
}

// begin allows concurrent workers to own separate indicators.
func (r *buildProgressTTYReporter) begin(stage string) {
	if r != nil {
		r.loader.Begin(r.indexes[stage])
	}
}

// end retains the first failure while any other workers finish.
func (r *buildProgressTTYReporter) end(stage string, err error) {
	if r == nil {
		return
	}
	if err == nil {
		r.loader.Complete(r.indexes[stage])
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failed == "" {
		r.failed = stage
	}
}

// failBeforeDetail stops animation before a subprocess prints diagnostics.
func (r *buildProgressTTYReporter) failBeforeDetail(stage string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.failed = stage
	r.mu.Unlock()
	r.State("failed")
}

// State keeps explicit builds visible and clears delegated runs before App output.
func (r *buildProgressTTYReporter) State(state string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished || r.loader == nil {
		return
	}
	r.finished = true
	r.timer.Stop()
	elapsed := time.Since(r.started)
	if state != "done" {
		stage := r.failed
		if stage == "" {
			stage = r.current
		}
		phase := describeBuildStage(stage).phase
		r.loader.Fail(fmt.Sprintf("Build failed during %s after %s", phase, buildDuration(elapsed)))
		return
	}
	if r.clearOnDone {
		r.loader.Stop()
		return
	}
	message := r.successMessage
	if message == "" {
		message = "Build completed"
	}
	r.loader.Success(message + " in " + buildDuration(elapsed))
}

// buildDuration preserves millisecond precision for short builds and tenths for longer ones.
func buildDuration(elapsed time.Duration) string {
	if elapsed < time.Second {
		return elapsed.Round(time.Millisecond).String()
	}
	return elapsed.Round(100 * time.Millisecond).String()
}
