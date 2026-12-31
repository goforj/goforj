package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"goforj.dev/command"
	"goforj.dev/internal/atomicfile"
)

// SettingsCmd saves the active release's private inputs independently of the Docker daemon.
type SettingsCmd struct {
	Target string
	Out    string
}

// Define makes writing credentials an explicit action with no stdout fallback.
func (c *SettingsCmd) Define(cmd *command.Command) {
	cmd.Name("deploy:settings").Summary("Save a private copy of the deployed settings and Compose override")
	cmd.Description(`Save the current release's .env, Compose override and referenced files.
  forj deploy:settings --target production --out "$HOME/shop-settings"

Choose a new directory outside Git and GoForj Projects. Protect this copy
like a password. Check deploy:status for routes and published ports.
Back up App files, databases and Ingress data separately.

To change a setting, edit the saved .env and submit the complete file.
  forj deploy --target production --env-file "$HOME/shop-settings/.env"`)
	cmd.Flag(&c.Target).Help("Deployment target in deploy.yaml")
	cmd.Flag(&c.Out).Required().Help("New private directory outside the checkout")
}

// Run reads one validated host snapshot. It never starts services, fetches
// build artifacts or saves the operator's selection.
func (c *SettingsCmd) Run(ctx context.Context) error {
	dir, err := settingsDestination(c.Out)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	_, h, err := openDeployment(ctx, c.Target)
	if err != nil {
		return err
	}
	if h.record.Pending != nil {
		return fmt.Errorf("deployment unfinished. Check %s and finish recovery before saving settings", deploymentCommand(h.name, "deploy:status"))
	}
	if err := h.record.saveSettings(dir); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Saved private settings for %s on %s to %s. Back up App files, databases and Ingress separately.\n", h.project, h.label(), dir)
	return nil
}

// settingsDestination follows aliases such as /tmp before checking ancestors.
// An existing output directory could contain links or an older recovery copy.
func settingsDestination(out string) (string, error) {
	if strings.TrimSpace(out) == "" || out == "-" {
		return "", errors.New("use --out with a new private directory outside the checkout")
	}
	dir, err := filepath.Abs(out)
	if err != nil {
		return "", err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(dir))
	if err != nil {
		return "", fmt.Errorf("check the parent directory for --out: %w", err)
	}
	dir = filepath.Join(parent, filepath.Base(dir))
	if _, err := os.Lstat(dir); err == nil {
		return "", fmt.Errorf("%s already exists. Choose a new --out directory", dir)
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("check --out: %w", err)
	}
	for current := parent; ; current = filepath.Dir(current) {
		for _, marker := range []string{".git", ".goforj.yml"} {
			if _, err := os.Lstat(filepath.Join(current, marker)); err == nil {
				return "", errors.New("choose an --out directory outside Git checkouts and GoForj Projects to keep deployment credentials private")
			} else if !os.IsNotExist(err) {
				return "", err
			}
		}
		if current == filepath.Dir(current) {
			return dir, nil
		}
	}
}

// saveSettings writes the complete .env last so an interrupted copy never
// looks ready for --env-file. The destination must belong to this invocation.
func (s hostRecord) saveSettings(dir string) (result error) {
	if settingsDigest(s.Environment, s.Override, s.Files) != s.History.Active.Inputs {
		return errors.New("host settings differ from the recorded release. Check the deployment before saving a recovery copy")
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return fmt.Errorf("create private --out directory: %w", err)
	}
	defer func() {
		if result != nil {
			result = errors.Join(result, os.RemoveAll(dir))
		}
	}()
	if err := s.Files.restore(dir); err != nil {
		return err
	}
	if s.Override != nil {
		if err := atomicfile.Write(filepath.Join(dir, "compose.override.yaml"), s.Override, 0600); err != nil {
			return err
		}
	}
	return atomicfile.Write(filepath.Join(dir, ".env"), s.Environment, 0600)
}
