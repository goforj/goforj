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
	return frontendKey(projectRoot, frontend, false)
}

// frontendKey excludes Vite-only settings from the install handoff because dev loads the App environment after creation.
func frontendKey(projectRoot, frontend string, installOnly bool) string {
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
	tree := frontend
	if installOnly {
		tree = modules
	}
	linked := false
	inputs, err := scanTree(tree, func(path string, entry os.DirEntry) bool {
		if entry.Type()&os.ModeSymlink != 0 && filepath.Base(filepath.Dir(path)) != ".bin" {
			linked = true
		}
		if installOnly {
			return false
		}
		// React's tsc -b writes this incremental cache next to tsconfig.json.
		switch path {
		case "tsconfig.tsbuildinfo":
			return entry.Type().IsRegular()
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
	// Vite settings may change between new and dev without affecting npm.
	files := []string{".env", ".env.local", ".env.production", ".env.production.local", ".npmrc"}
	if installOnly {
		root, err := filepath.Abs(projectRoot)
		if err != nil {
			return ""
		}
		rel, err := filepath.Rel(root, frontend)
		if err != nil {
			return ""
		}
		files = []string{".npmrc", filepath.Join(rel, ".npmrc"), filepath.Join(rel, "package.json"), filepath.Join(rel, "package-lock.json")}
	}
	for _, name := range files {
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
		viteSetting := strings.HasPrefix(name, "VITE_") || strings.Contains(name, "FRONTEND_") ||
			strings.HasSuffix(name, "APP_ENV") || strings.HasSuffix(name, "APP_NAME")
		if (!installOnly && viteSetting) ||
			strings.HasPrefix(name, "NODE_") || strings.HasPrefix(strings.ToUpper(name), "NPM_CONFIG_") {
			fmt.Fprintf(hash, "%q\n", pair)
		}
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}

// RecordInstall saves a one-use dependency receipt separately from a successful frontend build.
func RecordInstall(root string, asset Asset) bool {
	paths, err := resolvePaths(root, asset)
	if err != nil {
		return false
	}
	key := frontendKey(root, paths.assetRoot, true)
	if key == "" || os.MkdirAll(filepath.Dir(paths.receipt), 0755) != nil {
		return false
	}
	return os.WriteFile(paths.receipt+".install", []byte(key), 0600) == nil
}

// HasInstall lets dev select the first-build path without scanning dependencies twice.
func HasInstall(root string, asset Asset) bool {
	paths, err := resolvePaths(root, asset)
	if err != nil {
		return false
	}
	info, err := os.Lstat(paths.receipt + ".install")
	return err == nil && info.Mode().IsRegular() && info.Size() == 2*sha256.Size
}

// TakeInstall consumes the receipt before bundling so an interrupted first build falls back to normal setup.
func TakeInstall(root string, asset Asset) bool {
	paths, err := resolvePaths(root, asset)
	if err != nil {
		return false
	}
	path := paths.receipt + ".install"
	if !HasInstall(root, asset) {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil || os.Remove(path) != nil {
		return false
	}
	return string(data) == frontendKey(root, paths.assetRoot, true)
}
