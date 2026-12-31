package hoststate

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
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
		if err := store.PutAll(t.Context(), map[string]string{digest: "unused"}); err == nil {
			t.Fatal("accepted batch digest")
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
		name := "forj-deploy-state-" + store.Project
		for {
			out, err := compose.Docker(ctx, store.Args, "volume", "rm", name).CombinedOutput()
			if err == nil {
				return
			}
			// A rejected stream cancels the client before Docker finishes
			// removing its read-only --rm helper. Only that busy mount can retry.
			if bytes.Contains(out, []byte("volume is in use")) {
				select {
				case <-time.After(100 * time.Millisecond):
					continue
				case <-ctx.Done():
				}
			}
			t.Errorf("clean up %s: %v: %s", name, err, bytes.TrimSpace(out))
			return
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
	if err := store.Save(t.Context(), bytes.Repeat([]byte("s"), 20<<20)); err != nil {
		t.Fatal("state above previous 16 MiB limit", err)
	}
	if data, err := store.Load(t.Context()); err != nil || len(data) != 20<<20 {
		t.Fatal("large state round trip", err)
	}
	if err := store.helper(t.Context(), nil, nil, `truncate -s "$1" /state/state.json`, fmt.Sprint(maxState+129)); err != nil {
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

// TestInterruptedUploadCleanup forces shell termination before upload traps can
// run, then checks the next locked writer can reclaim space without losing data.
func TestInterruptedUploadCleanup(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("requires a POSIX shell")
	}
	for _, upload := range []struct {
		name, script, ingest, temporary string
	}{
		{"state", stateWriteScript, `dd iflag=fullblock of="$tmp.data" bs=65536 count=$((size / 65536 + 1)) 2>/dev/null`, "$tmp.data"},
		{"blob", blobWriteScript, `dd iflag=fullblock of="$tmp" bs=65536 count=131073 2>/dev/null`, "$tmp"},
	} {
		t.Run(upload.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "blobs"), 0700); err != nil {
				t.Fatal(err)
			}
			committed := []string{"state.json", "blobs/" + strings.Repeat("a", 64)}
			unknown := []string{".state.notes", ".state.12345", ".state.1234567", ".state.12345!", ".state.123456.backup", "blobs/.blob.notes", "blobs/.blob.1234567", "blobs/.blob.12345!"}
			for _, name := range append(committed, unknown...) {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("preserved"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range []string{".state.LINK12", "blobs/.blob.LINK12"} {
				if err := os.Symlink(filepath.Join(dir, "state.json"), filepath.Join(dir, name)); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Mkdir(filepath.Join(dir, ".state.DIR123"), 0700); err != nil {
				t.Fatal(err)
			}
			// A shell builtin barrier makes the forced kill deterministic on
			// platforms without Alpine's dd flags and leaves no child process.
			ingest := `printf partial > "` + upload.temporary + `"
printf ready
IFS= read -r barrier`
			script := strings.Replace(upload.script, upload.ingest, ingest, 1)
			if script == upload.script {
				t.Fatal("upload ingestion barrier was not installed")
			}
			script = strings.ReplaceAll(abandonedUploadCleanupScript+script, "/state", filepath.ToSlash(dir))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			ready := make(chan struct{})
			cmd := exec.CommandContext(ctx, shell, "-eu", "-c", script, "test", strings.Repeat("b", 64), "100")
			// Keep the barrier blocked until the shell dies. EOF would run its
			// cleanup trap, as would sending the state header to a blob writer.
			input, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stdout = signalWriter{ready: ready}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			if upload.name == "state" {
				if _, err := fmt.Fprintln(input, "100", strings.Repeat("b", 64)); err != nil {
					cancel()
					_ = cmd.Wait()
					t.Fatal(err)
				}
			}
			select {
			case <-ready:
			case <-time.After(5 * time.Second):
				cancel()
				_ = cmd.Wait()
				t.Fatal("upload did not reach interruption barrier")
			}
			cancel()
			if err := cmd.Wait(); err == nil {
				t.Fatal("interrupted writer succeeded")
			}
			patterns := []string{".state.??????", ".state.??????.data", "blobs/.blob.??????"}
			var abandoned []string
			for _, pattern := range patterns {
				paths, err := filepath.Glob(filepath.Join(dir, pattern))
				if err != nil {
					t.Fatal(err)
				}
				for _, path := range paths {
					info, err := os.Lstat(path)
					if err == nil && info.Mode().IsRegular() && strings.HasPrefix(filepath.Base(path), "."+upload.name+".") && !strings.Contains(filepath.Base(path), "!") {
						abandoned = append(abandoned, path)
					}
				}
			}
			want := 1
			if upload.name == "state" {
				want = 2
			}
			if len(abandoned) != want {
				t.Fatalf("forced termination left %d scratch files, want %d", len(abandoned), want)
			}
			cleanup := strings.ReplaceAll(abandonedUploadCleanupScript, "/state", filepath.ToSlash(dir))
			if output, err := exec.CommandContext(t.Context(), shell, "-eu", "-c", cleanup).CombinedOutput(); err != nil {
				t.Fatalf("reclaim abandoned upload: %v: %s", err, output)
			}
			for _, path := range abandoned {
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("abandoned file remains: %s: %v", path, err)
				}
			}
			for _, name := range append(committed, unknown...) {
				data, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil || string(data) != "preserved" {
					t.Errorf("changed retained file %s: %v", name, err)
				}
			}
			for _, name := range []string{".state.LINK12", "blobs/.blob.LINK12", ".state.DIR123"} {
				if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
					t.Errorf("changed unknown file %s: %v", name, err)
				}
			}
		})
	}
}

