package hoststate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"goforj.dev/internal/compose"
)

// TestValidation rejects unsafe names and limits before contacting Docker.
func TestValidation(t *testing.T) {
	for _, name := range []string{"", "../escape", "UPPER", "a b", strings.Repeat("a", 129)} {
		if _, err := (Store{Project: name}).Load(t.Context()); err == nil {
			t.Fatalf("accepted project %q", name)
		}
	}
	store := Store{Project: "test"}
	if err := store.Save(t.Context(), make([]byte, maxState+1)); err == nil {
		t.Fatal("accepted oversized state")
	}
	for _, digest := range []string{"", "../escape", strings.Repeat("A", 64), strings.Repeat("a", 63)} {
		if err := store.Put(t.Context(), digest, "unused"); err == nil {
			t.Fatal("accepted put digest")
		}
		if err := store.Get(t.Context(), digest, "unused"); err == nil {
			t.Fatal("accepted get digest")
		}
		if err := store.Check(t.Context(), []string{digest}); err == nil {
			t.Fatal("accepted check digest")
		}
		if err := store.Prune(t.Context(), []string{digest}); err == nil {
			t.Fatal("accepted prune digest")
		}
	}
	writer := &boundedWriter{writer: &bytes.Buffer{}, remaining: 1}
	if _, err := writer.Write([]byte("ab")); err == nil {
		t.Fatal("accepted oversized output")
	}
}

// dockerStore creates an isolated volume and removes only that volume at cleanup.
func dockerStore(t *testing.T) Store {
	t.Helper()
	if os.Getenv("GOFORJ_HOSTSTATE_DOCKER") != "1" {
		t.Skip("set GOFORJ_HOSTSTATE_DOCKER=1 to exercise Docker")
	}
	store := Store{Project: fmt.Sprintf("hoststate-test-%d", time.Now().UnixNano()), Args: nil}
	if name := os.Getenv("GOFORJ_HOSTSTATE_CONTEXT"); name != "" {
		store.Args = []string{"--context", name}
	}
	if err := compose.Docker(t.Context(), store.Args, "info").Run(); err != nil {
		t.Fatal("Docker unavailable", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := compose.Docker(ctx, store.Args, "volume", "rm", "forj-deploy-state-"+store.Project).Run(); err != nil {
			t.Error("clean up owned test volume", err)
		}
	})
	return store
}

