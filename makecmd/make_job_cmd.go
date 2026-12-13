package makecmd

import (
	"bytes"
	_ "embed"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"goforj.dev/command"
	"goforj.dev/console"
	"goforj.dev/makecmd/internal/maker"
	"goforj.dev/str/v3"
)

// JobCmd generates a job type and wires it into the app.
type JobCmd struct {
	Name          string
	OutputDir     string
	Queue         string
	Remove        bool
	DryRun        bool
	Diff          bool
	Open          bool
	NoOpen        bool
	MakeOpen      string
	EditorCommand string
}

// defaultJobOutputDir is the fallback package for ungrouped jobs.
const defaultJobOutputDir = "./internal/jobs"

// NewJobCmd creates the make:job generator command.
func NewJobCmd() *JobCmd {
	return &JobCmd{}
}

// Signature defines CLI metadata for this command.
func (c *JobCmd) Signature(spec *command.Command) {
	spec.Define("make:job", "Create a new job")
	spec.Arg(&c.Name).Help("Name of the job (e.g. SendInvoice)")
	spec.Flag(&c.OutputDir).Short('d').Help("Directory to write the job file to. Grouped names default to their owning package path.").Default("./internal/jobs")
	spec.Flag(&c.Queue).Short('q').Help("Queue name used by the job definition").Default("default")
	spec.Flag(&c.Remove).Help("Remove the generated job file and wiring instead of creating it.")
	spec.Flag(&c.DryRun).Help("Preview creation or removal without writing files.")
	spec.Flag(&c.Diff).Help("Preview creation with source changes without writing files.")
	spec.Flag(&c.Open).Short('o').Help("Open the generated job in your editor.")
	spec.Flag(&c.NoOpen).Help("Do not open the generated job, even when FORJ_MAKE_OPEN would.")
	spec.Flag(&c.MakeOpen).Env("FORJ_MAKE_OPEN").Default("never").Hidden()
	spec.Flag(&c.EditorCommand).Name("editor").Env("FORJ_EDITOR").Hidden()
}

// Preboot marks a command that can run before services are wired.
func (*JobCmd) Preboot() {}

// Run generates the job file and updates job wiring.
func (c *JobCmd) Run() error {
	var plan makerPlan
	if c.Diff && c.Remove {
		return fmt.Errorf("--diff is only supported for creation")
	}
	target := c.target()
	if c.Remove {
		return c.remove(target)
	}
	if err := maker.ValidateGeneratedFileOpenFlags(c.Open, c.NoOpen); err != nil {
		return err
	}

	created, err := c.writeJobFile(&plan, target.structName, target.taskName, target.outputPath)
	if err != nil {
		return err
	}

	wiring, err := c.updateJobWiring(&plan, target.structName)
	if err != nil {
		return err
	}
	if c.DryRun || c.Diff {
		return plan.preview("Job · "+c.Name, c.Diff)
	}
	if err := plan.apply(); err != nil {
		return err
	}
	if created || wiring != "" {
		action := "Updated"
		if created {
			action = "Created"
		}
		details := []console.KeyValue{makerDetail("File", target.outputPath), makerDetail("Queue", c.queueName())}
		if wiring != "" {
			details = append(details, makerDetail("Wiring", wiring))
		}
		printMakerResult(action, "Job "+target.taskName, details...)
	}

	return maker.MaybeOpenGeneratedFile(maker.GeneratedFileOpenOptions{
		Path:          target.outputPath,
		Line:          1,
		Open:          c.Open,
		NoOpen:        c.NoOpen,
		Mode:          c.MakeOpen,
		EditorCommand: c.EditorCommand,
	})
}

type jobTarget struct {
	outputPath string
	structName string
	taskName   string
}

