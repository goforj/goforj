//go:build !darwin

package devwatch

import "os"

// executableCache leaves snapshot lifetimes unchanged outside macOS.
func executableCache(string) string { return "" }

// takeCachedExecutable skips the macOS first-launch optimization.
func takeCachedExecutable(string, *os.File, os.FileInfo) *PreparedExecutable { return nil }

// storeCachedExecutable leaves cleanup to the owner of the private snapshot.
func storeCachedExecutable(string, string) bool { return false }