// TestDockerState verifies durable bytes, bounded writes, tampering, and symlink rejection.
func TestDockerState(t *testing.T) {
	store := dockerStore(t)
	data, err := store.Load(t.Context())
	if err != nil || data != nil {
		t.Fatal("missing state", err)
	}
	var volumes bytes.Buffer
	cmd := compose.Docker(t.Context(), store.Args, "volume", "ls", "--filter", "name=^forj-deploy-state-"+store.Project+"$", "--format", "{{.Name}}")
	cmd.Stdout = &volumes
	if err := cmd.Run(); err != nil || volumes.Len() != 0 {
		t.Fatal("read provisioned volume", err)
	}
	secret := []byte("private settings\x00\nwith lines\n")
	saveContext := t.Context()
	if len(store.Args) > 0 {
		saveContext = compose.WithDockerContext(saveContext, "deliberately-invalid-context")
	}
	if err := store.Save(saveContext, secret); err != nil {
		t.Fatal("explicit args did not override context", err)
	}
	data, err = store.Load(t.Context())
	if err != nil || !bytes.Equal(data, secret) {
		t.Fatal("round trip", err)
	}
	// A short transfer must never replace the last complete state.
	if err := store.helper(t.Context(), strings.NewReader("100 "+strings.Repeat("a", 64)+"\nshort"), nil, stateWriteScript); err == nil {
		t.Fatal("accepted interrupted transfer")
	}
	data, err = store.Load(t.Context())
	if err != nil || !bytes.Equal(data, secret) {
		t.Fatal("interrupted write changed state", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := store.Save(ctx, []byte("replacement")); err == nil {
		t.Fatal("canceled write succeeded")
	}
	data, err = store.Load(t.Context())
	if err != nil || !bytes.Equal(data, secret) {
		t.Fatal("canceled write changed state", err)
	}
	if err := store.helper(t.Context(), nil, nil, `printf corrupt >> /state/state.json`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(t.Context()); err == nil {
		t.Fatal("accepted corrupted state")
	}
	for _, corrupt := range []string{"", "absent", "invalid\n", "1 " + strings.Repeat("a", 64) + "\nx"} {
		if err := store.helper(t.Context(), strings.NewReader(corrupt), nil, `cat > /state/state.json`); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Load(t.Context()); err == nil {
			t.Fatalf("accepted malformed state %q", corrupt)
		}
	}
	if err := store.helper(t.Context(), nil, nil, `truncate -s 16777351 /state/state.json`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(t.Context()); err == nil {
		t.Fatal("accepted oversized host state")
	}
	if err := store.Save(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if data, err := store.Load(t.Context()); err != nil || len(data) != 0 {
		t.Fatal("empty state", err)
	}
	if err := store.helper(t.Context(), nil, nil, `rm /state/state.json; ln -s /etc/passwd /state/state.json`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(t.Context()); err == nil {
		t.Fatal("accepted symlink state")
	}
	if err := store.Save(t.Context(), secret); err == nil {
		t.Fatal("overwrote symlink state")
	}
}

// TestDockerBlobs checks content addressing, deduplication, private files, pruning and corruption.
func TestDockerBlobs(t *testing.T) {
	store := dockerStore(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "source")
	destination := filepath.Join(dir, "destination")
	content := bytes.Repeat([]byte("saved image content\n"), 100000)
	hash := sha256.Sum256(content)
	digest := hex.EncodeToString(hash[:])
	if err := os.WriteFile(source, content, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(source, link); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(t.Context(), digest, link); err == nil {
		t.Fatal("accepted symlink source")
	}
	if err := store.Put(t.Context(), digest, source); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(t.Context(), digest, filepath.Join(dir, "absent")); err != nil {
		t.Fatal("deduplicated blob required source", err)
	}
	if err := os.Symlink(source, destination); err != nil {
		t.Fatal(err)
	}
	if err := store.Get(t.Context(), digest, destination); err == nil {
		t.Fatal("accepted symlink destination")
	}
	if err := os.Remove(destination); err != nil {
		t.Fatal(err)
	}
	if err := store.Check(t.Context(), []string{digest}); err != nil {
		t.Fatal("check existing blob", err)
	}
	if err := store.Check(t.Context(), []string{digest, strings.Repeat("0", 64)}); err == nil {
		t.Fatal("check accepted missing blob")
	}
	if err := store.Get(t.Context(), digest, destination); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(destination)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatal("blob round trip", err)
	}
	info, err := os.Stat(destination)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("private destination permissions", err)
	}
	if err := store.Prune(t.Context(), []string{digest}); err != nil {
		t.Fatal(err)
	}
	if err := store.Get(t.Context(), digest, destination); err != nil {
		t.Fatal("pruned retained blob", err)
	}
	if err := store.Put(t.Context(), strings.Repeat("0", 64), source); err == nil {
		t.Fatal("accepted wrong blob digest")
	}
	if err := store.helper(t.Context(), nil, nil, `printf corrupt >> /state/blobs/$1`, digest); err != nil {
		t.Fatal(err)
	}
	if err := store.Get(t.Context(), digest, destination); err == nil {
		t.Fatal("accepted corrupt blob")
	}
	got, err = os.ReadFile(destination)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatal("corruption changed destination", err)
	}
	if err := store.Put(t.Context(), digest, source); err == nil {
		t.Fatal("silently reused corrupt blob")
	}
	if err := store.Prune(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if err := store.Get(t.Context(), digest, destination); err == nil {
		t.Fatal("unreferenced blob survived prune")
	}
	if err := store.helper(t.Context(), nil, nil, `ln -s /etc/passwd /state/blobs/$1`, digest); err != nil {
		t.Fatal(err)
	}
	if err := store.Get(t.Context(), digest, destination); err == nil {
		t.Fatal("accepted blob symlink")
	}
	if err := store.Prune(t.Context(), nil); err == nil {
		t.Fatal("accepted symlink on prune")
	}
}

// TestDockerUntrustedVolume ensures preexisting unrelated volumes remain untouched.
func TestDockerUntrustedVolume(t *testing.T) {
	store := dockerStore(t)
	if err := compose.Docker(t.Context(), store.Args, "volume", "create", "forj-deploy-state-"+store.Project).Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(t.Context()); err == nil {
		t.Fatal("accepted unowned volume")
	}
	if err := store.Save(t.Context(), []byte("private")); err == nil {
		t.Fatal("wrote unowned volume")
	}
	if err := store.Prune(t.Context(), nil); err == nil {
		t.Fatal("pruned unowned volume")
	}
}

// cancelReader holds an incomplete transfer open until cancellation reaches its owner.
type cancelReader struct{ ctx context.Context }

// Read unblocks the Docker stdin pump as soon as the operation is canceled.
func (r cancelReader) Read(p []byte) (int, error) { <-r.ctx.Done(); return 0, r.ctx.Err() }

// TestDockerInterruptedStream proves cancellation during ingestion preserves committed state.
func TestDockerInterruptedStream(t *testing.T) {
	store := dockerStore(t)
	original := []byte("last complete private state")
	if err := store.Save(t.Context(), original); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- store.helper(ctx, io.MultiReader(strings.NewReader("100 "+strings.Repeat("a", 64)+"\npartial"), cancelReader{ctx: ctx}), nil, stateWriteScript)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var output bytes.Buffer
		err := store.readHelper(t.Context(), nil, &output, `for p in /state/.state.*; do if [ -f "$p" ]; then printf ready; break; fi; done`)
		if err != nil {
			t.Fatal(err)
		}
		if output.String() == "ready" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("transfer did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("interrupted stream succeeded")
	}
	data, err := store.Load(t.Context())
	if err != nil || !bytes.Equal(data, original) {
		t.Fatal("interrupted stream changed committed state", err)
	}

}

// TestDockerCancellationAfterInput prevents a delayed completed transfer from committing after return.
func TestDockerCancellationAfterInput(t *testing.T) {
	store := dockerStore(t)
	if err := store.Save(t.Context(), []byte("original")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- store.helper(ctx, strings.NewReader("complete payload"), signalWriter{ready: ready}, `tmp=$(mktemp /state/.late.XXXXXX)
cat > "$tmp"
printf ready
sleep 30
mv "$tmp" /state/state.json`)
	}()
	select {
	case <-ready:
	case <-time.After(10 * time.Second):
		t.Fatal("helper did not ingest full input")
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("canceled helper succeeded")
	}
	if err := store.Save(t.Context(), []byte("newer")); err != nil {
		t.Fatal(err)
	}
	data, err := store.Load(t.Context())
	if err != nil || string(data) != "newer" {
		t.Fatal("late writer changed newer state", err)
	}
	output, err := compose.Docker(t.Context(), store.Args, "ps", "--all", "--filter", "volume=forj-deploy-state-"+store.Project, "--format", "{{.ID}}").Output()
	if err != nil || len(bytes.TrimSpace(output)) != 0 {
		t.Fatal("helper remained after cancellation", err)
	}
}

// signalWriter reports that the helper completed its entire input transfer.
type signalWriter struct{ ready chan struct{} }

// Write signals once when the helper reaches its post-transfer barrier.
func (w signalWriter) Write(p []byte) (int, error) {
	select {
	case <-w.ready:
	default:
		close(w.ready)
	}
	return len(p), nil
}

// TestCleanupUnconfirmed tells callers to retain their lock when Docker cannot confirm removal.
func TestCleanupUnconfirmed(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	err := (Store{Project: "test"}).removeHelper(t.Context(), strings.Repeat("a", 64))
	if !errors.Is(err, ErrCleanupUnconfirmed) {
		t.Fatal("cleanup failure did not preserve lock signal", err)
	}
}
