package testkit

import (
	"os"
	"path/filepath"
	"testing"
)

// CaptureStdout records synchronous command output for CLI assertions.
func CaptureStdout(t *testing.T, run func()) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdout")
	output, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stdout
	os.Stdout = output
	defer func() {
		os.Stdout = previous
		output.Close()
	}()
	run()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}
