package targets

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestConfigLockProcess provides a subprocess that can die without running deferred cleanup.
func TestConfigLockProcess(t *testing.T) {
	mode := os.Getenv("FORJ_TARGET_LOCK_TEST")
	if mode == "" {
		return
	}
	if mode == "hold" {
		unlock, err := lockConfig()
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		fmt.Println("ready")
		if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
			t.Fatal(err)
		}
		return
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println("ready")
	if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Save(os.Getenv("FORJ_TARGET_LOCK_NAME"), Target{Host: os.Getenv("FORJ_TARGET_LOCK_HOST")}); err != nil {
		t.Fatal(err)
	}
}

// startConfigWriter waits until the subprocess holds a lock or has loaded its initial snapshot.
func startConfigWriter(t *testing.T, mode, name, host string) (*exec.Cmd, io.WriteCloser, *bytes.Buffer) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestConfigLockProcess$")
	cmd.Env = append(os.Environ(), "FORJ_TARGET_LOCK_TEST="+mode, "FORJ_TARGET_LOCK_NAME="+name, "FORJ_TARGET_LOCK_HOST="+host,
		"FORJ_CONFIG_DIR="+filepath.Join(t.TempDir(), "private-selection"))
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := new(bytes.Buffer)
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stdin.Close()
		cmd.Process.Kill()
		cmd.Wait()
	})
	reader := bufio.NewReader(stdout)
	if line, err := reader.ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("writer did not become ready: %q, %v", line, err)
	}
	// Drain test runner output so a full pipe cannot block process termination.
	go io.Copy(io.Discard, reader)
	return cmd, stdin, stderr
}

// TestSaveAfterWriterCrash proves a dead writer cannot strand the checkout or leave a root lock file.
func TestSaveAfterWriterCrash(t *testing.T) {
	root := setupProject(t)
	cmd, _, _ := startConfigWriter(t, "hold", "", "")
	writer, stdin, output := startConfigWriter(t, "save", "prod", "one")
	if _, err := io.WriteString(stdin, "save\n"); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- writer.Wait() }()
	select {
	case err := <-finished:
		t.Fatalf("writer bypassed the live process lock: %v, %s", err, output)
	case <-time.After(100 * time.Millisecond):
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("killed writer exited successfully")
	}
	if err := <-finished; err != nil {
		t.Fatalf("could not reacquire crashed writer's lock: %v, %s", err, output)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "_data" && entry.Name() != "deploy.yaml" {
			t.Errorf("unexpected checkout artifact: %s", entry.Name())
		}
	}
	if _, err := os.Stat(filepath.Join("_data", "forj", "deploy-targets.lock")); err != nil {
		t.Fatalf("stable lock identity was removed: %v", err)
	}
}

// TestSaveConcurrentProcesses preserves independent additions and refuses conflicting stale destinations.
func TestSaveConcurrentProcesses(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		t.Run(fmt.Sprintf("conflict=%t", conflict), func(t *testing.T) {
			setupProject(t)
			unlock, err := lockConfig()
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if unlock != nil {
					unlock()
				}
			}()
			name := "stage"
			if conflict {
				name = "prod"
			}
			first, firstInput, firstOutput := startConfigWriter(t, "save", "prod", "one")
			second, secondInput, secondOutput := startConfigWriter(t, "save", name, "two")
			for _, stdin := range []io.WriteCloser{firstInput, secondInput} {
				if _, err := io.WriteString(stdin, "save\n"); err != nil {
					t.Fatal(err)
				}
			}
			writeConfig(t, "targets: {existing: {host: original}}\n")
			unlock()
			unlock = nil
			firstErr, secondErr := first.Wait(), second.Wait()
			if conflict {
				if (firstErr == nil) == (secondErr == nil) {
					t.Fatalf("expected exactly one conflicting writer to fail: %v, %v; %s; %s", firstErr, secondErr, firstOutput, secondOutput)
				}
			} else if firstErr != nil || secondErr != nil {
				t.Fatalf("independent writers failed: %v, %v; %s; %s", firstErr, secondErr, firstOutput, secondOutput)
			}
			cfg, err := Load()
			want := 3
			if conflict {
				want = 2
			}
			if err != nil || len(cfg.Targets) != want || cfg.Targets["existing"].Host != "original" {
				t.Fatalf("writer lost current configuration: %+v, %v", cfg, err)
			}
		})
	}
}