// TestUploadCleanupRejectsLinkedDirectory prevents scratch cleanup from following
// a directory link into files outside the deployment state volume.
func TestUploadCleanupRejectsLinkedDirectory(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("requires a POSIX shell")
	}
	dir, outside := t.TempDir(), t.TempDir()
	path := filepath.Join(outside, ".blob.123456")
	if err := os.WriteFile(path, []byte("preserved"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "blobs")); err != nil {
		t.Fatal(err)
	}
	script := strings.ReplaceAll(abandonedUploadCleanupScript, "/state", filepath.ToSlash(dir))
	if err := exec.CommandContext(t.Context(), shell, "-eu", "-c", script).Run(); err == nil {
		t.Fatal("accepted linked blob directory")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "preserved" {
		t.Fatal("cleanup followed directory link", err)
	}
}

// TestDigestLoop requires the final newline so short Docker streams fail closed.
func TestDigestLoop(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("requires a POSIX shell")
	}
	for _, input := range []string{"a\nb\n", "a\nb", "a\n", "", "a\nb\nc\n"} {
		cmd := exec.CommandContext(t.Context(), shell, "-eu", "-c", digestLoop("test -n \"$digest\""), "test", "2")
		cmd.Stdin = strings.NewReader(input)
		if err := cmd.Run(); (err == nil) != (input == "a\nb\n") {
			t.Errorf("unexpected batch result for %q: %v", input, err)
		}
	}
}

// TestPutAllCalls measures Docker round trips independently of daemon latency.
func TestPutAllCalls(t *testing.T) {
	for _, missing := range []int{0, 2, 4} {
		t.Run(fmt.Sprint(missing), func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "calls")
			t.Setenv("HOSTSTATE_TEST_CALLS", log)
			t.Setenv("HOSTSTATE_TEST_MISSING", fmt.Sprint(missing))
			t.Setenv("HOSTSTATE_TEST_PREFIX", "umask 077\n"+abandonedUploadCleanupScript)
			script := `#!/bin/sh
printf '%s %s\n' "$1" "$2" >> "$HOSTSTATE_TEST_CALLS"
case "$1 $2" in
 'volume ls') printf 'forj-deploy-state-test|1|test\n' ;;
 'run --rm') i=0; while IFS= read -r digest; do
  if [ "$i" -lt "$HOSTSTATE_TEST_MISSING" ]; then printf '%s\n' "$digest"; fi
  i=$((i+1))
 done ;;
 'create --pull=missing')
  while [ "$1" != '-c' ]; do shift; done
  shift
  case "$1" in "$HOSTSTATE_TEST_PREFIX"*) ;; *) exit 1;; esac
  printf '%064d\n' 1 ;;
 'start --attach') cat >/dev/null ;;
 'rm --force') exit 0 ;;
 *) exit 1 ;;
esac
`
			if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			source := filepath.Join(dir, "blob")
			if err := os.WriteFile(source, []byte("test"), 0600); err != nil {
				t.Fatal(err)
			}
			sources := map[string]string{}
			for i := range 4 {
				sources[fmt.Sprintf("%064x", i)] = source
			}
			if err := (Store{Project: "test"}).PutAll(t.Context(), sources); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := strings.Count(string(data), "\n"), 2+3*missing; got != want {
				t.Fatalf("Docker calls=%d want=%d: %s", got, want, data)
			}
			t.Logf("four digests, missing=%d Docker calls=%d", missing, 2+3*missing)
		})
	}
}

