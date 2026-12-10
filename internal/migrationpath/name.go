// Package migrationpath maps migration history identities to their compiled Go source paths.
package migrationpath

import (
	"regexp"
	"strings"
)

// basename describes the timestamped identity persisted in the history table.
var basename = regexp.MustCompile(`^[0-9]{4}_[0-9]{2}_[0-9]{2}_[0-9]{6}_[a-z0-9][a-z0-9_]*$`)

// ID returns the timestamped history name of a Go migration source.
func ID(filename string) (string, bool) {
	id, ok := strings.CutSuffix(filename, ".go")
	if !ok || strings.HasSuffix(id, "_test") {
		return "", false
	}
	if !basename.MatchString(id) {
		return "", false
	}
	if original, escaped := strings.CutSuffix(id, "_"); escaped && reservedSuffix(original) {
		return original, true
	}
	return id, true
}

// reservedSuffix identifies names that Go would exclude from ordinary builds.
func reservedSuffix(id string) bool {
	suffix := id[strings.LastIndexByte(id, '_')+1:]
	switch suffix {
	case "test",
		"aix", "android", "darwin", "dragonfly", "freebsd", "hurd", "illumos", "ios", "js", "linux", "nacl", "netbsd", "openbsd", "plan9", "solaris", "wasip1", "windows", "zos",
		"386", "amd64", "amd64p32", "arm", "armbe", "arm64", "arm64be", "loong64", "mips", "mipsle", "mips64", "mips64le", "mips64p32", "mips64p32le", "ppc", "ppc64", "ppc64le", "riscv", "riscv64", "s390", "s390x", "sparc", "sparc64", "wasm":
		return true
	}
	return false
}

// Filename keeps reserved Go suffixes portable while preserving the recorded migration name.
func Filename(id string) string {
	if reservedSuffix(id) {
		return id + "_.go"
	}
	return id + ".go"
}

// Directory returns the Go import path below migrations for a logical stream.
// A vendor ancestor rewrites imports, and a nested internal package excludes the root catalog.
func Directory(app, connection string) string {
	if app == "vendor" {
		app = "vendor.migrations"
	}
	if connection == "internal" {
		connection = "internal.migrations"
	}
	return app + "/" + connection
}

// Stream recovers the database identifiers used for history and backup fingerprints.
func Stream(appDir, connectionDir string) (string, string) {
	if appDir == "vendor.migrations" {
		appDir = "vendor"
	}
	if connectionDir == "internal.migrations" {
		connectionDir = "internal"
	}
	return appDir, connectionDir
}
