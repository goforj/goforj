package makecmd

import (
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"goforj.dev/str/v3"
	"golang.org/x/tools/go/ast/astutil"

	"goforj.dev/makecmd/internal/maker"
)

// refreshWireGeneratedFile updates generated wiring after a provider set changes.
func refreshWireGeneratedFile(path string) error {
	cleanPath := filepath.Clean(path)
	if filepath.Base(cleanPath) == "wire_gen.go" || filepath.Base(filepath.Dir(cleanPath)) != "wire" {
		return nil
	}

	wireDir := filepath.Dir(cleanPath)
	if _, err := os.Stat(filepath.Join(wireDir, "wire.go")); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	cmd := exec.Command("go", "run", "github.com/goforj/wire/cmd/wire@v1.4.0")
	if wirePath, err := exec.LookPath("wire"); err == nil {
		cmd = exec.Command(wirePath)
	}
	cmd.Dir = wireDir
	cmd.Env = append(os.Environ(), "WIRE_INCREMENTAL=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("wire generate %s: %w\n%s", wireDir, err, strings.TrimSpace(string(output)))
	}
	return nil
}

// containsLine checks membership before adding an entry to an existing source block.
func containsLine(lines []string, target string) bool {
	for _, line := range lines {
		if strings.TrimSpace(line) == strings.TrimSpace(target) {
			return true
		}
	}
	return false
}

// removeExactLine removes a known registration while preserving unrelated lines.
func removeExactLine(lines []string, target string) ([]string, bool) {
	removed := false
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) == strings.TrimSpace(target) {
			removed = true
			continue
		}
		out = append(out, line)
	}
	return out, removed
}

// removeExactBlock removes a known multiline registration while preserving surrounding source.
func removeExactBlock(lines []string, block []string) ([]string, bool) {
	if len(block) == 0 || len(lines) < len(block) {
		return lines, false
	}
	for i := 0; i <= len(lines)-len(block); i++ {
		matched := true
		for j := range block {
			if strings.TrimSpace(lines[i+j]) != strings.TrimSpace(block[j]) {
				matched = false
				break
			}
		}
		if matched {
			out := append([]string{}, lines[:i]...)
			out = append(out, lines[i+len(block):]...)
			return out, true
		}
	}
	return lines, false
}

// insertBeforeClosingBrace adds a field to the selected generated struct.
func insertBeforeClosingBrace(lines []string, structStartMarker string, insert string) []string {
	inStruct := false
	for i, line := range lines {
		if strings.TrimSpace(line) == structStartMarker+"}" {
			indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
			replacement := []string{indent + structStartMarker, insert, indent + "}"}
			return append(lines[:i], append(replacement, lines[i+1:]...)...)
		}
		if strings.TrimSpace(line) == structStartMarker {
			inStruct = true
			continue
		}
		if inStruct && strings.TrimSpace(line) == "}" {
			return append(lines[:i], append([]string{insert}, lines[i:]...)...)
		}
	}
	return lines
}

// insertIntoFuncParams edits only the selected function's parameter list, even when it is empty.
func insertIntoFuncParams(lines []string, funcName, insert string) []string {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", strings.Join(lines, "\n"), parser.SkipObjectResolution)
	if err != nil {
		return lines
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if ok && fn.Recv == nil && fn.Name.Name == funcName {
			params := fn.Type.Params
			return insertArgument(lines, fset.PositionFor(params.Opening, false), fset.PositionFor(params.Closing, false), insert)
		}
	}
	return lines
}

// getGoModuleName reads the module directive used for imports in generated source.
func getGoModuleName() (string, error) {
	data, err := os.ReadFile("go.mod")
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		line := str.Of(line).TrimSpace()
		if line.HasPrefix("module ") {
			return line.TrimPrefix("module ").TrimSpace().String(), nil
		}
	}
	return "", fmt.Errorf("module name not found")
}

// ensureCmdSuffix keeps generated command types consistent with their Wire registrations.
func ensureCmdSuffix(name string) string {
	clean := str.Of(name).TrimSpace()
	if clean.IsBlank() {
		return "ExampleCmd"
	}
	if clean.HasSuffix("Cmd") {
		return clean.String()
	}
	return clean.String() + "Cmd"
}

// importAliasForPackageRef preserves the package reference used by generated selectors.
func importAliasForPackageRef(packageName string, packageRef string) string {
	if packageName == packageRef {
		return ""
	}
	return packageRef
}

// generatedPackageName returns the Go package declaration name for an output directory.
// For example, internal/billing_portal becomes billingportal, and an empty basename returns the fallback.
func generatedPackageName(outputDir string, fallback string) string {
	name := maker.GeneratedPackageSegment(filepath.Base(outputDir))
	if name == "" {
		return fallback
	}
	return name
}

