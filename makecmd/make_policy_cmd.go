package makecmd

import (
	"fmt"
	"go/token"
	"path/filepath"
	"strings"

	"goforj.dev/command"
	"goforj.dev/makecmd/internal/maker"
	"goforj.dev/str/v3"
)

// PolicyCmd creates an application-owned decision in its domain package.
type PolicyCmd struct {
	Name   string
	DryRun bool
	Diff   bool
}

// Define exposes the domain and action as a single grouped maker name.
func (c *PolicyCmd) Define(cmd *command.Command) {
	cmd.Name("make:policy").Summary("Create a domain policy that denies until implemented")
	cmd.Arg(&c.Name).Help("Domain and action, for example articles:publish")
	cmd.Flag(&c.DryRun).Help("Preview the destination without writing files.")
	cmd.Flag(&c.Diff).Help("Show the proposed source without writing files.")
}

// Preboot allows policy creation without opening application services.
func (*PolicyCmd) Preboot() {}

// Run preserves edits to existing policies and rejects ambiguous domain paths.
func (c *PolicyCmd) Run() error {
	parts := strings.Split(c.Name, ":")
	if len(parts) < 2 {
		return fmt.Errorf("use a domain and action such as articles:publish")
	}
	for _, part := range parts {
		if !token.IsIdentifier(strings.ReplaceAll(part, "-", "_")) || strings.Trim(part, "-_") == "" {
			return fmt.Errorf("invalid policy name %q", part)
		}
	}
	dirs := maker.GeneratedPackagePathParts(parts[:len(parts)-1])
	if len(dirs) != len(parts)-1 || dirs[0] == "resources" {
		return fmt.Errorf("invalid policy domain %q", c.Name)
	}
	dir := filepath.Join(append([]string{"internal"}, dirs...)...)
	if err := maker.ValidateBehaviorDestination(dir); err != nil {
		return err
	}
	name := str.Of(parts[len(parts)-1]).Pascal().String() + "Policy"
	path := filepath.Join(dir, str.Of(name).Snake().String()+".go")
	src := fmt.Sprintf(`package %s

import (
 "context"
 "github.com/goforj/authz"
)

// %s denies access until the domain verifies the actor and target.
// Replace the string IDs with your domain types when the decision needs more context.
func %s(ctx context.Context, actorID, targetID string) error {
 if err:=ctx.Err();err!=nil{return err}
 return authz.ErrDenied
}
`, generatedPackageName(dir, "policies"), name, name)
	var plan makerPlan
	created, err := plan.createSource("Policy", path, []byte(src))
	if err != nil {
		return err
	}
	if c.DryRun || c.Diff {
		return plan.preview("Policy · "+c.Name, c.Diff)
	}
	if err := plan.apply(); err != nil {
		return err
	}
	if created {
		printMakerResult("Created", "Policy "+name, makerDetail("File", path))
	}
	return nil
}