// target resolves one conventional identity so creation and removal address the same job files.
func (c *JobCmd) target() jobTarget {
	if str.Of(c.OutputDir).TrimSpace().IsBlank() {
		c.OutputDir = defaultJobOutputDir
	}
	rawName := str.Of(c.Name).TrimSpace().String()
	structBase := rawName
	parts := str.Of(rawName).Split(":")
	if len(parts) > 1 {
		action := str.Of(parts[len(parts)-1]).TrimSpace().String()
		if action != "" && isDefaultJobOutputDir(c.OutputDir) {
			if packageParts := maker.GeneratedPackagePathParts(parts[:len(parts)-1]); len(packageParts) > 0 {
				c.OutputDir = filepath.Join(append([]string{".", "internal"}, packageParts...)...)
			}
		}
		structBase = action
	}

	structName := ensureJobSuffix(str.Of(structBase).Pascal().String())
	fileName := str.Of(structName).Snake().String() + ".go"
	outputPath := filepath.Join(c.OutputDir, fileName)

	return jobTarget{
		outputPath: outputPath,
		structName: structName,
		taskName:   generatedJobTypeName(rawName, structName),
	}
}

// generatedJobTypeName preserves grouped names as stable operator-facing job identities.
func generatedJobTypeName(rawName string, structName string) string {
	parts := str.Of(rawName).TrimSpace().Split(":")
	if len(parts) < 2 {
		return str.Of(structName).TrimSuffix("Job").ToLower().String()
	}

	names := make([]string, 0, len(parts))
	for _, part := range parts {
		name := str.Of(part).TrimSpace().Kebab().ToLower().String()
		if name != "" {
			names = append(names, name)
		}
	}
	if len(names) < 2 {
		return str.Of(structName).TrimSuffix("Job").ToLower().String()
	}
	return strings.Join(names, ":")
}

// remove deletes the job and its App registration together so deleted types cannot remain wired.
func (c *JobCmd) remove(target jobTarget) error {
	// A missing file can share a name with a live job in another file, such as HelloJob.
	if _, err := os.Stat(target.outputPath); os.IsNotExist(err) {
		if err := checkJobNames(target.outputPath, strings.TrimSuffix(target.structName, "Job")); err != nil && !os.IsNotExist(err) {
			return err
		}
	}

	var plan makerPlan
	if _, err := c.updateJobWiring(&plan, target.structName); err != nil {
		return err
	}
	return plan.finishRemoval(target.outputPath, c.DryRun)
}

// jobTmpl contains the generated job implementation template.
//
//go:embed job.tmpl
var jobTmpl []byte

// writeJobFile renders the job implementation into the jobs package.
func (c *JobCmd) writeJobFile(plan *makerPlan, structName, taskName, outputPath string) (bool, error) {
	if err := maker.ValidateBehaviorDestination(filepath.Dir(outputPath)); err != nil {
		return false, err
	}

	var buf bytes.Buffer
	tmpl := template.Must(template.New("job").Parse(string(jobTmpl)))
	err := tmpl.Execute(&buf, map[string]string{
		"PackageName": generatedPackageName(c.OutputDir, "jobs"),
		"Name":        strings.TrimSuffix(structName, "Job"),
		"TaskName":    taskName,
		"QueueName":   c.queueName(),
	})
	if err != nil {
		return false, err
	}

	if err := checkJobNames(outputPath, strings.TrimSuffix(structName, "Job")); err != nil {
		return false, err
	}
	return plan.createSource("Job", outputPath, buf.Bytes())
}

// checkJobNames protects package declarations while allowing methods such as Service.SendInvoice.
func checkJobNames(path, action string) error {
	dir := filepath.Dir(path)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || name == filepath.Base(path) || strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") {
			continue
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		source := filepath.Join(dir, name)
		file, err := parser.ParseFile(token.NewFileSet(), source, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		for _, decl := range file.Decls {
			var names []*ast.Ident
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil {
					names = append(names, d.Name)
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch v := spec.(type) {
					case *ast.TypeSpec:
						names = append(names, v.Name)
					case *ast.ValueSpec:
						names = append(names, v.Names...)
					}
				}
			}
			for _, id := range names {
				switch id.Name {
				case action, action + "Job", "Handle" + action:
					return fmt.Errorf("%s already declares %s, choose a different job name", source, id.Name)
				}
			}
		}
	}
	return nil
}

