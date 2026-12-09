package lighthouseui

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"testing"
)

// TestLookupMatchesCompiledAssets verifies every served file retains its compiled bytes.
func TestLookupMatchesCompiledAssets(t *testing.T) {
	for name := range assets {
		asset, err := Lookup(name)
		if err != nil {
			t.Fatal(err)
		}
		var body bytes.Buffer
		n, err := asset.WriteTo(&body)
		if err != nil {
			t.Fatal(err)
		}
		want, err := files.ReadFile("dist/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if n != int64(len(want)) || !bytes.Equal(body.Bytes(), want) {
			t.Fatalf("asset %s differs from compiled output", name)
		}
	}
	for _, name := range []string{"", "missing.js", "../dist/index.html", "/index.html", "dist/index.html", "assets/../index.html"} {
		if _, err := Lookup(name); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Lookup(%q) error = %v", name, err)
		}
	}
}

// assetWriter exercises write failures without modifying the immutable input.
type assetWriter struct{ err error }

// Write simulates a failed or short destination write.
func (w assetWriter) Write(p []byte) (int, error) { return 0, w.err }

// TestAssetWriteFailures preserves writer errors and detects incomplete writes.
func TestAssetWriteFailures(t *testing.T) {
	asset, err := Lookup("index.html")
	if err != nil {
		t.Fatal(err)
	}
	failed := errors.New("write failed")
	for _, want := range []error{failed, io.ErrShortWrite} {
		writer := assetWriter{err: failed}
		if want == io.ErrShortWrite {
			writer.err = nil
		}
		if n, err := asset.WriteTo(writer); n != 0 || !errors.Is(err, want) {
			t.Errorf("WriteTo = %d, %v; want 0, %v", n, err, want)
		}
	}
}

// TestAssetLookupAndWriteDoNotAllocate guards the request path against full asset copies.
func TestAssetLookupAndWriteDoNotAllocate(t *testing.T) {
	if got := testing.AllocsPerRun(100, func() {
		asset, err := Lookup("index.html")
		if err != nil {
			panic(err)
		}
		if _, err := asset.WriteTo(io.Discard); err != nil {
			panic(err)
		}
	}); got != 0 {
		t.Fatalf("allocations per asset request = %v, want 0", got)
	}
}

// TestAssetConcurrentWrites verifies that a cached writer has no shared cursor across requests.
func TestAssetConcurrentWrites(t *testing.T) {
	asset, err := Lookup("index.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := files.ReadFile("dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	for range 16 {
		t.Run("request", func(t *testing.T) {
			t.Parallel()
			var body bytes.Buffer
			if n, err := asset.WriteTo(&body); err != nil || n != int64(len(want)) || !bytes.Equal(body.Bytes(), want) {
				t.Fatalf("concurrent response = %d bytes, %v", n, err)
			}
		})
	}
}
