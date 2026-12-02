package apiindex

import (
	"bytes"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestOpenAPIValidationCacheReusesOnlyMatchingReceipts covers refresh after a spec or validator change.
func TestOpenAPIValidationCacheReusesOnlyMatchingReceipts(t *testing.T) {
	spec := []byte(`{"openapi":"3.0.3","info":{"title":"API","version":"1"},"paths":{}}`)
	cache := openAPIValidationCache{
		path:     filepath.Join(t.TempDir(), "cache", ".openapi.validated"),
		identity: sha256.Sum256([]byte("validator build 1")),
	}
	if err := cache.validate(spec); err != nil {
		t.Fatal(err)
	}
	receipt, err := os.ReadFile(cache.path)
	if err != nil {
		t.Fatal(err)
	}
	timestamp := time.Unix(1_600_000_000, 0)
	if err := os.Chtimes(cache.path, timestamp, timestamp); err != nil {
		t.Fatal(err)
	}
	if err := cache.validate(spec); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(cache.path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(timestamp) {
		t.Fatal("matching receipt was rewritten")
	}

	invalid := []byte(`{"openapi":"3.0.3","paths":{}}`)
	if err := cache.validate(invalid); err == nil {
		t.Fatal("changed spec bypassed validation")
	}
	unchangedReceipt, err := os.ReadFile(cache.path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(receipt, unchangedReceipt) {
		t.Fatal("failed validation replaced the last valid receipt")
	}

	cache.identity = sha256.Sum256([]byte("validator build 2"))
	if err := cache.validate(spec); err != nil {
		t.Fatal(err)
	}
	updated, err := os.ReadFile(cache.path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(receipt, updated) {
		t.Fatal("validator identity change did not refresh the receipt")
	}
}

// TestOpenAPIValidationCacheFallsBackToValidation verifies cache errors cannot approve a bad spec or block a good one.
func TestOpenAPIValidationCacheFallsBackToValidation(t *testing.T) {
	parentFile := filepath.Join(t.TempDir(), "unavailable")
	if err := os.WriteFile(parentFile, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	caches := map[string]openAPIValidationCache{
		"disabled": {},
		"corrupt":  {path: parentFile},
		"unavailable": {
			path: filepath.Join(parentFile, ".openapi.validated"),
		},
	}
	for name, cache := range caches {
		t.Run(name, func(t *testing.T) {
			if err := cache.validate([]byte(`{"openapi":"3.0.3","paths":{}}`)); err == nil {
				t.Fatal("invalid spec passed validation")
			}
			if err := cache.validate([]byte(`{"openapi":"3.0.3","info":{"title":"API","version":"1"},"paths":{}}`)); err != nil {
				t.Fatal(err)
			}
		})
	}
}
