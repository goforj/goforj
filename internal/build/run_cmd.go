package build

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"goforj.dev/command"
	"goforj.dev/internal/apiindex"
	"goforj.dev/internal/logger"
	"golang.org/x/term"
)

// RunCmd runs a generated app from source after framework generation steps complete.
type RunCmd struct {
	pipeline Pipeline
	Timings  bool
	// APIIndexStrict fails before app start when API indexing reports warnings or errors.
	APIIndexStrict    bool
	Root              string
	Args              []string
	Env               []string
	PreserveTTY       bool
	waitCh            chan error
	process           *os.Process
	outputGate        *firstOutputGate
	transientProgress bool
	progress          buildProgressReporter
}

// NewRunCmd creates the command that compiles and launches an app from its selected source package.
func NewRunCmd(logger *logger.AppLogger, apiIndex apiindex.Preparer) *RunCmd {
	return &RunCmd{
		pipeline: NewPipeline(logger, apiIndex),
	}
}

// Define declares CLI metadata for the compiled app command.
func (c *RunCmd) Define(cmd *command.Command) {
	cmd.Name("run").Summary("Run generate, API indexing, then compile and start the app")
	cmd.Flag(&c.Timings).Help("Print per-step timings for generate, API indexing, compilation, and app start")
	cmd.Flag(&c.APIIndexStrict).Help("Fail when API indexing reports warnings or errors")
	cmd.Flag(&c.Root).Help("Project root to run").Default(".")
	cmd.Arg(&c.Args).Passthrough().Help("Arguments passed through to the compiled app")
}

// Run delegates App arguments to a validated executable and forwards its exit status.
func (c *RunCmd) Run() error {
	if err := c.launch(c.startBinary); err != nil {
		return err
	}
	if c.outputGate != nil {
		c.outputGate.Release()
	}
	if err := c.waitForRunProcess(); err != nil {
		if code, ok := ProcessExitCode(err); ok {
			return ChildExitError{Code: code, Err: err}
		}
		return fmt.Errorf("run app: %w", err)
	}
	return nil
}

// RunHelp gives root help the same validation and publication boundary as App commands.
// The probe owns its timeout so generation and compilation do not consume it.
func (c RunCmd) RunHelp(probe func(string) error) error {
	c.Args = []string{"--help"}
	return c.launch(func(_ string, _ []string, prepared preparedRunBinary) (string, error) {
		defer prepared.cleanup()
		return "help", probe(prepared.executable)
	})
}

// runLauncher owns the executable lease and any temporary files after handoff.
type runLauncher func(string, []string, preparedRunBinary) (string, error)

// launch validates the same executable for an interactive command or a bounded help probe.
func (c *RunCmd) launch(start runLauncher) error {
	root, err := resolveProjectRoot(c.Root)
	if err != nil {
		return err
	}
	c.waitCh = nil
	c.process = nil
	c.outputGate = nil
	c.progress = nil
	c.transientProgress = shouldUseTransientRunProgress(c.Timings)
	runArgs, err := c.runArgsAt(root)
	if err != nil {
		return err
	}
	inputs := c.runContext(root, runArgs[0])
	if prepared, ok := cachedLaunch(root, runArgs[0], inputs); ok {
		_, err := start(root, runArgs, prepared)
		return err
	}
	var manifest runManifest
	if err := c.pipeline.Run(root, "run", Step{
		Name: c.launchCommand(runArgs),
		Run: func(root string) (string, error) {
			manifest = c.discoverManifest(root, runArgs[0], inputs)
			return c.prepareAndStart(root, runArgs, &manifest.Executable, start)
		},
	}, c.runOptions()); err != nil {
		return c.handlePipelineError(err)
	}
	if manifest.Executable != "" && manifest.Digest != "" &&
		inputs == c.runContext(root, runArgs[0]) &&
		manifest.Digest == runInputs(root, inputs, manifest.Paths, 0) {
		saveLaunch(root, runArgs[0], manifest)
	}
	return nil
}

// runBinary starts the source app process without waiting for it to finish.
func (c *RunCmd) runBinary(root string) (string, error) {
	args, err := c.runArgsAt(root)
	if err != nil {
		return "", err
	}
	return c.prepareAndStart(root, args, nil, c.startBinary)
}

// prepareAndStart captures the checked inode while the launch lease is still held.
func (c *RunCmd) prepareAndStart(root string, args []string, stamp *string, start runLauncher) (string, error) {
	prepared, err := c.preflightBinary(root, args[0])
	if err != nil {
		return "", err
	}
	if stamp != nil && !prepared.reused {
		prepared.pinBuild(runCachePath(root, args[0]))
	}
	if stamp != nil && prepared.lease != nil {
		*stamp = executableStamp(prepared.executable)
	}
	return start(root, args, prepared)
}

