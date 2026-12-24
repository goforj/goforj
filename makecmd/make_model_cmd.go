package makecmd

import (
	"fmt"
	"go/ast"
	"path/filepath"

	"goforj.dev/command"
	"goforj.dev/makecmd/internal/maker"
	"goforj.dev/str/v3"
)

// ModelCmd scaffolds editable models and refreshes their shared query bindings.
type ModelCmd struct {
	Table, Output, Package             string
	Encrypt, Compress                  []string
	Remove, DryRun, Diff, Open, NoOpen bool
	MakeOpen, EditorCommand            string
	ormSource                          func() (string, string, error)
}

// NewModelCmd resolves the App's dialect and database only when the maker runs.
func NewModelCmd(source func() (string, string, error)) *ModelCmd {
	return &ModelCmd{ormSource: source, Output: "./internal/models"}
}

// Define declares CLI metadata for this command.
func (c *ModelCmd) Define(cmd *command.Command) {
	cmd.Name("make:model").Summary("Scaffold a model and refresh typed ORM queries")
	cmd.Description(c.Help())
	cmd.Arg(&c.Table).Help("Table name to generate model for")
	cmd.Flag(&c.Output).Help("Directory to write the model to").Default("./internal/models")
	cmd.Flag(&c.Package).Help("Package under internal to write the model to").Short('p')
	cmd.Flag(&c.Encrypt).Help("Comma-separated column or field names to encrypt").Name("encrypt")
	cmd.Flag(&c.Compress).Help("Comma-separated column or field names to compress").Name("compress")
	cmd.Flag(&c.Remove).Help("Remove a scaffold and refresh its package bindings.")
	cmd.Flag(&c.DryRun).Help("Preview creation or removal without writing files.")
	cmd.Flag(&c.Diff).Help("Preview creation with source changes without writing files.")
	cmd.Flag(&c.Open).Short('o').Help("Open the generated model in your editor.")
	cmd.Flag(&c.NoOpen).Help("Do not open the generated model, even when FORJ_MAKE_OPEN would.")
	cmd.Flag(&c.MakeOpen).Env("FORJ_MAKE_OPEN").Default("never").Hidden()
	cmd.Flag(&c.EditorCommand).Name("editor").Env("FORJ_EDITOR").Hidden()
}

// Help defines extended CLI help for this command.
func (*ModelCmd) Help() string {
	return maker.CommandExamples(
		maker.CommandExample("make:model", "users"),
		maker.CommandExample("make:model", "posts", "--package", "blog"),
	)
}

// Run executes the make:model command.
func (c *ModelCmd) Run() error {
	if c.Diff && c.Remove {
		return fmt.Errorf("--diff is only supported for creation")
	}
	if err := c.checkModelMode(); err != nil {
		return err
	}

	if err := maker.ValidateGeneratedFileOpenFlags(c.Open, c.NoOpen); err != nil {
		return err
	}

	var plan makerPlan
	updated, filename, err := c.runNative(&plan)
	if err != nil {
		return err
	}

	if c.Remove {
		return plan.finishRemoval(filename, c.DryRun)
	}
	if c.DryRun || c.Diff {
		return plan.preview("Model · "+c.Table, c.Diff)
	}
	if err := plan.apply(); err != nil {
		return err
	}
	action := "Created"
	if updated {
		action = "Updated"
	}
	printMakerResult(action, "Model "+c.modelName(),
		makerDetail("File", filename),
		makerDetail("Table", c.Table),
	)
	return maker.MaybeOpenGeneratedFile(maker.GeneratedFileOpenOptions{
		Path:          filename,
		Line:          1,
		Open:          c.Open,
		NoOpen:        c.NoOpen,
		Mode:          c.MakeOpen,
		EditorCommand: c.EditorCommand,
	})
}

// modelName derives the generated Go type from the selected table.
func (c *ModelCmd) modelName() string {
	table := str.Of(c.Table).TrimSpace().String()
	if table == "" {
		return ""
	}
	return str.Of(table).Singular().Pascal().String()
}

// receiverTypeName returns the receiver type name.
func receiverTypeName(expr ast.Expr) string {
	switch v := expr.(type) {
	case *ast.Ident:
		return v.Name
	case *ast.StarExpr:
		if ident, ok := v.X.(*ast.Ident); ok {
			return ident.Name
		}
	}
	return ""
}

// outputDir resolves the output directory for the generated model.
func (c *ModelCmd) outputDir() string {
	pkg := str.Of(c.Package).TrimSpace().String()
	if str.Of(pkg).IsEmpty() {
		return c.Output
	}

	pkg = str.Of(pkg).Trim("/").TrimPrefix("internal" + "/").String()
	return filepath.Join(append([]string{"internal"}, maker.GeneratedPackagePathPartsFromPath(pkg)...)...)
}
