package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"goforj.dev/console"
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

// TestDeploymentQueueMarkerDurability exercises publication, redelivery and
// replacement using the same filesystem operations as the listener.
func TestDeploymentQueueMarkerDurability(t *testing.T) {
	t.Chdir(t.TempDir())
	dir := filepath.Join("nested", "queue")
	if err := prepareDeliveryDirectory(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, strings.Repeat("1", 40))
	for _, state := range []string{"", deliveryInProgress, deliveryHandled} {
		if state != "" {
			if err := writeDeliveryMarker(path, state); err != nil {
				t.Fatal(err)
			}
		}
		created, pending, err := acceptDeliveryMarker(path)
		if err != nil || created != (state == "") || pending != (state == "") {
			t.Fatalf("state %q: created=%t, pending=%t, err=%v", state, created, pending, err)
		}
		if got, err := readDeliveryMarker(path); err != nil || got != state {
			t.Fatalf("marker=%q, want=%q, err=%v", got, state, err)
		}
	}
}

// TestDeploymentQueueConcurrentAcceptance checks that each duplicate request
// finishes its own persistence before reporting the pending marker as accepted.
func TestDeploymentQueueConcurrentAcceptance(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, strings.Repeat("1", 40))
	const requests = 32
	var createdCount int
	var mu sync.Mutex
	var workers sync.WaitGroup
	for range requests {
		workers.Go(func() {
			created, pending, err := acceptDeliveryMarker(path)
			if err != nil || !pending {
				t.Errorf("pending=%t, err=%v", pending, err)
			}
			if created {
				mu.Lock()
				createdCount++
				mu.Unlock()
			}
		})
	}
	workers.Wait()
	if createdCount != 1 {
		t.Fatalf("created %d markers", createdCount)
	}
}

