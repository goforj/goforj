// Package main handles storage and SQL operations on behalf of forj.
package main

import (
	"bytes"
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
	body, err := io.ReadAll(input)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(c); err != nil {
		return err
	}
	// The matching CLI sends one complete struct, including zero values.
	// Missing Keep or DryRun must never turn into a destructive prune.
	expected, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if !bytes.Equal(bytes.TrimSpace(body), expected) {
		return fmt.Errorf("expected a complete %s request from forj", operation)
	}
	return c.Run()
}
