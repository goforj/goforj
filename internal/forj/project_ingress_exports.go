package forj

import (
	"encoding/json"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"slices"
)

// ingressExportFiles locates compiler export data for the packages used by generated carrier signatures.
func ingressExportFiles(workspace projectRenderWorkspace, imports []string) map[string]string {
	exact := make(map[string]string)
	if _, err := os.Stat(workspace.path("go.mod")); err != nil {
		return exact
	}
	slices.Sort(imports)
	args := append([]string{"list", "-mod=readonly", "-deps", "-export", "-e", "-json=ImportPath,Export"}, slices.Compact(imports)...)
	command := exec.Command("go", args...)
	command.Dir = workspace.path()
	stdout, err := command.StdoutPipe()
	if err != nil || command.Start() != nil {
		return exact
	}
	decoder := json.NewDecoder(stdout)
	for {
		var entry struct{ ImportPath, Export string }
		if err := decoder.Decode(&entry); err != nil {
			break
		}
		if entry.Export != "" {
			exact[entry.ImportPath] = entry.Export
		}
	}
	_ = command.Wait()
	return exact
}

// ingressExportImporter loads one consistent set of external types from compiler export data.
func ingressExportImporter(fset *token.FileSet, exports map[string]string) types.Importer {
	return importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		if file := exports[path]; file != "" {
			return os.Open(file)
		}
		return nil, os.ErrNotExist
	})
}