// updateJobWiring keeps each standalone handler in its owning App without adding a Wire provider.
func (c *JobCmd) updateJobWiring(plan *makerPlan, structName string) (string, error) {
	injectPath := maker.ActiveAppWireFile("inject_jobs_app.go", "./wire/inject_jobs_app.go")
	moduleName, err := getGoModuleName()
	if err != nil {
		return "", err
	}
	pkgRef := generatedPackageRef(c.OutputDir, "jobs")
	importPath := moduleName + "/" + strings.TrimPrefix(filepath.ToSlash(c.OutputDir), "./")
	name := strings.TrimSuffix(structName, "Job")
	handler := fmt.Sprintf("\t%s.%s.Register(queueManager, %s.Handle%s)", pkgRef, structName, pkgRef, name)
	lines, _, err := plan.readLines(injectPath)
	if err != nil {
		return "", fmt.Errorf("reading inject_jobs_app.go: %w", err)
	}

	// Only remove an old provider when its generated registration is present.
	param := str.Of(pkgRef).Camel().String() + structName
	legacy := fmt.Sprintf("queueManager.Register(%s.%sTypeName, %s.HandleTask)", pkgRef, structName, param)
	if containsLine(lines, legacy) {
		lines, _ = removeExactLine(lines, legacy)
		lines, _ = removeExactLine(lines, pkgRef+".New"+structName+",")
		lines, _ = removeExactLine(lines, param+" *"+pkgRef+"."+structName+",")
	}
	if c.Remove {
		lines, _ = removeExactLine(lines, handler)
		lines = removeGoImportIfUnused(lines, importPath)
	} else {
		pkgName := generatedPackageName(c.OutputDir, "jobs")
		lines = insertImportIfMissing(lines, importPath, importAliasForPackageRef(pkgName, pkgRef))
		if !containsLine(lines, handler) {
			var inserted bool
			lines, inserted = insertJobHandlerRegistration(lines, handler)
			if !inserted {
				return "", fmt.Errorf("inject_jobs_app.go is missing the registerJobHandlers boundary")
			}
		}
	}
	if !c.Remove {
		before := len(plan.edits)
		if err := plan.goLines(injectPath, lines, handler); err != nil {
			return "", err
		}
		if len(plan.edits) > before {
			return injectPath, nil
		}
		return "", nil
	}
	return "", plan.goLines(injectPath, lines)
}

// insertJobHandlerRegistration preserves one stable generator seam without rewriting framework-owned worker code.
func insertJobHandlerRegistration(lines []string, handlerLine string) ([]string, bool) {
	for i, line := range lines {
		if strings.TrimSpace(line) == "return &jobHandlerRegistration{}" {
			return append(lines[:i], append([]string{handlerLine}, lines[i:]...)...), true
		}
	}
	return lines, false
}

// ensureJobSuffix appends Job when name does not already use that suffix.
func ensureJobSuffix(name string) string {
	clean := str.Of(name).TrimSpace()
	if clean.IsBlank() {
		return "ExampleJob"
	}
	if clean.HasSuffix("Job") && clean.String() != "Job" {
		return clean.String()
	}
	return clean.String() + "Job"
}

// isDefaultJobOutputDir reports whether the user left the job output at its default.
func isDefaultJobOutputDir(outputDir string) bool {
	return filepath.Clean(outputDir) == filepath.Clean(defaultJobOutputDir)
}

// queueName selects the routing default for the generated definition.
func (c *JobCmd) queueName() string {
	queueName := str.Of(c.Queue).TrimSpace()
	if queueName.IsBlank() {
		return "default"
	}
	return queueName.String()
}
