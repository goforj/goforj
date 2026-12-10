package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goforj/goforj/internal/testkit"
)

func TestListSkillsIncludesMakeCommands(t *testing.T) {
	if _, ok := ByName("goforj-make-commands"); !ok {
		t.Fatal("expected built-in make command skill")
	}
}

func TestMakeSkillCmdCreatesProjectSkill(t *testing.T) {
	t.Chdir(t.TempDir())

	cmd := &MakeSkillCmd{Name: "checkout-rules"}
	if err := cmd.Run(); err != nil {
		t.Fatalf("run make skill: %v", err)
	}

	content, err := os.ReadFile(filepath.Join(".ai", "skills", "checkout-rules", "SKILL.md"))
	if err != nil || !strings.Contains(string(content), "Checkout Rules") {
		t.Fatalf("scaffolded skill = %q, error = %v", content, err)
	}
}

func TestListSkillsCmdIncludesProjectSkills(t *testing.T) {
	t.Chdir(t.TempDir())
	if _, err := ScaffoldProjectSkill(".", "checkout-rules"); err != nil {
		t.Fatal(err)
	}

	got := testkit.CaptureStdout(t, func() {
		cmd := &ListSkillsCmd{}
		if err := cmd.Run(); err != nil {
			t.Fatalf("run list skills: %v", err)
		}
	})
	if !strings.Contains(got, "Built-in skills:") || !strings.Contains(got, "Project skills:") || !strings.Contains(got, "checkout-rules") {
		t.Fatalf("unexpected list skills output:\n%s", got)
	}
}
