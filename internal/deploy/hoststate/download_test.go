package hoststate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// batchDownloadDocker records Docker invocations and emits a controlled binary stream.
func batchDownloadDocker(t *testing.T, payload []byte, fail bool) (string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	log, request := filepath.Join(dir, "calls"), filepath.Join(dir, "request")
	response := filepath.Join(dir, "response")
	if err := os.WriteFile(response, payload, 0600); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$HOSTSTATE_GET_CALLS"
case "$1 $2" in
 'volume ls') printf 'forj-deploy-state-test|1|test\n';;
 'run --rm') /bin/cat > "$HOSTSTATE_GET_REQUEST"
  /bin/cat "$HOSTSTATE_GET_RESPONSE"
  exit "$HOSTSTATE_GET_STATUS";;
 *) exit 1;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("HOSTSTATE_GET_CALLS", log)
	t.Setenv("HOSTSTATE_GET_REQUEST", request)
	t.Setenv("HOSTSTATE_GET_RESPONSE", response)
	status := "0"
	if fail {
		status = "1"
	}
	t.Setenv("HOSTSTATE_GET_STATUS", status)
	return log, request
}

// TestGetAllCalls checks constant round trips, binary framing, fanout and private output.
func TestGetAllCalls(t *testing.T) {
	for _, count := range []int{1, 2, 4} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			var stream bytes.Buffer
			destinations := make(map[string][]string)
			contents := make(map[string][]byte)
			for i := range count {
				content := []byte(fmt.Sprintf("executable %d\x00\n", i))
				if i == 0 {
					content = nil
				}
				digest := fmt.Sprintf("%x", sha256.Sum256(content))
				contents[digest] = content
				destinations[digest] = []string{filepath.Join(t.TempDir(), "app"), filepath.Join(t.TempDir(), "app")}
			}
			var digests []string
			for digest := range destinations {
				digests = append(digests, digest)
			}
			slices.Sort(digests)
			for _, digest := range digests {
				fmt.Fprintf(&stream, "%s %d\n", digest, len(contents[digest]))
				stream.Write(contents[digest])
			}
			log, request := batchDownloadDocker(t, stream.Bytes(), false)
			if err := (Store{Project: "test"}).GetAll(t.Context(), destinations); err != nil {
				t.Fatal(err)
			}
			input, err := os.ReadFile(request)
			if err != nil || string(input) != strings.Join(digests, "\n")+"\n" {
				t.Fatal("request did not contain each sorted digest once", string(input), err)
			}
			calls, err := os.ReadFile(log)
			if err != nil || strings.Count(string(calls), helperImage) != 1 || strings.Count(string(calls), "volume ls") != 1 {
				t.Fatal("expected one lookup and one pinned helper", string(calls), err)
			}
			if !strings.Contains(string(calls), "dst=/state,readonly") {
				t.Fatal("download helper mounted writable state")
			}
			for digest, paths := range destinations {
				for _, path := range paths {
					got, err := os.ReadFile(path)
					if err != nil || !bytes.Equal(got, contents[digest]) {
						t.Fatal("incorrect recovered bytes", err)
					}
					info, err := os.Stat(path)
					if err != nil || info.Mode().Perm() != 0600 {
						t.Fatal("destination is not private", err)
					}
				}
			}
			t.Logf("%d unique executables, %d destinations: Docker calls=2", count, count*2)
		})
	}
}

// TestGetAllFailures prevents malformed streams and helper failures from replacing destinations.
func TestGetAllFailures(t *testing.T) {
	content := []byte("saved executable")
	digest := fmt.Sprintf("%x", sha256.Sum256(content))
	valid := fmt.Sprintf("%s %d\n%s", digest, len(content), content)
	for _, tc := range []struct {
		name, response string
		fail           bool
	}{
		{name: "checksum", response: fmt.Sprintf("%s 7\ncorrupt", digest)},
		{name: "truncated", response: valid[:len(valid)-1]},
		{name: "incomplete length", response: fmt.Sprintf("%s %d\n%s", digest, len(content)+1, content)},
		{name: "size overflow", response: digest + " 99999999999999999999\n"},
		{name: "missing", response: ""},
		{name: "oversized", response: fmt.Sprintf("%s %d\n", digest, maxBlob+1)},
		{name: "negative", response: digest + " -1\n"},
		{name: "invalid size", response: digest + " x\n"},
		{name: "long header", response: strings.Repeat("x", 129)},
		{name: "unexpected digest", response: strings.Repeat("a", 64) + " 0\n"},
		{name: "extra header field", response: digest + " 0 extra\n"},
		{name: "trailing", response: valid + "extra"},
		{name: "helper failed", response: valid, fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			batchDownloadDocker(t, []byte(tc.response), tc.fail)
			dir := t.TempDir()
			path := filepath.Join(dir, "app")
			if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := (Store{Project: "test"}).Get(t.Context(), digest, path); err == nil {
				t.Fatal("accepted invalid download")
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != "original" {
				t.Fatal("failed download replaced destination", err)
			}
			files, err := os.ReadDir(dir)
			if err != nil || len(files) != 1 {
				t.Fatal("failed download left temporary files", files, err)
			}
		})
	}
}

