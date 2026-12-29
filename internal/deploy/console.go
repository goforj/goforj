package deploy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"reflect"
	"slices"
	"strings"
)

// consoleSession owns one target for the lifetime of the foreground CLI process.
type consoleSession struct {
	selectedDeployment
	target   string
	host     string
	release  *deploymentRelease
	terminal *consoleTerminal
}

// projectLabel omits the target suffix GoForj adds to generated Compose names.
func (s *consoleSession) projectLabel() string {
	if s.saved {
		return strings.TrimSuffix(s.Project, "-"+s.target)
	}
	return s.Project
}

// prompt keeps the target and host visible even when color is disabled.
func (s *consoleSession) prompt() string {
	label := "[" + s.target + "]"
	if os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" {
		color := "\x1b[1;33m"
		if s.target == "production" {
			color = "\x1b[1;31m"
		}
		label = color + label + "\x1b[0m"
	}
	return fmt.Sprintf("%s %s · %s > ", label, s.projectLabel(), s.host)
}

// errConsoleExit keeps EOF from a failed command distinct from leaving the prompt.
var errConsoleExit = errors.New("exit deployment console")

// run handles command failures inside the console so they cannot drop the user into a local shell.
func (s *consoleSession) run(ctx context.Context) error {
	fmt.Fprintf(os.Stderr, "Try ps, %s or logs -f. Type help for commands or exit to return to your shell.\n", deploymentAbout("", s.Apps))
	for ctx.Err() == nil {
		line, err := s.terminal.readLine(s.prompt(), s.complete)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil && !errors.Is(err, errConsoleInterrupt) {
			return err
		}
		if err == nil {
			err = s.execute(ctx, line)
		}
		switch {
		case errors.Is(err, errConsoleExit):
			return nil
		case errors.Is(err, errConsoleInterrupt):
			fmt.Fprintln(os.Stderr, "Canceled.")
		case err != nil:
			fmt.Fprintln(os.Stderr, err)
		}
	}
	return ctx.Err()
}

// execute keeps command parsing local. No input is evaluated by a host shell.
func (s *consoleSession) execute(ctx context.Context, line string) error {
	args, err := consoleArgs(line)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return nil
	}
	switch {
	case args[0] == "exit" && len(args) == 1:
		return errConsoleExit
	case args[0] == "use":
		return errors.New("type exit before opening another target with forj use <target>")
	case args[0] == "ps" && (len(args) == 1 || len(args) == 2 && (args[1] == "-a" || args[1] == "--all")):
		// Keep long image IDs out of the prompt. Explicit formats and scripts use Compose's output.
		args = append(args, "--format", `table {{.Service}}\t{{.Status}}\t{{.Ports}}`)
	case args[0] == "deploy:status":
		return errors.New("run ps to inspect services on this target")
	case args[0] == "deploy:logs" || args[0] == "deploy:log":
		return errors.New("run logs -f to follow logs on this target")
	case strings.HasPrefix(args[0], "deploy:"):
		if !s.saved {
			return fmt.Errorf("%s manages the source Project's production release. Type help for commands on %s", args[0], s.target)
		}
		return errors.New("type exit and run deployment commands from the Project root")
	}
	d := s.selectedDeployment
	d.args = args
	// Docker shares the foreground process group. Ctrl+C stops a log tail without exiting the console.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	cmd, err := d.dispatch(ctx, os.Stdout, s.release, s.approve)
	if ctx.Err() != nil {
		return errConsoleInterrupt
	}
	if err != nil || cmd == nil {
		return err
	}
	if cmd.Stdin == nil {
		cmd.Stdin = os.Stdin
	}
	cmd.Stdout = os.Stdout
	err = cmd.Run()
	if ctx.Err() != nil {
		return errConsoleInterrupt
	}
	return err
}

// approve rechecks the binding after confirmation so edits during the prompt cannot redirect a command.
func (s *consoleSession) approve(app string, argv []string) error {
	if err := s.confirm(app, argv); err != nil {
		return err
	}
	d, err := selectTarget(s.target, nil)
	if err != nil {
		return err
	}
	if d.generated != s.generated || !reflect.DeepEqual(d.Binding, s.Binding) {
		return errors.New("the deployment target changed. Exit and reopen the deployment console")
	}
	return nil
}

// confirm treats unknown App commands as potential writes even on a target called development.
func (s *consoleSession) confirm(app string, argv []string) error {
	var warning string
	typed := true
	switch {
	case app != "":
		if appInspection(argv) {
			return nil
		}
		switch {
		case slices.Equal(argv, []string{"status"}):
			warning = "For service status, run ps. The App command \"status\" may change data."
		case appCommandHelp(argv):
			warning = fmt.Sprintf("Help runs inside %q. This command may still change data.", app)
		default:
			warning = fmt.Sprintf("This command can change data in %q.", app)
		}
	case argv[0] == "down":
		warning = "This stops and removes containers and networks. Named volumes are kept."
	case argv[0] == "deploy":
		warning = "This rebuilds services and may run migrations."
	case changesStack(argv[0]):
		typed = false
		warning = fmt.Sprintf("Running %s can interrupt service.", argv[0])
	default:
		return nil
	}
	fmt.Fprintf(os.Stderr, "[%s] %s · %s\n%s\n", s.target, s.projectLabel(), s.host, warning)
	prompt := "Continue? [y/N] "
	if typed {
		prompt = "Type " + s.Project + " to continue: "
	}
	answer, err := s.terminal.readLine(prompt, nil)
	if errors.Is(err, io.EOF) {
		return errConsoleExit
	}
	if err != nil {
		return err
	}
	if typed && answer == s.Project || !typed && (strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes")) {
		return nil
	}
	return errConsoleInterrupt
}

// complete offers only known commands and services. Tab never contacts Docker.
func (s *consoleSession) complete(line string, pos int, key rune) (string, int, bool) {
	if key != '\t' || pos != len(line) {
		return "", 0, false
	}
	start := strings.LastIndexAny(line, " \t") + 1
	args := strings.Fields(line[:start])
	if len(args) > 0 && args[0] == "forj" {
		args = args[1:]
	}
	names := s.completions(args)
	if len(args) == 0 {
		names = append(names, "exit")
	}
	var matches []string
	for _, name := range names {
		if strings.HasPrefix(name, line[start:]) && (name == "--" || deploymentContextName.MatchString(strings.TrimLeft(name, "-"))) {
			matches = append(matches, name)
		}
	}
	slices.Sort(matches)
	matches = slices.Compact(matches)
	if len(matches) == 1 {
		line = line[:start] + matches[0] + " "
	} else if len(matches) > 1 {
		fmt.Fprint(os.Stderr, "\r\n", strings.Join(matches, "  "), "\r\n", s.prompt(), line)
	}
	return line, len(line), true
}
