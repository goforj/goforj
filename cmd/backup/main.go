// Package main handles storage and SQL operations on behalf of forj.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"goforj.dev/internal/backup"
)

// main keeps driver initialization outside the base CLI.
func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "Use forj backup:<command>")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Stdin); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run accepts only the command types registered by the framework.
func run(operation string, input io.Reader) error {
	var c interface{ Run() error }
	switch operation {
	case "create":
		c = &backup.CreateCmd{}
	case "list":
		c = &backup.ListCmd{}
	case "plan":
		c = &backup.PlanCmd{}
	case "prune":
		c = &backup.PruneCmd{}
	case "restore":
		c = &backup.RestoreCmd{}
	case "status":
		c = &backup.StatusCmd{}
	case "verify":
		c = &backup.VerifyCmd{}
	default:
		return fmt.Errorf("unknown backup operation %q", operation)
	}
	decoder := json.NewDecoder(input)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(c); err != nil {
		return err
	}
	return c.Run()
}
