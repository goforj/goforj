package apiindex

import (
	"bytes"
	"crypto/sha256"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"

	"github.com/getkin/kin-openapi/openapi3"
)

// openAPIValidationCache remembers the last independently validated spec for an App.
type openAPIValidationCache struct {
	path     string
	identity [sha256.Size]byte
}

// openAPIValidatorIdentity keys receipts to validation policy, toolchain, and module versions.
var openAPIValidatorIdentity = sync.OnceValues(func() ([sha256.Size]byte, bool) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return [sha256.Size]byte{}, false
	}
	for _, module := range info.Deps {
		if module.Replace != nil && module.Replace.Version == "" {
			return [sha256.Size]byte{}, false
		}
	}
	// Bump the policy version when validation rules change independently of the dependencies.
	return sha256.Sum256([]byte("goforj-openapi-validation-v1\x00" + info.String())), true
})

// newOpenAPIValidationCache keeps validation receipts in the user's private indexing cache.
func newOpenAPIValidationCache(paths paths) openAPIValidationCache {
	cacheRoot, err := os.UserCacheDir()
	identity, known := openAPIValidatorIdentity()
	if err != nil || cacheRoot == "" || !known {
		return openAPIValidationCache{}
	}
	directory := filepath.Dir(apiIndexCachePathUnderRoot(paths, cacheRoot))
	return openAPIValidationCache{path: filepath.Join(directory, ".openapi.validated"), identity: identity}
}

// validate reuses successful validation only for the exact bytes and validator identity.
func (cache openAPIValidationCache) validate(content []byte) error {
	if cache.path == "" {
		return validateOpenAPIDocument(content)
	}
	digest := sha256.Sum256(content)
	key := append(cache.identity[:], digest[:]...)
	info, err := os.Lstat(cache.path)
	if err == nil && info.Mode().IsRegular() && info.Size() == int64(len(key)) {
		if previous, err := os.ReadFile(cache.path); err == nil && bytes.Equal(previous, key) {
			return nil
		}
	}
	if err := validateOpenAPIDocument(content); err != nil {
		return err
	}
	cache.remember(key)
	return nil
}

// validateOpenAPIDocument checks the projected bytes with an independent validator and local references only.
func validateOpenAPIDocument(content []byte) error {
	loader := openapi3.NewLoader()
	document, err := loader.LoadFromData(content)
	if err != nil {
		return err
	}
	return document.Validate(loader.Context)
}

// remember replaces the receipt atomically. An unavailable cache only costs extra validation.
func (cache openAPIValidationCache) remember(key []byte) {
	directory := filepath.Dir(cache.path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return
	}
	temp, err := os.CreateTemp(directory, ".openapi-validated-*")
	if err != nil {
		return
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.Write(key)
	if closeErr := temp.Close(); writeErr != nil || closeErr != nil {
		return
	}
	_ = os.Rename(temp.Name(), cache.path)
}
