package deploy

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestDeploymentHostLock exercises independent clients targeting the same SSH daemon.
func TestDeploymentHostLock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Docker fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	const docker = `#!/bin/sh
[ "$1 $2 $3" = "--host ssh://test volume" ] || exit 10
[ "$4" != "$FAIL" ] || exit 11
case "$4" in
create) if [ ! -e "$7" ]; then echo "${6#*=}" > "$7"; fi ;;
inspect)
  if [ "$FAIL" = interrupted ] && [ ! -e "$7.seen" ]; then
    : > "$7.seen"
    exit 11
  fi
  read -r owner < "$7"; echo "$owner" ;;
rm) /bin/rm "$5" ;;
*) exit 12 ;;
esac`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	args := []string{"--host", "ssh://test"}
	t.Run("interrupted inspection", func(t *testing.T) {
		t.Setenv("FAIL", "interrupted")
		for _, project := range []string{"new", "busy"} {
			name := "forj-deploy-lock-" + project
			if project == "busy" {
				if err := os.WriteFile(name, []byte("another-client\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := lockDeploymentHost(t.Context(), args, project); err == nil || !strings.Contains(err.Error(), "inspect") {
				t.Fatalf("accepted an unverified lock: %v", err)
			}
			body, err := os.ReadFile(name)
			if project == "new" && !os.IsNotExist(err) {
				t.Fatalf("leaked our own lock: %v", err)
			}
			if project == "busy" && (err != nil || string(body) != "another-client\n") {
				t.Fatalf("disturbed the existing owner: %v", err)
			}
		}
	})
	for _, fail := range []string{"create", "inspect", "rm", "changed", "cancel"} {
		t.Run(fail, func(t *testing.T) {
			t.Setenv("FAIL", fail)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			unlock, err := lockDeploymentHost(ctx, args, fail)
			if fail == "create" || fail == "inspect" {
				if err == nil || !strings.Contains(err.Error(), fail) {
					t.Fatalf("expected %s error, got %v", fail, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := lockDeploymentHost(ctx, args, fail); err == nil || !strings.Contains(err.Error(), "held") {
				t.Fatalf("second client: %v", err)
			}
			path := "forj-deploy-lock-" + fail
			if fail == "changed" {
				if err := os.WriteFile(path, []byte("different\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cancel()
			err = unlock()
			_, statErr := os.Stat(path)
			if fail == "cancel" {
				if err != nil || !os.IsNotExist(statErr) {
					t.Fatalf("cleanup after cancellation: %v, %v", err, statErr)
				}
			} else if err == nil || statErr != nil {
				t.Fatalf("expected retained volume: %v, %v", err, statErr)
			}
		})
	}
}