// generatedPackageRef returns the Go import reference used when wiring generated packages.
// For example, internal/billing_portal becomes billingportal, and internal/billing/usage_reports becomes billingUsagereports.
func generatedPackageRef(outputDir string, fallback string) string {
	rel := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(outputDir)), "./")
	parts := strings.Split(rel, "/")
	if len(parts) > 1 && parts[0] == "internal" {
		parts = parts[1:]
	}
	if len(parts) == 0 {
		return generatedPackageName(outputDir, fallback)
	}

	var b strings.Builder
	for i, part := range parts {
		clean := maker.GeneratedPackageSegment(part)
		if clean == "" {
			continue
		}
		if i == 0 {
			b.WriteString(str.Of(clean).Camel().String())
			continue
		}
		b.WriteString(str.Of(clean).Pascal().String())
	}
	if b.Len() == 0 {
		return generatedPackageName(outputDir, fallback)
	}
	return b.String()
}

// insertImportIfMissing keeps explicitly named imports and App comments intact.
func insertImportIfMissing(lines []string, path string, alias string) []string {
	return editImport(lines, path, alias, false)
}

// removeGoImportIfUnused keeps imports referenced by other registrations in the same file.
func removeGoImportIfUnused(lines []string, path string) []string {
	return editImport(lines, path, "", true)
}

// editImport uses the Go syntax tree so comments, grouped imports and string literals survive edits.
func editImport(lines []string, path, alias string, remove bool) []string {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", strings.Join(lines, "\n"), parser.ParseComments)
	if err != nil {
		return lines
	}
	for _, imp := range file.Imports {
		value, _ := strconv.Unquote(imp.Path.Value)
		if value != path {
			continue
		}
		if !remove || astutil.UsesImport(file, path) {
			return lines
		}
		if imp.Name != nil {
			alias = imp.Name.Name
		}
	}
	if remove {
		if !astutil.DeleteNamedImport(fset, file, alias, path) {
			return lines
		}
	} else {
		astutil.AddNamedImport(fset, file, alias, path)
	}
	var out strings.Builder
	if err := format.Node(&out, fset, file); err != nil {
		return lines
	}
	return strings.Split(out.String(), "\n")
}

// insertIntoCallBlock uses Go positions so nested calls and comments cannot move a provider into the wrong set.
func insertIntoCallBlock(path string, lines []string, startMarker, insert string) ([]string, error) {
	fset := token.NewFileSet()
	src := strings.Join(lines, "\n")
	file, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	want := strings.TrimSuffix(strings.TrimSpace(insert), ",")
	for node := range ast.Preorder(file) {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			continue
		}
		open, close := fset.PositionFor(call.Lparen, false), fset.PositionFor(call.Rparen, false)
		first := open.Line - 1
		before := lines[first][:open.Column]
		if strings.TrimSpace(before) != startMarker {
			continue
		}
		for _, arg := range call.Args {
			if src[fset.PositionFor(arg.Pos(), false).Offset:fset.PositionFor(arg.End(), false).Offset] == want {
				return lines, nil
			}
		}
		if updated := insertArgument(lines, open, close, insert); len(updated) > len(lines) {
			return updated, nil
		}
		break
	}
	return nil, fmt.Errorf("cannot register %s in %s, check %s", want, path, startMarker)
}

// insertAfterMarkerIfMissing keeps repeated registration edits idempotent.
func insertAfterMarkerIfMissing(lines []string, marker string, insert string) []string {
	if containsLine(lines, insert) {
		return lines
	}
	for i, line := range lines {
		if strings.Contains(line, marker) {
			return append(lines[:i+1], append([]string{insert}, lines[i+1:]...)...)
		}
	}
	return lines
}

// insertArgument expands a compact list or appends before the matching closing parenthesis.
func insertArgument(lines []string, open, close token.Position, insert string) []string {
	first, last := open.Line-1, close.Line-1
	before := lines[first][:open.Column]
	if containsLine(lines[first:last+1], insert) {
		return lines
	}
	if first != last {
		if strings.TrimSpace(lines[last][:close.Column-1]) != "" {
			return lines
		}
		return append(lines[:last], append([]string{insert}, lines[last:]...)...)
	}
	// Expand a one-line call without dropping existing arguments or its trailing comment.
	line := lines[first]
	indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
	replacement := []string{before}
	if existing := strings.TrimSpace(line[open.Column : close.Column-1]); existing != "" {
		replacement = append(replacement, indent+"\t"+strings.TrimSuffix(existing, ",")+",")
	}
	replacement = append(replacement, insert, indent+line[close.Column-1:])
	return append(lines[:first], append(replacement, lines[first+1:]...)...)
}
