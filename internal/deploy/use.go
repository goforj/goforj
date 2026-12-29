package deploy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"text/tabwriter"
	"time"

	"goforj.dev/command"
	"golang.org/x/term"
)

// UseCmd opens a target for this terminal without changing the checkout or other shells.
type UseCmd struct {
	Target string
}

// Define keeps target discovery available before Docker or a remote host is reachable.
func (c *UseCmd) Define(cmd *command.Command) {
	cmd.Name("use").Summary("List deployment targets or open a deployment console")
	cmd.Arg(&c.Target).Optional().Help("Target from deploy/<target>.yml")
	cmd.Description(`Usage
  forj use                 List this Project's targets without connecting
  forj use production      Open the production console
  forj use production ps   Run one command without opening a console

In the console, run ps, logs -f, about or a named App command such as admin about.
Type help for commands. Type exit or press Ctrl+D to return to your shell.
The selection lasts only for this console. It does not change APP_ENV.
One-off commands and scripts skip the console's confirmation prompts.`)
}

// Run verifies the destination before presenting any prompt as a live deployment.
func (c *UseCmd) Run(ctx context.Context) error {
	if c.Target == "" {
		return listTargets(os.Stdout)
	}
	d, err := selectTarget(c.Target, nil)
	if err != nil {
		return err
	}
	if !deploymentTerminal() || !term.IsTerminal(int(os.Stdout.Fd())) {
		return fmt.Errorf("forj use needs an interactive terminal outside CI. Run %s ps for a single command", d.prefix)
	}
	ctx, err = pinDockerContext(ctx, d.Host)
	if err != nil {
		return err
	}
	release, err := d.pinTarget(ctx)
	if err != nil {
		return err
	}
	d.prefix = ""
	session := consoleSession{
		selectedDeployment: *d, target: c.Target, host: deploymentDockerChoice(ctx, d.Host), release: release,
		terminal: newConsoleTerminal(os.Stdin, os.Stderr),
	}
	return session.run(ctx)
}

// listTargets keeps broken bindings visible without hiding the other available targets.
func listTargets(out io.Writer) error {
	names, err := targetNames()
	if err != nil {
		return err
	}
	if len(names) == 0 {
		bundle, err := selectDeployment(nil)
		if err != nil {
			return err
		}
		if bundle != nil {
			_, err := fmt.Fprintf(out, "This bundle already targets %s on %s. Run forj ps or forj --help here.\n", bundle.Project, targetLabel(bundle.Host))
			return err
		}
		_, err = fmt.Fprintln(out, "No deployment targets here. Run forj deploy from a Project root to create production.")
		return err
	}
	w := tabwriter.NewWriter(out, 0, 2, 3, ' ', 0)
	fmt.Fprintln(w, "TARGET\tPROJECT\tHOST")
	var example string
	for _, name := range names {
		d, err := selectTarget(name, nil)
		if err != nil {
			fmt.Fprintf(w, "%s\t-\tCheck deploy/%s.yml\n", name, name)
			continue
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", name, d.Project, targetLabel(d.Host))
		if example == "" {
			example = name
		} else {
			example = "TARGET"
		}
	}
	if example != "" {
		fmt.Fprintln(w, "\nOpen a console with forj use "+example)
	}
	return w.Flush()
}

// pinTarget records the daemon even for operator-owned bindings without release history.
func (d selectedDeployment) pinTarget(ctx context.Context) (*deploymentRelease, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if d.saved {
		release, err := verifyTarget(ctx, d.Binding, "ps")
		if err == nil && release == nil {
			return nil, errors.New("no saved deployment in this checkout. Run forj deploy first")
		}
		return release, err
	}
	id, _, err := deploymentDockerInfo(ctx, d.Host, "{{.ID}}")
	if err != nil {
		return nil, err
	}
	if id == "" {
		return nil, errors.New("cannot verify the Docker daemon for this console")
	}
	return &deploymentRelease{Project: d.Project, Daemon: id}, nil
}
