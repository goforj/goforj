package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
)

// TestDeploymentQueueRestartGate checks that a restart sees only the revisions accepted under its rules.
func TestDeploymentQueueRestartGate(t *testing.T) {
	success := ListenCmd{Repository: "acme/shop", Branch: "main", On: "success", Workflow: "CI", Port: 9417}
	push := success
	push.On = "push"
	rev := strings.Repeat("1", 40)
	for _, tc := range []struct {
		name    string
		initial ListenCmd
		change  func(*ListenCmd)
		resume  bool
	}{
		{"same gate", success, func(*ListenCmd) {}, true},
		{"repository", success, func(c *ListenCmd) { c.Repository = "other/shop" }, false},
		{"branch", success, func(c *ListenCmd) { c.Branch = "stable" }, false},
		{"push to success", push, func(c *ListenCmd) { c.On = "success" }, false},
		{"success to push", success, func(c *ListenCmd) { c.On = "push" }, false},
		{"workflow", success, func(c *ListenCmd) { c.Workflow = "Tests" }, false},
		{"ignored push workflow", push, func(c *ListenCmd) { c.Workflow = "Tests" }, true},
		{"port", success, func(c *ListenCmd) { c.Port++ }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			dir := tc.initial.queueDirectory()
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, rev), nil, 0600); err != nil {
				t.Fatal(err)
			}
			restarted := tc.initial
			tc.change(&restarted)
			_, err := os.Stat(filepath.Join(restarted.queueDirectory(), rev))
			if (err == nil) != tc.resume || err != nil && !os.IsNotExist(err) {
				t.Fatalf("pending revision after restart: want visible=%t, got %v", tc.resume, err)
			}
		})
	}
}

// BenchmarkDeploymentQueue measures the cost of checking a notification against an established history.
func BenchmarkDeploymentQueue(b *testing.B) {
	dir := b.TempDir()
	for i := 0; i < 2000; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%040x", i)), []byte("handled\n"), 0600); err != nil {
			b.Fatal(err)
		}
	}
	cmd := ListenCmd{}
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
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	cmd := ListenCmd{Branch: "main", Repository: "acme/shop", On: "success", Workflow: "CI"}
	dir := cmd.queueDirectory()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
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
	if _, err := os.Stat(filepath.Join(dir, first)); !os.IsNotExist(err) {
		t.Fatal("failed revision should accept redelivery")
	}
	if _, err := os.Stat(filepath.Join(dir, second)); err != nil {
		t.Fatal("targeted notification scanned unrelated revisions")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := cmd.drain(ctx, dir, second); err != context.Canceled {
		t.Fatalf("cancelled: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, second)); err != nil {
		t.Fatal("cancellation lost pending work")
	}
	drain("")
	if _, err := os.Stat(filepath.Join(dir, second)); !os.IsNotExist(err) {
		t.Fatal("restart did not attempt pending work")
	}
}

// TestDeploymentQueueLockCancellation checks both orders of cancellation and lock transfer.
func TestDeploymentQueueLockCancellation(t *testing.T) {
	for _, when := range []string{"before", "waiting", "during", "owned", "failed", "late failure"} {
		t.Run(when, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				want := context.Canceled
				failure := errors.New("lock failed")
				switch when {
				case "before":
					cancel()
				case "owned":
					want = nil
				case "failed":
					want = failure
				}
				var attempted, finished bool
				var releases int
				var unlock func()
				var err error
				proceed := make(chan struct{})
				go func() {
					unlock, err = lockDeploymentQueue(ctx, func() (func(), error) {
						attempted = true
						switch when {
						case "waiting", "late failure":
							<-proceed
						case "during":
							cancel()
						}
						if when == "failed" || when == "late failure" {
							return nil, failure
						}
						return func() { releases++ }, nil
					})
					finished = true
				}()
				synctest.Wait()
				cancel()
				synctest.Wait()
				if !finished || attempted != (when != "before") || !errors.Is(err, want) || (unlock != nil) != (when == "owned") {
					t.Errorf("attempted=%t, finished=%t, owned=%t, error=%v", attempted, finished, unlock != nil, err)
				}
				if unlock != nil {
					if releases != 0 {
						t.Error("cancellation released the running deployment's lock")
					}
					unlock()
				}
				close(proceed)
				synctest.Wait()
				wantReleases := 0
				if when == "waiting" || when == "during" || when == "owned" {
					wantReleases = 1
				}
				if releases != wantReleases {
					t.Fatalf("released %d times, want %d", releases, wantReleases)
				}
			})
		})
	}
}