// TestUploadProgress keeps fast transfers quiet, limits long-running CI output
// and proves that observation leaves the byte stream and EOF unchanged.
func TestUploadProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls []string
		store := Store{UploadProgress: func(file, count int, sent, size int64) {
			calls = append(calls, fmt.Sprintf("%d/%d %d/%d", file, count, sent, size))
		}}
		const content = "abcdefgh"
		quick := store.trackUpload(strings.NewReader(content), 1, 2, int64(len(content)))
		time.Sleep(time.Minute) // A slow helper image pull precedes the upload.
		if got, err := io.ReadAll(quick); err != nil || string(got) != content || len(calls) != 0 {
			t.Fatalf("fast upload: %q, %v, %v", got, calls, err)
		}
		slow := store.trackUpload(strings.NewReader(content), 2, 2, int64(len(content)))
		var got strings.Builder
		for _, elapsed := range []time.Duration{0, 5, 29, 1} {
			time.Sleep(elapsed * time.Second)
			if _, err := io.CopyN(&got, slow, 2); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := slow.Read(make([]byte, 1)); err != io.EOF || got.String() != content || strings.Join(calls, ",") != "2/2 2/8,2/2 6/8" {
			t.Fatalf("slow upload: %q, %v, %v", got.String(), calls, err)
		}
	})
}

// TestDockerPutAll verifies partial batches, deduplication, and fail-closed corruption.
func TestDockerPutAll(t *testing.T) {
	store := dockerStore(t)
	sources := map[string]string{}
	for _, content := range []string{"first executable", "second executable", "third executable"} {
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
		source := filepath.Join(t.TempDir(), "app")
		if err := os.WriteFile(source, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		sources[digest] = source
	}
	if err := store.PutAll(t.Context(), nil); err != nil {
		t.Fatal("empty batch", err)
	}
	var first string
	for digest, source := range sources {
		first = digest
		if err := store.Put(t.Context(), digest, source); err != nil {
			t.Fatal(err)
		}
		break
	}
	if err := store.PutAll(t.Context(), sources); err != nil {
		t.Fatal("partial batch", err)
	}
	for digest := range sources {
		destination := filepath.Join(t.TempDir(), "app")
		if err := store.Get(t.Context(), digest, destination); err != nil {
			t.Fatal("batch round trip", err)
		}
		sources[digest] = "absent-local-file"
	}
	if err := store.PutAll(t.Context(), sources); err != nil {
		t.Fatal("warm batch needed local sources", err)
	}
	if err := store.helper(t.Context(), nil, nil, `printf corrupt >> /state/blobs/$1`, first); err != nil {
		t.Fatal(err)
	}
	missing := strings.Repeat("0", 64)
	sources[missing] = "absent-local-file"
	if err := store.PutAll(t.Context(), sources); err == nil || !strings.Contains(err.Error(), "read deployment state helper") {
		t.Fatal("corruption did not fail before upload", err)
	}
	if err := store.Check(t.Context(), []string{missing}); err == nil {
		t.Fatal("corruption batch published missing blob")
	}
}

// TestPutAllInvalidResponse rejects unexpected or repeated digests before writing.
func TestPutAllInvalidResponse(t *testing.T) {
	first, second := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for _, response := range []string{"unexpected\n", first + "\n" + first + "\n", second + "\n" + first + "\n", strings.Repeat("c", 64) + "\n", first + "\nextra"} {
		t.Run(fmt.Sprintf("%x", sha256.Sum256([]byte(response)))[:8], func(t *testing.T) {
			dir := t.TempDir()
			script := `#!/bin/sh
case "$1 $2" in
 'volume ls') printf 'forj-deploy-state-test|1|test\n' ;;
 'run --rm') printf '%s' "$HOSTSTATE_TEST_RESPONSE" ;;
 *) exit 1 ;;
esac
`
			if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir)
			t.Setenv("HOSTSTATE_TEST_RESPONSE", response)
			err := (Store{Project: "test"}).PutAll(t.Context(), map[string]string{first: "unused", second: "unused"})
			if err == nil {
				t.Fatal("accepted invalid missing-digest response")
			}
		})
	}
}

