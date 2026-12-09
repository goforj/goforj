// Package lighthouseui serves the embedded Lighthouse dashboard on a web router group.
package lighthouseui

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"sync"

	"github.com/goforj/web"
)

// files keeps the stock dashboard in the framework module.
//
//go:embed dist/* dist/assets/*
var files embed.FS

// stock loads the dashboard once and only for Apps that use the framework bundle.
var stock = sync.OnceValue(func() Bundle { return Embedded(files, "dist") })

// Bundle holds the dashboard files available to the browser. Customize local
// entries during initialization, before the HTTP server starts.
type Bundle map[string][]byte

// Embedded loads root files and immediate assets from a compiled dashboard.
// It panics if the embedded build is incomplete or unreadable.
func Embedded(files fs.FS, root string) Bundle {
	bundle := make(Bundle)
	for _, prefix := range []string{"", "assets/"} {
		entries, err := fs.ReadDir(files, path.Join(root, prefix))
		if err != nil {
			panic(err)
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := prefix + entry.Name()
			data, err := fs.ReadFile(files, path.Join(root, name))
			if err != nil {
				panic(err)
			}
			bundle[name] = data
		}
	}
	return bundle
}

// ReadAsset returns a private copy for older Project code that reads the stock dashboard.
func ReadAsset(name string) ([]byte, error) {
	data, err := stock().ReadAsset(name)
	return bytes.Clone(data), err
}

// ReadAsset returns the underlying bytes so existing local dashboard customizations keep working.
func (b Bundle) ReadAsset(name string) ([]byte, error) {
	data, ok := b[name]
	if !ok {
		return nil, &fs.PathError{Op: "read", Path: name, Err: fs.ErrNotExist}
	}
	return data, nil
}

// Mount serves the stock dashboard on the Lighthouse router group.
func Mount(group web.Router) {
	stock().Mount(group)
}

// Mount serves a Project's dashboard on the Lighthouse router group.
// The explicit asset route keeps missing files out of the SPA fallback.
func (b Bundle) Mount(group web.Router) {
	index := func(r web.Context) error {
		data, err := b.ReadAsset("index.html")
		if err != nil {
			return err
		}
		return r.Blob(http.StatusOK, "text/html; charset=utf-8", data)
	}
	group.GET("", index)
	group.GET("/assets/*", func(r web.Context) error {
		name := strings.TrimPrefix(r.Param("*"), "/")
		data, ok := b["assets/"+name]
		if !ok {
			return r.NoContent(http.StatusNotFound)
		}
		contentType := ""
		switch {
		case strings.HasSuffix(name, ".css"):
			contentType = "text/css"
		case strings.HasSuffix(name, ".js"):
			contentType = "text/javascript"
		}
		return r.Blob(http.StatusOK, contentType, data)
	})
	group.GET("/*", index)
}
