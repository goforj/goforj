package appassets

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// DevKey fingerprints a starter's inputs before compilation, including installed
// dependencies. An empty key requires normal setup.
func DevKey(projectRoot, frontend string) string {
	modules := filepath.Join(frontend, "node_modules")
	if info, err := os.Lstat(modules); err != nil || !info.IsDir() {
		return ""
	}
	for _, path := range []string{filepath.Join(frontend, "package-lock.json"), filepath.Join(modules, ".package-lock.json")} {
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			return ""
		}
	}
	// npm links executables into .bin. Other links may point to external
	// workspaces whose contents the metadata walk cannot verify.
	linked := false
	inputs, err := scanTree(frontend, func(path string, entry os.DirEntry) bool {
		if entry.Type()&os.ModeSymlink != 0 && filepath.Base(filepath.Dir(path)) != ".bin" {
			linked = true
		}
		switch path {
		case "dist", "node_modules/.vite", "node_modules/.vite-temp", "node_modules/.tmp":
			return entry.IsDir()
		}
		return false
	})
	if err != nil || linked {
		return ""
	}
	hash := sha256.New()
	fmt.Fprintln(hash, inputs.Digest)
	for _, tool := range []string{"node", "npm"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			return ""
		}
		info, err := os.Stat(path)
		if err != nil {
			return ""
		}
		fmt.Fprintf(hash, "%q %d %d\n", path, info.Size(), info.ModTime().UnixNano())
	}
	// Vite loads project-level dotenv files in addition to the frontend tree.
	for _, name := range []string{".env", ".env.local", ".env.production", ".env.production.local", ".npmrc"} {
		path := filepath.Join(projectRoot, name)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return ""
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return ""
		}
		fmt.Fprintf(hash, "%q %x\n", name, sha256.Sum256(data))
	}
	environment := os.Environ()
	sort.Strings(environment)
	for _, pair := range environment {
		name, _, _ := strings.Cut(pair, "=")
		if strings.HasPrefix(name, "VITE_") || strings.Contains(name, "FRONTEND_") ||
			strings.HasSuffix(name, "APP_ENV") || strings.HasSuffix(name, "APP_NAME") ||
			strings.HasPrefix(name, "NODE_") || strings.HasPrefix(strings.ToUpper(name), "NPM_CONFIG_") {
			fmt.Fprintf(hash, "%q\n", pair)
		}
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}