// TestPutAllCleanupUnconfirmed preserves the lock signal across a failed upload.
func TestPutAllCleanupUnconfirmed(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
case "$1 $2" in
 'volume ls') printf 'forj-deploy-state-test|1|test\n';;
 'run --rm') while IFS= read -r digest; do printf '%s\n' "$digest"; done;;
 'create --pull=missing') printf '%064d\n' 1;;
 'start --attach') /bin/cat >/dev/null; exit 1;;
 *) exit 1;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	source := filepath.Join(dir, "app")
	if err := os.WriteFile(source, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	err := (Store{Project: "test"}).PutAll(t.Context(), map[string]string{strings.Repeat("a", 64): source})
	if !errors.Is(err, ErrCleanupUnconfirmed) {
		t.Fatal("batch upload lost lock signal", err)
	}
}

// TestReadHelperStartupFailure keeps reads blocked and gives conditional prefetch guidance.
func TestReadHelperStartupFailure(t *testing.T) {
	for _, test := range []struct {
		name, code string
		prefetch   bool
	}{
		{"missing image with offline registry", "125", true},
		{"daemon access failure", "125", true},
		{"state integrity failure", "1", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "calls")
			t.Setenv("HOSTSTATE_TEST_CALLS", log)
			t.Setenv("HOSTSTATE_TEST_EXIT", test.code)
			t.Setenv("HOSTSTATE_TEST_IMAGE", helperImage)
			script := `#!/bin/sh
set -eu
printf '%s\n' "$1 $2" >> "$HOSTSTATE_TEST_CALLS"
test "$1 $2" = '--context fixture' || exit 99
shift 2
case "$1 $2" in
 'volume ls') printf 'forj-deploy-state-test|1|test\n' ;;
 'run --rm')
  case "$*" in *--pull=missing*',readonly '*"$HOSTSTATE_TEST_IMAGE"*) ;; *) exit 99;; esac
  printf 'SECRET_DOCKER_ERROR' >&2
  exit "$HOSTSTATE_TEST_EXIT"
  ;;
 *) exit 99 ;;
esac
`
			if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir)
			data, err := (Store{Project: "test", Args: []string{"--context", "fixture"}}).Load(t.Context())
			if err == nil || data != nil {
				t.Fatalf("read failure exposed data or succeeded: %q, %v", data, err)
			}
			if strings.Contains(err.Error(), "SECRET") {
				t.Fatalf("read failure exposed raw Docker output: %v", err)
			}
			if got := strings.Contains(err.Error(), "docker pull "+helperImage); got != test.prefetch {
				t.Fatalf("unexpected prefetch guidance: %v", err)
			}
			if test.prefetch && (!strings.Contains(err.Error(), "If the pinned helper image is unavailable") || !strings.Contains(err.Error(), "same Docker target")) {
				t.Fatalf("startup failure misdiagnosed or missing target: %v", err)
			}
			calls, readErr := os.ReadFile(log)
			if readErr != nil || string(calls) != "--context fixture\n--context fixture\n" {
				t.Fatalf("failed read performed extra operations: %s, %v", calls, readErr)
			}
		})
	}
}

// stateResponse builds the unchanged disk envelope for transfer fixtures.
func stateResponse(data []byte) []byte {
	digest := sha256.Sum256(data)
	return append(fmt.Appendf(nil, "%d %x\n", len(data), digest), data...)
}

