package lighthouseui

import (
	"bytes"
	"errors"
	"io/fs"
	"testing"
	"testing/fstest"
)

// TestEmbeddedBundle keeps the released asset scope and byte-oriented owner customizations.
func TestEmbeddedBundle(t *testing.T) {
	files := fstest.MapFS{
		"dist/index.html":                {Data: []byte("local")},
		"dist/.root-hidden":              {Data: []byte("root")},
		"dist/assets/.direct":            {Data: []byte("direct")},
		"dist/assets/nested/private.txt": {Data: []byte("private")},
	}
	bundle := Embedded(files, "dist")
	for _, name := range []string{"index.html", ".root-hidden", "assets/.direct"} {
		data, err := bundle.ReadAsset(name)
		if err != nil || !bytes.Equal(data, files["dist/"+name].Data) {
			t.Fatalf("%s: %q, %v", name, data, err)
		}
	}
	if _, err := bundle.ReadAsset("assets/nested/private.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("nested asset visible")
	}
	data, _ := bundle.ReadAsset("index.html")
	data[0] = 'L'
	if string(bundle["index.html"]) != "Local" {
		t.Fatal("lost local byte mutation")
	}
	if got := testing.AllocsPerRun(100, func() { _, _ = bundle.ReadAsset("index.html") }); got != 0 {
		t.Fatalf("asset lookup allocated %v times", got)
	}
}

// TestReadAssetCompatibility keeps callers from modifying the stock dashboard through a returned slice.
func TestReadAssetCompatibility(t *testing.T) {
	first, err := ReadAsset("index.html")
	if err != nil {
		t.Fatal(err)
	}
	first[0] ^= 1
	second, err := ReadAsset("index.html")
	if err != nil || first[0] == second[0] {
		t.Fatal("stock contents mutated")
	}
	if _, err := ReadAsset("missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing asset: %v", err)
	}
}
