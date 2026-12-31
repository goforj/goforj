package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"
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

// TestDeploymentQueueRetry bounds attempts and backoff without rescanning unrelated work.
func TestDeploymentQueueRetry(t *testing.T) {
	for _, failures := range []int{0, 1, 2, 3, 10} {
		t.Run(fmt.Sprint(failures), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				failure := errors.New("queue unavailable")
				attempts := 0
				start := time.Now()
				err := retryDeploymentQueue(t.Context(), func() error {
					attempts++
					if attempts <= failures {
						return failure
					}
					return nil
				})
				wantAttempts := min(failures+1, 4)
				if attempts != wantAttempts || (err != nil) != (failures >= 4) {
					t.Fatalf("attempts=%d, err=%v", attempts, err)
				}
				wantDelay := time.Duration((1<<(wantAttempts-1))-1) * time.Second
				if elapsed := time.Since(start); elapsed != wantDelay {
					t.Fatalf("delay=%s, want %s", elapsed, wantDelay)
				}
			})
		})
	}
}

// TestDeploymentQueueRetryCancellation stops before acquiring a lock or during backoff.
func TestDeploymentQueueRetryCancellation(t *testing.T) {
	for _, before := range []bool{true, false} {
		t.Run(fmt.Sprint(before), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if before {
					cancel()
				}
				attempts := 0
				done := make(chan error, 1)
				go func() {
					done <- retryDeploymentQueue(ctx, func() error { attempts++; return errors.New("queue unavailable") })
				}()
				synctest.Wait()
				cancel()
				synctest.Wait()
				if err := <-done; !errors.Is(err, context.Canceled) {
					t.Fatalf("cancelled: %v", err)
				}
				if attempts != map[bool]int{true: 0, false: 1}[before] {
					t.Fatalf("attempted %d times", attempts)
				}
			})
		})
	}
}

// TestDeploymentQueueUnconfirmedResult prevents retries from replaying an App
// change when the listener lost contact before recording the final outcome.
func TestDeploymentQueueUnconfirmedResult(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	cmd := ListenCmd{Branch: "main", Target: "staging"}
	dir := cmd.queueDirectory()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	rev := strings.Repeat("2", 40)
	path := filepath.Join(dir, rev)
	if err := os.WriteFile(path, []byte(deliveryInProgress), 0600); err != nil {
		t.Fatal(err)
	}
	for _, notification := range []string{"", rev} {
		if err := cmd.drain(t.Context(), dir, notification); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != deliveryInProgress {
			t.Fatalf("automatically retried an interrupted delivery: %q, %v", data, err)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := cmd.drain(t.Context(), dir, rev); err == nil || !strings.Contains(err.Error(), "invalid delivery marker") {
		t.Fatalf("accepted invalid delivery marker: %v", err)
	}
}

// TestDeploymentQueueConcurrentRedelivery serializes in-flight revisions and
// skips notifications that arrive before the handled marker is written.
func TestDeploymentQueueConcurrentRedelivery(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX Git fixture")
	}
	t.Chdir(t.TempDir())
	bin := t.TempDir()
	script := `#!/bin/sh
case "$1" in
 symbolic-ref) printf 'main\n';;
 --no-optional-locks) ;;
 fetch) printf 'fetch\n' >> fetches;;
 rev-parse) printf '%040d\n' 2;;
 *) exit 1;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	dir := filepath.Join(t.TempDir(), "queue")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	rev := strings.Repeat("1", 40)
	if err := os.WriteFile(filepath.Join(dir, rev), nil, 0600); err != nil {
		t.Fatal(err)
	}
	c := ListenCmd{Branch: "main"}
	start := make(chan struct{})
	done := make(chan error, 2)
	for range 2 {
		go func() { <-start; done <- c.drain(t.Context(), dir, rev) }()
	}
	close(start)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	fetches, err := os.ReadFile("fetches")
	if err != nil || string(fetches) != "fetch\n" {
		t.Fatalf("duplicate execution: %q, %v", fetches, err)
	}
	marker, err := os.ReadFile(filepath.Join(dir, rev))
	if err != nil || string(marker) != "handled\n" {
		t.Fatalf("lost handled marker: %q, %v", marker, err)
	}
}