// gzipStateResponse wraps fixture bytes in the SSH transfer envelope.
func gzipStateResponse(t testing.TB, payload []byte) []byte {
	t.Helper()
	var output bytes.Buffer
	output.WriteString("present-gzip\n")
	writer, err := gzip.NewWriterLevel(&output, gzip.BestSpeed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

// TestSSHTransport checks Docker flag, context and environment precedence without discovery.
func TestSSHTransport(t *testing.T) {
	for _, test := range []struct {
		name, host, environmentContext, context string
		args                                    []string
		want                                    bool
	}{
		{name: "local"},
		{name: "environment", host: "ssh://fixture", want: true},
		{name: "environment context", host: "ssh://fixture", environmentContext: "fixture"},
		{name: "scoped context", host: "ssh://fixture", context: "fixture"},
		{name: "explicit host", args: []string{"--host", "ssh://fixture"}, environmentContext: "fixture", context: "fixture", want: true},
		{name: "explicit local", args: []string{"--host", "unix:///fixture"}, host: "ssh://fixture"},
		{name: "explicit context", args: []string{"--context", "fixture"}, host: "ssh://fixture"},
		{name: "incomplete host", args: []string{"--host"}, host: "ssh://fixture"},
		{name: "empty host", args: []string{"--host", ""}, host: "ssh://fixture"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("DOCKER_HOST", test.host)
			t.Setenv("DOCKER_CONTEXT", test.environmentContext)
			ctx := compose.WithDockerContext(t.Context(), test.context)
			if got := (Store{Args: test.args}).sshTransport(ctx); got != test.want {
				t.Fatalf("ssh transport = %v, want %v", got, test.want)
			}
		})
	}
}

// TestDecodeStateResponse rejects incomplete and oversized transfers before returning state.
func TestDecodeStateResponse(t *testing.T) {
	data := bytes.Repeat([]byte("services:\n  app:\n    environment:\n      APP_ENV: production\n"), 4096)
	payload := stateResponse(data)
	compressed := gzipStateResponse(t, payload)
	corrupt := bytes.Clone(payload)
	corrupt[len(corrupt)-1] ^= 1
	badTrailer := bytes.Clone(compressed)
	badTrailer[len(badTrailer)-1] ^= 1
	for _, test := range []struct {
		name     string
		response []byte
		want     []byte
		error    string
	}{
		{name: "absent"},
		{name: "plaintext", response: append([]byte("present\n"), payload...), want: data},
		{name: "compressed", response: compressed, want: data},
		{name: "empty compressed state", response: gzipStateResponse(t, stateResponse(nil)), want: []byte{}},
		{name: "framing", response: []byte("gzip\n"), error: "invalid deployment state response"},
		{name: "gzip header", response: []byte("present-gzip\ninvalid"), error: "invalid deployment state response"},
		{name: "encoded limit", response: make([]byte, maxStateTransfer+1), error: "invalid deployment state response"},
		{name: "truncated header", response: compressed[:15], error: "invalid deployment state response"},
		{name: "truncated stream", response: compressed[:len(compressed)/2], error: "invalid deployment state size"},
		{name: "missing trailer", response: compressed[:len(compressed)-8], error: "invalid deployment state response"},
		{name: "bad trailer", response: badTrailer, error: "invalid deployment state response"},
		{name: "trailing bytes", response: append(bytes.Clone(compressed), 'x'), error: "invalid deployment state response"},
		{name: "extra member", response: append(bytes.Clone(compressed), compressed[len("present-gzip\n"):]...), error: "invalid deployment state response"},
		{name: "long header", response: gzipStateResponse(t, bytes.Repeat([]byte("x"), 129)), error: "invalid deployment state header"},
		{name: "invalid header", response: gzipStateResponse(t, []byte("1 invalid\nx")), error: "invalid deployment state header"},
		{name: "negative size", response: gzipStateResponse(t, []byte("-1 "+strings.Repeat("a", 64)+"\n")), error: "invalid deployment state size"},
		{name: "decoded limit", response: gzipStateResponse(t, []byte(fmt.Sprintf("%d %s\n", maxState+1, strings.Repeat("a", 64)))), error: "invalid deployment state size"},
		{name: "decoded overflow", response: gzipStateResponse(t, append(stateResponse(nil), bytes.Repeat([]byte("x"), 1<<20)...)), error: "invalid deployment state response"},
		{name: "short data", response: gzipStateResponse(t, payload[:len(payload)-1]), error: "invalid deployment state size"},
		{name: "checksum", response: gzipStateResponse(t, corrupt), error: "deployment state checksum mismatch"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := decodeStateResponse(test.response)
			if test.error != "" {
				if err == nil || err.Error() != test.error || got != nil {
					t.Fatalf("decode returned %d bytes, %v; want %s", len(got), err, test.error)
				}
			} else if err != nil || !bytes.Equal(got, test.want) {
				t.Fatalf("decode returned %d bytes, %v; want %d bytes", len(got), err, len(test.want))
			}
		})
	}
}

