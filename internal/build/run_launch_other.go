//go:build !darwin && !linux

package build

import "os"

// leaseLaunchDir leaves each launch private on hosts without macOS launch costs.
func leaseLaunchDir(string) (string, *os.File) { return "", nil }

// runContext disables receipts without a supported change timestamp and launch lock.
func (c *RunCmd) runContext(root, pkg string) string { return "" }

// executableStamp disables receipt publication on hosts with private launch paths.
func executableStamp(path string) string { return "" }

// runInputs leaves unsupported hosts on the full pipeline.
func runInputs(root, context string, paths []string, before int64) string { return "" }
