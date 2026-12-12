// Package makertest provides assertions for generated source fixtures.
package makertest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// WriteFile writes a fixture with its parent directories.
func WriteFile(t *testing.T, path string, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// ReadFile reads a generated fixture.
func ReadFile(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(body)
}

// AssertContains checks expected registration changes.
func AssertContains(t *testing.T, path string, needles []string) {
	t.Helper()
	body := ReadFile(t, path)
	for _, needle := range needles {
		if !strings.Contains(body, needle) {
			t.Fatalf("expected %s to contain %q, got:\n%s", path, needle, body)
		}
	}
}

// AssertNotContains checks removed registrations.
func AssertNotContains(t *testing.T, path string, needles []string) {
	t.Helper()
	body := ReadFile(t, path)
	for _, needle := range needles {
		if strings.Contains(body, needle) {
			t.Fatalf("expected %s not to contain %q, got:\n%s", path, needle, body)
		}
	}
}

// AssertMissing checks that removal deleted a generated file.
func AssertMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err == nil {
		t.Fatalf("expected %s to be removed", path)
	} else if !os.IsNotExist(err) {
		t.Fatalf("stat %s: %v", path, err)
	}
}

// AssertGlob checks that generation produced a matching file.
func AssertGlob(t *testing.T, pattern string) {
	t.Helper()
	matches, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatalf("glob %s: %v", pattern, err)
	}
	if len(matches) == 0 {
		t.Fatalf("expected at least one file matching %s", pattern)
	}
}