// TestStateHeaderValidation applies the same bounded disk header rules to both transports.
func TestStateHeaderValidation(t *testing.T) {
	valid := stateResponse([]byte("private state"))
	corrupt := bytes.Clone(valid)
	corrupt[len(corrupt)-1] ^= 1
	for _, test := range []struct {
		name    string
		payload []byte
		want    string
	}{
		{"oversized header", bytes.Repeat([]byte("x"), 1<<20), "invalid deployment state header"},
		{"padded header", append(bytes.Repeat([]byte(" "), 128), valid...), "invalid deployment state header"},
		{"missing newline", bytes.TrimSuffix(stateResponse(nil), []byte("\n")), "invalid deployment state header"},
		{"invalid digest", []byte("1 invalid\nx"), "invalid deployment state header"},
		{"invalid size", []byte("invalid " + strings.Repeat("a", 64) + "\n"), "invalid deployment state size"},
		{"negative size", []byte("-1 " + strings.Repeat("a", 64) + "\n"), "invalid deployment state size"},
		{"oversized state", fmt.Appendf(nil, "%d %s\n", maxState+1, strings.Repeat("a", 64)), "invalid deployment state size"},
		{"short state", valid[:len(valid)-1], "invalid deployment state size"},
		{"checksum", corrupt, "deployment state checksum mismatch"},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, compressed := range []bool{false, true} {
				t.Run(fmt.Sprintf("gzip=%v", compressed), func(t *testing.T) {
					wire := append([]byte("present\n"), test.payload...)
					if compressed {
						wire = gzipStateResponse(t, test.payload)
					}
					data, err := decodeStateResponse(wire)
					if data != nil || err == nil || err.Error() != test.want {
						t.Fatalf("decode returned %d bytes, %v; want %s", len(data), err, test.want)
					}
				})
			}
		})
	}
}

// realisticOverrideState models active and pending JSON snapshots of an 8 MiB override.
func realisticOverrideState(t testing.TB) []byte {
	t.Helper()
	var override bytes.Buffer
	for i := 0; override.Len() < 8<<20; i++ {
		fmt.Fprintf(&override, "  service%d:\n    image: registry.example.com/team/service%d:v42\n    environment:\n      APP_ENV: production\n      SERVICE_URL: https://service%d.example.com\n", i, i, i)
	}
	// Active and pending snapshots each retain a base64-encoded override in JSON.
	data, err := json.Marshal(map[string]any{
		"Version": 1, "Project": "shop-production", "Override": override.Bytes(),
		"Pending": map[string]any{"Override": override.Bytes()},
	})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// BenchmarkStateTransfer compares decoding costs and wire sizes for an 8 MiB saved override.
func BenchmarkStateTransfer(b *testing.B) {
	data := realisticOverrideState(b)
	payload := stateResponse(data)
	plain := append([]byte("present\n"), payload...)
	compressed := gzipStateResponse(b, payload)
	for _, test := range []struct {
		name string
		wire []byte
	}{{"plain", plain}, {"gzip", compressed}} {
		b.Run(test.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(data)))
			for b.Loop() {
				if _, err := decodeStateResponse(test.wire); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(len(test.wire)), "wire-B")
		})
	}
}

// TestDockerStateTransfer checks the pinned helper's framing and gzip against a local fixture.
func TestDockerStateTransfer(t *testing.T) {
	store := dockerStore(t)
	large := realisticOverrideState(t)
	for _, test := range []struct {
		name      string
		data      []byte
		threshold int
		frame     string
	}{
		{"small SSH", []byte("private settings"), stateCompressionThreshold, "present\n"},
		{"large local", large, 0, "present\n"},
		{"large SSH", large, stateCompressionThreshold, "present-gzip\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := store.Save(t.Context(), test.data); err != nil {
				t.Fatal(err)
			}
			var wire bytes.Buffer
			started := time.Now()
			if err := store.readHelper(t.Context(), nil, &boundedWriter{writer: &wire, remaining: maxStateTransfer}, stateReadScript, fmt.Sprint(maxState+128), fmt.Sprint(test.threshold)); err != nil {
				t.Fatal(err)
			}
			t.Logf("state helper transfer: %d wire bytes for %d saved bytes in %s", wire.Len(), len(test.data), time.Since(started))
			if !bytes.HasPrefix(wire.Bytes(), []byte(test.frame)) {
				t.Fatal("unexpected transfer framing")
			}
			got, err := decodeStateResponse(wire.Bytes())
			if err != nil || !bytes.Equal(got, test.data) {
				t.Fatalf("helper round trip: %v", err)
			}
		})
	}
}