// TestDeploymentQueueMarkerErrors preserves errors instead of acknowledging
// markers that could not be published or whose type is unsafe to read.
func TestDeploymentQueueMarkerErrors(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing", "marker")
	invalid := filepath.Join(dir, "directory")
	if err := os.Mkdir(invalid, 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{missing, invalid} {
		if _, _, err := acceptDeliveryMarker(path); err == nil {
			t.Errorf("accepted %s", path)
		}
		if err := writeDeliveryMarker(path, deliveryInProgress); err == nil {
			t.Errorf("replaced %s", path)
		}
		if _, err := readDeliveryMarker(path); err == nil {
			t.Errorf("read %s", path)
		}
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := prepareDeliveryDirectory(filepath.Join(file, "queue")); err == nil {
		t.Fatal("prepared a queue beneath a file")
	}
	if runtime.GOOS != "windows" {
		if err := syncDeliveryDirectory(filepath.Join(dir, "missing")); err == nil {
			t.Fatal("synced a missing directory")
		}
	}
}

// TestDeploymentQueueSummary verifies that damaged markers with the same length
// as handled markers remain unconfirmed and that feedback does not mutate state.
func TestDeploymentQueueSummary(t *testing.T) {
	dir := t.TempDir()
	states := []string{"", deliveryHandled, deliveryInProgress, "unknown\n", deliveryHandled + "trailing", strings.Repeat("x", 1024)}
	for i, state := range states {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%040x", i+1)), []byte(state), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, ".temporary"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	original := deploymentProgress
	t.Cleanup(func() { deploymentProgress = original })
	deploymentProgress = console.New(console.Config{Stdout: &out, Stderr: &out})
	cmd := ListenCmd{Target: "staging"}
	pending, err := cmd.pendingDeliveries(dir)
	if err != nil || len(pending) != 1 || pending[0] != fmt.Sprintf("%040x", 1) {
		t.Fatalf("pending=%v, err=%v", pending, err)
	}
	for _, want := range []string{"1 pending, 1 handled, 4 unconfirmed", dir, "Unconfirmed deliveries require review", "deploy:status", "staging"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %s", want, out.String())
		}
	}
	for i, state := range states {
		path := filepath.Join(dir, fmt.Sprintf("%040x", i+1))
		if data, err := os.ReadFile(path); err != nil || string(data) != state {
			t.Errorf("summary changed %s: %q, %v", path, data, err)
		}
	}
	out.Reset()
	if err := cmd.drain(t.Context(), dir, fmt.Sprintf("%040x", 4)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "has no confirmed result") || strings.Contains(out.String(), "Deployment queue:") {
		t.Fatalf("targeted notification failed to flag damaged marker or scanned history: %s", out.String())
	}
	if _, err := cmd.pendingDeliveries(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("summarized a missing queue")
	}
	if err := os.Mkdir(filepath.Join(dir, strings.Repeat("f", 40)), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := cmd.pendingDeliveries(dir); err == nil {
		t.Fatal("summarized invalid marker as pending")
	}
}

// TestDeploymentQueueRetryFeedback makes the delay and attempt visible to operators.
func TestDeploymentQueueRetryFeedback(t *testing.T) {
	var out strings.Builder
	original := deploymentProgress
	t.Cleanup(func() { deploymentProgress = original })
	deploymentProgress = console.New(console.Config{Stdout: &out, Stderr: &out})
	synctest.Test(t, func(t *testing.T) {
		attempts := 0
		if err := retryDeploymentQueue(t.Context(), func() error {
			attempts++
			if attempts == 1 {
				return errors.New("queue temporarily unavailable")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
	for _, want := range []string{"queue temporarily unavailable", "Retrying queue processing in 1s (1/3)"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %s", want, out.String())
		}
	}
}

// TestDeploymentQueueDirectorySyncFailure simulates an accessible marker whose
// parent cannot be opened for syncing. Claims must stop before running commands.
func TestDeploymentQueueDirectorySyncFailure(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires POSIX directory permissions enforced for the current user")
	}
	for _, transition := range []string{"accept", "claim", "result"} {
		t.Run(transition, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, strings.Repeat("1", 40))
			if transition != "accept" {
				if _, _, err := acceptDeliveryMarker(path); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chmod(dir, 0300); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
			cmd := ListenCmd{Target: "staging"}
			var err error
			switch transition {
			case "accept":
				_, _, err = acceptDeliveryMarker(path)
			case "claim":
				err = cmd.processDelivery(t.Context(), path, strings.Repeat("1", 40))
			case "result":
				err = writeDeliveryMarker(path, deliveryHandled)
			}
			if !errors.Is(err, os.ErrPermission) {
				t.Fatalf("directory sync failure was lost: %v", err)
			}
			if err := os.Chmod(dir, 0700); err != nil {
				t.Fatal(err)
			}
			switch transition {
			case "accept":
				created, pending, err := acceptDeliveryMarker(path)
				if err != nil || created || !pending {
					t.Fatalf("failed acceptance cannot recover: created=%t pending=%t err=%v", created, pending, err)
				}
			case "claim":
				if state, err := readDeliveryMarker(path); err != nil || state != deliveryInProgress {
					t.Fatalf("claim did not stop before command execution: state=%q, err=%v", state, err)
				}
				if err := cmd.processDelivery(t.Context(), path, strings.Repeat("1", 40)); err != nil {
					t.Fatal(err)
				}
				if state, err := readDeliveryMarker(path); err != nil || state != deliveryInProgress {
					t.Fatalf("retried an unconfirmed command: state=%q, err=%v", state, err)
				}
			case "result":
				if state, err := readDeliveryMarker(path); err != nil || state != deliveryHandled {
					t.Fatalf("result changed after sync failure: state=%q, err=%v", state, err)
				}
			}
		})
	}
}

// TestUnconfirmedDeliveryFeedback keeps the queue retry banner out of a
// response that requires operator review, including during listener shutdown.
func TestUnconfirmedDeliveryFeedback(t *testing.T) {
	var out strings.Builder
	original := deploymentProgress
	t.Cleanup(func() { deploymentProgress = original })
	deploymentProgress = console.New(console.Config{Stdout: &out, Stderr: &out})
	for _, shutdown := range []bool{false, true} {
		out.Reset()
		ctx, cancel := context.WithCancel(t.Context())
		rev := strings.Repeat("a", 40)
		path := filepath.Join(t.TempDir(), rev)
		if _, _, err := acceptDeliveryMarker(path); err != nil {
			cancel()
			t.Fatal(err)
		}
		cmd := ListenCmd{Target: "stage-east"}
		drains, deliveries := 0, 0
		err := retryDeploymentQueue(ctx, func() error {
			drains++
			return cmd.processDeliveryWith(ctx, path, rev, func(context.Context, string) error {
				deliveries++
				if shutdown {
					cancel()
				}
				return errDockerExitUnconfirmed
			})
		})
		cancel()
		if shutdown && !errors.Is(err, context.Canceled) || !shutdown && err != nil || drains != 1 || deliveries != 1 {
			t.Fatalf("shutdown=%t, drains=%d, deliveries=%d, err=%v", shutdown, drains, deliveries, err)
		}
		if state, err := readDeliveryMarker(path); err != nil || state != deliveryInProgress {
			t.Fatalf("claim lost: %q, %v", state, err)
		}
		for _, want := range []string{rev, errDockerExitUnconfirmed.Error(), "forj deploy:status --target stage-east", "redelivery will skip this revision"} {
			if !strings.Contains(out.String(), want) || strings.Contains(out.String(), "Retrying") {
				t.Fatalf("expected %q and no retry banner in %s", want, out.String())
			}
		}
	}
}
