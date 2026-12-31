package targets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestReplacedCheckout exercises the same directory name after moving a Git clone or standalone binding aside.
func TestReplacedCheckout(t *testing.T) {
	for _, kind := range []string{"standalone", "clone", "worktree"} {
		t.Run(kind, func(t *testing.T) {
			parent := setupProject(t)
			project := filepath.Join(parent, "shop")
			create := func() {
				t.Helper()
				if err := os.Mkdir(project, 0700); err != nil {
					t.Fatal(err)
				}
				switch kind {
				case "clone":
					if err := os.Mkdir(filepath.Join(project, ".git"), 0700); err != nil {
						t.Fatal(err)
					}
				case "worktree":
					if err := os.WriteFile(filepath.Join(project, ".git"), []byte("gitdir: ../.git/worktrees/shop\n"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			create()
			t.Chdir(project)
			choice := Selection{Name: "production", Project: "shop-production", Context: "main", Daemon: "server"}
			if err := Select(choice); err != nil {
				t.Fatal(err)
			}
			writeConfig(t, "targets:\n  production:\n    context: main\n")
			if kind == "clone" {
				if err := os.WriteFile(".git/HEAD", []byte("ref: refs/heads/main\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := Active(); err != nil || got != choice {
				t.Fatalf("ordinary checkout edit: %+v, %v", got, err)
			}
			// A second t.Chdir would keep shop open for cleanup and prevent its rename on Windows.
			if err := os.Chdir(parent); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(project, filepath.Join(parent, "old")); err != nil {
				t.Fatal(err)
			}
			create()
			t.Chdir(project)
			if got, err := Active(); err != nil || got != (Selection{}) {
				t.Fatalf("new checkout inherited production: %+v, %v", got, err)
			}
			if err := Select(choice); err != nil {
				t.Fatal(err)
			}
			if got, err := Active(); err != nil || got != choice {
				t.Fatalf("explicit reselection: %+v, %v", got, err)
			}
		})
	}
}

// TestReplacedGitDirectory covers cloning into an existing empty directory.
func TestReplacedGitDirectory(t *testing.T) {
	setupProject(t)
	if err := os.Mkdir(".git", 0700); err != nil {
		t.Fatal(err)
	}
	if err := Select(Selection{Name: "production", Project: "shop-production", Context: "main", Daemon: "server"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(".git", "original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(".git", 0700); err != nil {
		t.Fatal(err)
	}
	if got, err := Active(); err != nil || got != (Selection{}) {
		t.Fatalf("replacement Git checkout inherited a selection: %+v, %v", got, err)
	}
}

// TestUnverifiedCheckoutRequiresSelection prevents an old or corrupted record from choosing a destination.
func TestUnverifiedCheckoutRequiresSelection(t *testing.T) {
	setupProject(t)
	if err := Select(Selection{Name: "prod", Project: "shop-prod", Context: "main", Daemon: "server"}); err != nil {
		t.Fatal(err)
	}
	path, err := selectionPath()
	if err != nil {
		t.Fatal(err)
	}
	for _, extra := range []string{"", "checkout: invalid\n", "checkout: " + strings.Repeat("z", 64) + "\n"} {
		if err := os.WriteFile(path, []byte("name: prod\nproject: shop-prod\ncontext: main\ndaemon: server\n"+extra), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := Active(); err == nil || !strings.Contains(err.Error(), "forj use prod") || got != (Selection{}) {
			t.Fatalf("unverified selection: %+v, %v", got, err)
		}
	}
	if err := Select(Selection{}); err != nil {
		t.Fatal(err)
	}
}
