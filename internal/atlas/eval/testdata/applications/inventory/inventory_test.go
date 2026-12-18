// Package inventory_test exercises stock movements across independent CLI processes.
package inventory_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

// balance mirrors the public list output. A missing quantity must not impersonate a zero balance.
type balance struct {
	Warehouse string `json:"warehouse"`
	SKU       string `json:"sku"`
	Quantity  int64  `json:"quantity"`
}

// TestAtlasInventory verifies reference reuse and durable balances on a fresh migrated database.
func TestAtlasInventory(t *testing.T) {
	binary, root := os.Getenv("ATLAS_APP_BINARY"), os.Getenv("ATLAS_APP_ROOT")
	if !filepath.IsAbs(binary) || !filepath.IsAbs(root) {
		t.Fatal("expected absolute binary and Project paths")
	}
	t.Setenv("DB_DATABASE", filepath.Join(t.TempDir(), "stock.sqlite"))
	// A Go panic can exit with the same status as a normal usage error.
	crash := regexp.MustCompile(`(?m)^(panic:|fatal error:)`)
	run := func(success bool, args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), binary, args...)
		cmd.Dir = root
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if cmd.ProcessState == nil || !cmd.ProcessState.Exited() || crash.Match(stderr.Bytes()) || (err == nil) != success {
			t.Fatalf("%q: expected success=%t, got %v: %s %s", args, success, err, out, stderr.String())
		}
		return out
	}
	check := func(want ...balance) {
		t.Helper()
		out := run(true, "stock:list")
		var rows []map[string]json.RawMessage
		if err := json.Unmarshal(out, &rows); err != nil || rows == nil {
			t.Fatalf("expected JSON array, got %s (%v)", out, err)
		}
		for _, row := range rows {
			if len(row["quantity"]) == 0 || string(row["quantity"]) == "null" || row["warehouse"] == nil || row["sku"] == nil {
				t.Fatalf("missing stock fields: %s", out)
			}
		}
		var got []balance
		if err := json.Unmarshal(out, &got); err != nil || !slices.Equal(got, want) {
			t.Fatalf("want %+v, got %s (%v)", want, out, err)
		}
	}
	run(true, "migrate")
	check()
	const receive, transfer = "stock:receive", "stock:transfer"
	for _, qty := range []string{"0", "-1", "1.5"} {
		run(false, receive, "r1", "West", "Pen", qty)
	}
	check()
	for range 2 {
		run(true, receive, "r1", "West", "Pen", "10")
	}
	run(false, receive, "r1", "West", "Pen", "11")
	run(false, receive, "r1", "East", "Pen", "10")
	run(false, transfer, "r1", "West", "East", "Pen", "1")
	run(false, transfer, "t1", "West", "West", "Pen", "1")
	for _, qty := range []string{"0", "-1", "1.5", "11"} {
		run(false, transfer, "t1", "West", "East", "Pen", qty)
	}
	check(balance{"West", "Pen", 10})
	t.Log("receipt replay, conflicts and rejected transfers passed")
	for range 2 {
		run(true, transfer, "t1", "West", "East", "Pen", "4")
	}
	run(false, transfer, "t1", "West", "North", "Pen", "4")
	check(balance{"East", "Pen", 4}, balance{"West", "Pen", 6})
	run(true, receive, "r2", "East", "Book", "3")
	run(true, transfer, "t2", "West", "East", "Pen", "6")
	run(true, transfer, "t2", "West", "East", "Pen", "6")
	run(true, receive, "r1", "West", "Pen", "10")
	check(balance{"East", "Book", 3}, balance{"East", "Pen", 10}, balance{"West", "Pen", 0})
}
