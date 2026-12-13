package makecmd

import (
	"fmt"
	"go/ast"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/ast/astutil"
)

// prepareCryptImports runs after removing the old hooks. Custom code can still
// depend on v1, so remove a legacy import only when nothing else uses it.
func prepareCryptImports(fset *token.FileSet, file *ast.File, def *ModelDefinition) error {
	qualifier := "crypt"
	for _, spec := range file.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		if path != cryptImportPath || spec.Name == nil {
			continue
		}
		qualifier = spec.Name.Name
		if qualifier == "_" || qualifier == "." {
			return fmt.Errorf("use a named import for %s before generating encrypted model hooks", cryptImportPath)
		}
		def.HookSource = strings.ReplaceAll(def.HookSource, ":= crypt.", ":= "+qualifier+".")
	}
	for _, spec := range slices.Clone(file.Imports) {
		path, _ := strconv.Unquote(spec.Path.Value)
		if path != "goforj.dev/crypt" && path != "github.com/goforj/crypt" {
			continue
		}
		alias := ""
		if spec.Name != nil {
			alias = spec.Name.Name
		}
		if !astutil.UsesImport(file, path) {
			astutil.DeleteNamedImport(fset, file, alias, path)
			continue
		}
		if alias == qualifier || (alias == "" && qualifier == "crypt") {
			return fmt.Errorf("alias %s in custom code or migrate it to %s before generating encrypted model hooks", path, cryptImportPath)
		}
	}
	return nil
}
