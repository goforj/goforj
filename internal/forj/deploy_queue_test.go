package forj

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// BenchmarkDeploymentQueue measures the cost of checking a notification against an established history.
func BenchmarkDeploymentQueue(b *testing.B) {
	dir := b.TempDir()
	for i := 0; i < 2000; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%040x", i)), []byte("handled\n"), 0600); err != nil {
			b.Fatal(err)
		}
	}
	cmd := DeployListenCmd{}
	revision := fmt.Sprintf("%040x", 1000)
	b.ReportAllocs()
	for b.Loop() {
		if err := cmd.drain(b.Context(), dir, revision); err != nil {
			b.Fatal(err)
		}
	}
}

// TestDeploymentQueueOverflow ensures a burst schedules recovery without blocking the webhook.
func TestDeploymentQueueOverflow(t *testing.T) {
	q := newDeploymentQueue()
	for i := 0; i < cap(q.pending)+10; i++ {
		q.notify(fmt.Sprintf("%040x", i))
	}
	if len(q.rescan) != 1 || len(q.pending) != cap(q.pending) {
		t.Fatal("expected a single recovery scan")
	}
}

// TestDeploymentQueueRecovery exercises restart, stale notifications, failure and cancellation.
func TestDeploymentQueueRecovery(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	cmd := DeployListenCmd{Branch: "main"}
	first, second := fmt.Sprintf("%040x", 1), fmt.Sprintf("%040x", 2)
	for _, rev := range []string{first, second} {
		if err := os.WriteFile(filepath.Join(dir, rev), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	drain := func(revision string) {
		t.Helper()
		if err := cmd.drain(t.Context(), dir, revision); err != nil {
			t.Fatal(err)
		}
	}
	drain(first)
	drain(first)
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Fatal("failed revision should accept redelivery")
	}
	if _, err := os.Stat(second); err != nil {
		t.Fatal("targeted notification scanned unrelated revisions")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := cmd.drain(ctx, dir, second); err != context.Canceled {
		t.Fatalf("cancelled: %v", err)
	}
	if _, err := os.Stat(second); err != nil {
		t.Fatal("cancellation lost pending work")
	}
	drain("")
	if _, err := os.Stat(second); !os.IsNotExist(err) {
		t.Fatal("restart did not attempt pending work")
	}
}