// startBinary gives cached and freshly compiled commands identical process semantics.
func (c *RunCmd) startBinary(root string, args []string, prepared preparedRunBinary) (string, error) {
	cmd := exec.Command(prepared.executable, args[1:]...)
	cmd.Dir = root
	if c.shouldPreserveTTY() {
		cmd.Stdin = os.Stdin
	}
	var gate *firstOutputGate
	if c.transientProgress && !c.shouldPreserveTTY() {
		gate = newFirstOutputGate()
		c.outputGate = gate
		cmd.Stdout = gate.Writer(os.Stdout)
		cmd.Stderr = gate.Writer(os.Stderr)
	} else {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	}
	if c.Env != nil {
		cmd.Env = c.Env
	}
	if c.progress != nil && shouldClearBeforeAppStart(c.transientProgress, c.shouldPreserveTTY()) {
		c.progress.State("done")
	}
	if err := cmd.Start(); err != nil {
		prepared.cleanup()
		return "", fmt.Errorf("start compiled app: %w", err)
	}
	prepared.releaseLaunch()
	c.process = cmd.Process
	waitCh := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		prepared.cleanup()
		waitCh <- err
	}()
	c.waitCh = waitCh
	if gate != nil {
		select {
		case <-gate.First():
		case err := <-waitCh:
			doneCh := make(chan error, 1)
			doneCh <- err
			c.waitCh = doneCh
			return "exited", nil
		case <-time.After(2 * time.Second):
		}
	}
	if prepared.reused {
		return "started, reused binary", nil
	}
	return "started", nil
}

// preparedRunBinary owns a temporary directory and may lease a stable launch path.
type preparedRunBinary struct {
	executable string
	tempDir    string
	lease      *os.File
	reused     bool
}

// releaseLaunch lets another command replace the link once the kernel has
// started the checked executable. Long-running children never hold the lock.
func (p *preparedRunBinary) releaseLaunch() {
	if p.lease != nil {
		_ = p.lease.Close()
		p.lease = nil
	}
}

// cleanup removes only the private directory, never the shared launch path.
func (p *preparedRunBinary) cleanup() {
	p.releaseLaunch()
	_ = os.RemoveAll(p.tempDir)
}

// preflightBinary proves the selected run package compiles before a candidate API contract can be published.
func (c *RunCmd) preflightBinary(root string, packagePath string) (preparedRunBinary, error) {
	outputDir, err := os.MkdirTemp("", "forj-run-preflight-")
	if err != nil {
		return preparedRunBinary{}, fmt.Errorf("prepare app compilation: %w", err)
	}
	prepared := preparedRunBinary{
		executable: filepath.Join(outputDir, runPreflightExecutableName()),
		tempDir:    outputDir,
	}

	cache := runCachePath(root, packagePath)
	if cache != "" && c.reuseExecutable(root, packagePath, &prepared, cache) {
		prepared.reused = true
		return prepared, nil
	}

	cmd := exec.Command("go", "build", "-o", prepared.executable, packagePath)
	cmd.Dir = root
	if c.Env != nil {
		cmd.Env = c.Env
	}
	output, err := cmd.CombinedOutput()
	if err == nil {
		if cache != "" {
			cacheRunBinary(prepared.executable, cache)
		}
		return prepared, nil
	}
	prepared.cleanup()
	if detail := strings.TrimSpace(string(output)); detail != "" {
		if c.progress != nil {
			c.progress.State("failed")
		}
		printBuildFailureDetail(detail)
	}
	return preparedRunBinary{}, fmt.Errorf("compile app target: %w", err)
}

// handlePipelineError releases output and terminates any app started before a later publication error surfaced.
func (c *RunCmd) handlePipelineError(pipelineErr error) error {
	if c.outputGate != nil {
		c.outputGate.Release()
	}
	if err := c.terminateStartedProcess(); err != nil {
		return errors.Join(pipelineErr, fmt.Errorf("clean up started app after pipeline failure: %w", err))
	}
	return pipelineErr
}

// terminateStartedProcess kills the exact compiled app child and drains Cmd.Wait so failures cannot leak it or leave a zombie.
func (c *RunCmd) terminateStartedProcess() error {
	if c.process == nil {
		return nil
	}
	process := c.process
	if err := process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	if c.waitCh != nil {
		<-c.waitCh
	}
	c.process = nil
	c.waitCh = nil
	return nil
}

// shouldPreserveTTY reports whether the generated app command should keep terminal streams attached.
func (c *RunCmd) shouldPreserveTTY() bool {
	return c.PreserveTTY || len(c.Args) > 0
}

// runOptions keeps the loader visible during compilation until the child needs the terminal.
func (c *RunCmd) runOptions() RunOptions {
	opts := RunOptions{
		Timings:           c.Timings,
		APIIndexStrict:    c.APIIndexStrict,
		TransientProgress: c.transientProgress,
	}
	if c.transientProgress {
		c.progress = newBuildProgressReporter(false, opts)
		opts.progress = c.progress
	}
	return opts
}

// shouldClearBeforeAppStart reports whether progress should clear before the app owns the TTY.
func shouldClearBeforeAppStart(transientProgress bool, preserveTTY bool) bool {
	return transientProgress && preserveTTY
}

