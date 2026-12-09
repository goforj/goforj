// Package lighthouseui provides the compiled Lighthouse console assets.
package lighthouseui

import (
	"embed"
	"fmt"
	"io"
	"io/fs"
)

// files embeds only the compiled UI, keeping renderer templates out of App binaries.
//
//go:embed dist/* dist/assets/*
var files embed.FS

// assets caches file contents once so requests reuse the embedded bytes.
var assets = loadAssets()

// loadAssets prepares the same root and assets entries served by generated consoles.
func loadAssets() map[string]io.WriterTo {
	result := make(map[string]io.WriterTo)
	for _, dir := range []string{"dist", "dist/assets"} {
		entries, err := files.ReadDir(dir)
		if err != nil {
			panic(err)
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			data, err := files.ReadFile(dir + "/" + name)
			if err != nil {
				panic(err)
			}
			if dir == "dist/assets" {
				name = "assets/" + name
			}
			result[name] = &asset{data: data}
		}
	}
	return result
}

// asset holds immutable compiled UI contents shared by all requests.
type asset struct {
	data []byte
}

// WriteTo writes the cached asset without copying its full contents per request.
func (a *asset) WriteTo(w io.Writer) (int64, error) {
	n, err := w.Write(a.data)
	if n < len(a.data) && err == nil {
		err = io.ErrShortWrite
	}
	return int64(n), err
}

// Lookup finds an asset relative to the UI root.
// The returned writer reuses immutable cached contents and supports concurrent calls.
// Missing assets return an error matching fs.ErrNotExist.
func Lookup(name string) (io.WriterTo, error) {
	data, ok := assets[name]
	if !ok {
		return nil, fmt.Errorf("asset not found: %s: %w", name, fs.ErrNotExist)
	}
	return data, nil
}