// TestGetAllValidation rejects invalid destinations and digests before invoking Docker.
func TestGetAllValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app")
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	first, second := strings.Repeat("a", 64), strings.Repeat("b", 64)
	store := Store{Project: "test"}
	for _, tc := range []struct {
		destinations map[string][]string
		message      string
	}{
		{map[string][]string{"invalid": {path}}, "invalid deployment blob digest"},
		{map[string][]string{first: {link}}, "deployment blob destination is a symlink"},
		{map[string][]string{first: {path, path}}, "duplicate deployment blob destination"},
		{map[string][]string{first: {path}, second: {path}}, "duplicate deployment blob destination"},
	} {
		if err := store.GetAll(t.Context(), tc.destinations); err == nil || err.Error() != tc.message {
			t.Fatal("incorrect batch validation", err)
		}
	}
	if err := store.GetAll(t.Context(), nil); err != nil {
		t.Fatal("empty batch used Docker", err)
	}
	if err := store.GetAll(t.Context(), map[string][]string{first: nil}); err != nil {
		t.Fatal("unused digest used Docker", err)
	}
}

// TestGetAllPartialFailure keeps earlier verified destinations intact when later work fails.
func TestGetAllPartialFailure(t *testing.T) {
	content := []byte("saved executable")
	digest := fmt.Sprintf("%x", sha256.Sum256(content))
	valid := fmt.Sprintf("%s %d\n%s", digest, len(content), content)
	for _, failure := range []string{"later blob", "duplicate copy", "first destination"} {
		t.Run(failure, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "app")
			if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			destinations := map[string][]string{digest: {path}}
			switch failure {
			case "later blob":
				destinations[strings.Repeat("f", 64)] = []string{filepath.Join(dir, "other")}
			case "duplicate copy":
				destinations[digest] = append(destinations[digest], filepath.Join(dir, "absent", "app"))
			case "first destination":
				destinations[digest] = []string{filepath.Join(dir, "absent", "app")}
			}
			batchDownloadDocker(t, []byte(valid), false)
			if err := (Store{Project: "test"}).GetAll(t.Context(), destinations); err == nil {
				t.Fatal("accepted incomplete batch")
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != "original" {
				t.Fatal("partial failure replaced verified destination", err)
			}
			files, err := os.ReadDir(dir)
			if err != nil || len(files) != 1 {
				t.Fatal("partial failure leaked temporary files", files, err)
			}
		})
	}
}

// TestDockerGetAll verifies real helper framing across multiple blobs and duplicate contexts.
func TestDockerGetAll(t *testing.T) {
	store := dockerStore(t)
	destinations := make(map[string][]string)
	contents := make(map[string][]byte)
	for _, content := range [][]byte{nil, []byte("first\x00\nexecutable"), bytes.Repeat([]byte("second\n"), 100000)} {
		digest := fmt.Sprintf("%x", sha256.Sum256(content))
		source := filepath.Join(t.TempDir(), "source")
		if err := os.WriteFile(source, content, 0600); err != nil {
			t.Fatal(err)
		}
		if err := store.Put(t.Context(), digest, source); err != nil {
			t.Fatal(err)
		}
		destinations[digest] = []string{filepath.Join(t.TempDir(), "app"), filepath.Join(t.TempDir(), "app")}
		contents[digest] = content
	}
	if err := store.GetAll(t.Context(), destinations); err != nil {
		t.Fatal(err)
	}
	for digest, paths := range destinations {
		for _, path := range paths {
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, contents[digest]) {
				t.Fatal("batch round trip", err)
			}
		}
	}
	for digest := range destinations {
		if err := store.helper(t.Context(), nil, nil, `printf corrupt >> /state/blobs/$1`, digest); err != nil {
			t.Fatal(err)
		}
		break
	}
	if err := store.GetAll(t.Context(), destinations); err == nil {
		t.Fatal("accepted corrupt batch")
	}
	for digest, paths := range destinations {
		for _, path := range paths {
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, contents[digest]) {
				t.Fatal("corrupt batch changed destination", err)
			}
		}
	}
}