// waitForRunProcess waits for the app process and forwards interrupts to it.
func (c *RunCmd) waitForRunProcess() error {
	if c.waitCh == nil {
		return errors.New("wait for app process: process was not started")
	}
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	return c.waitForRunProcessSignals(signals)
}

// waitForRunProcessSignals keeps signal delivery injectable while preserving the delegated App's final status.
func (c *RunCmd) waitForRunProcessSignals(signals <-chan os.Signal) error {
	return c.waitForRunProcessSignalsUsing(signals, func(signal os.Signal) error {
		return c.process.Signal(signal)
	})
}

// waitForRunProcessSignalsUsing keeps process signaling injectable without relying on platform-specific shell behavior in contract tests.
func (c *RunCmd) waitForRunProcessSignalsUsing(signals <-chan os.Signal, signalProcess func(os.Signal) error) error {
	var forwarded bool
	for {
		select {
		case err := <-c.waitCh:
			c.waitCh = nil
			c.process = nil
			return err
		case sig := <-signals:
			if c.outputGate != nil {
				c.outputGate.Release()
			}
			clearInterruptEcho()
			if c.process != nil && !forwarded {
				forwarded = true
				_ = signalProcess(sig)
			}
		}
	}
}

// ChildExitError preserves a delegated command's status after its output has streamed.
type ChildExitError struct {
	Code int
	Err  error
}

// Error returns the child process failure message.
func (e ChildExitError) Error() string {
	if e.Err == nil {
		return fmt.Sprintf("child process exited with code %d", e.Code)
	}
	return e.Err.Error()
}

// Unwrap returns the underlying process error.
func (e ChildExitError) Unwrap() error {
	return e.Err
}

// ChildExitCode lets the CLI exit without repeating a delegated command's diagnostics.
func ChildExitCode(err error) (int, bool) {
	var childErr ChildExitError
	if errors.As(err, &childErr) {
		return childErr.Code, true
	}
	return 0, false
}

// ProcessExitCode preserves shell signal statuses for delegated App and Compose commands.
func ProcessExitCode(err error) (int, bool) {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal()), true
		}
		return exitErr.ExitCode(), true
	}
	return 0, false
}

// runArgs returns the selected source package followed by arguments for its compiled app.
func (c *RunCmd) runArgs() ([]string, error) {
	return c.runArgsAt(c.Root)
}

// runArgsAt returns App arguments against the validated project root shared by every pipeline step.
func (c *RunCmd) runArgsAt(root string) ([]string, error) {
	packagePath, err := resolveDefaultAppPackage(root)
	if err != nil {
		return nil, err
	}
	args := make([]string, 0, len(c.Args)+1)
	args = append(args, packagePath)
	args = append(args, c.Args...)
	return args, nil
}

// launchCommand formats the command shown in pipeline progress.
func (c *RunCmd) launchCommand(args []string) string {
	return "compile and start " + strings.Join(args, " ")
}

// shouldUseTransientRunProgress reports whether pipeline output should clear before app output.
func shouldUseTransientRunProgress(timings bool) bool {
	if buildProgressEnabled() || debugEnabled() || timings {
		return false
	}
	return term.IsTerminal(int(os.Stderr.Fd()))
}

// clearInterruptEcho removes the terminal interrupt line before forwarded app shutdown output.
func clearInterruptEcho() {
	if term.IsTerminal(int(os.Stderr.Fd())) {
		fmt.Fprint(os.Stderr, "\r\x1b[2K")
	}
}

// firstOutputGate holds app output until transient pipeline progress can be cleared.
type firstOutputGate struct {
	first       chan struct{}
	release     chan struct{}
	firstOnce   sync.Once
	releaseOnce sync.Once
}

// newFirstOutputGate creates a gate for delaying the first app output.
func newFirstOutputGate() *firstOutputGate {
	return &firstOutputGate{
		first:   make(chan struct{}),
		release: make(chan struct{}),
	}
}

// First is closed when the app writes its first byte of output.
func (g *firstOutputGate) First() <-chan struct{} {
	return g.first
}

// Release allows buffered app output to continue to the terminal.
func (g *firstOutputGate) Release() {
	g.releaseOnce.Do(func() {
		close(g.release)
	})
}

// Writer wraps dst so writes signal first output and wait for release.
func (g *firstOutputGate) Writer(dst io.Writer) io.Writer {
	return firstOutputWriter{gate: g, dst: dst}
}

// signalFirst records that app output has started.
func (g *firstOutputGate) signalFirst() {
	g.firstOnce.Do(func() {
		close(g.first)
	})
}

// firstOutputWriter delays app output until its gate is released.
type firstOutputWriter struct {
	gate *firstOutputGate
	dst  io.Writer
}

// Write signals first output, waits for release, then forwards bytes.
func (w firstOutputWriter) Write(p []byte) (int, error) {
	w.gate.signalFirst()
	<-w.gate.release
	return w.dst.Write(p)
}