// TestGetAllRejectsStalledHelper confirms a parser failure cancels a still-running helper.
func TestGetAllRejectsStalledHelper(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	script := `#!/bin/sh
case "$1 $2" in
 'volume ls') printf 'forj-deploy-state-test|1|test\n';;
 'run --rm') printf 'invalid\n'; exec /bin/sleep 30;;
 *) exit 1;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err := (Store{Project: "test"}).Get(ctx, strings.Repeat("a", 64), filepath.Join(dir, "app"))
	if err == nil || !strings.Contains(err.Error(), "invalid deployment blob response") {
		t.Fatal("lost parser failure", err)
	}
	if ctx.Err() != nil {
		t.Fatal("parser waited for stalled helper", ctx.Err())
	}
}

// cancelingBlobReader cancels a local copy after it has already made progress.
type cancelingBlobReader struct {
	reader *bytes.Reader
	cancel context.CancelFunc
	reads  int
}

// Read cancels on the second chunk so staging must discard a partially written file.
func (r *cancelingBlobReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	r.reads++
	if r.reads == 2 {
		r.cancel()
	}
	return n, err
}

// TestStageBlobCancellation stops local fanout copies and removes their partial files.
func TestStageBlobCancellation(t *testing.T) {
	for _, before := range []bool{true, false} {
		t.Run(fmt.Sprint(before), func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "app")
			if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			content := bytes.Repeat([]byte("x"), 128<<10)
			digest := fmt.Sprintf("%x", sha256.Sum256(content))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			input := &cancelingBlobReader{reader: bytes.NewReader(content), cancel: cancel}
			if before {
				cancel()
			}
			if _, err := stageBlob(ctx, input, path, digest); !errors.Is(err, context.Canceled) {
				t.Fatal("copy did not preserve cancellation", err)
			}
			if input.reader.Len() == 0 {
				t.Fatal("canceled copy consumed the entire blob")
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != "original" {
				t.Fatal("canceled copy replaced destination", err)
			}
			files, err := os.ReadDir(dir)
			if err != nil || len(files) != 1 {
				t.Fatal("canceled copy left staged files", files, err)
			}
		})
	}
}

// publicationContext triggers cancellation at a deterministic destination state.
type publicationContext struct {
	context.Context
	cancel context.CancelFunc
	ready  func() bool
}

// Err observes completed publication before allowing another destination replacement.
func (c publicationContext) Err() error {
	if c.ready() {
		c.cancel()
	}
	return c.Context.Err()
}

// TestPublishBlobsCancellation preserves destinations when cancellation precedes their replacement.
func TestPublishBlobsCancellation(t *testing.T) {
	for _, during := range []bool{false, true} {
		t.Run(fmt.Sprint(during), func(t *testing.T) {
			dir := t.TempDir()
			paths := []string{filepath.Join(dir, "first"), filepath.Join(dir, "second")}
			staged := make(map[string]string)
			for _, path := range paths {
				if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
					t.Fatal(err)
				}
				temp := path + ".staged"
				if err := os.WriteFile(temp, []byte("replacement"), 0600); err != nil {
					t.Fatal(err)
				}
				staged[path] = temp
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			publication := publicationContext{Context: ctx, cancel: cancel, ready: func() bool {
				if !during {
					return true
				}
				got, err := os.ReadFile(paths[0])
				return err == nil && string(got) == "replacement"
			}}
			digest := strings.Repeat("a", 64)
			if err := publishBlobs(publication, []string{digest}, map[string][]string{digest: paths}, staged); !errors.Is(err, context.Canceled) {
				t.Fatal("publication ignored cancellation", err)
			}
			for i, path := range paths {
				want := "original"
				if during && i == 0 {
					want = "replacement"
				}
				got, err := os.ReadFile(path)
				if err != nil || string(got) != want {
					t.Fatal("incorrect publication after cancellation", path, string(got), err)
				}
			}
		})
	}
}
