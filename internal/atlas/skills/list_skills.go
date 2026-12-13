package skills

import (
	"fmt"
	"os"

	"goforj.dev/command"
)

// ListSkillsCmd lists Atlas skills.
type ListSkillsCmd struct{}

// Signature defines the command metadata for ListSkillsCmd.
func (c *ListSkillsCmd) Signature(spec *command.Command) {
	spec.Define("atlas:list-skills", "List Atlas skills")
}

// Run prints built-in Atlas skill names.
func (*ListSkillsCmd) Run() error {
	fmt.Fprintln(os.Stdout, "Built-in skills:")
	for _, name := range Names() {
		fmt.Fprintf(os.Stdout, "  %s\n", name)
	}

	projectSkills, err := ProjectSkills(".")
	if err != nil {
		return err
	}
	if len(projectSkills) == 0 {
		return nil
	}
	fmt.Fprintln(os.Stdout)
	fmt.Fprintln(os.Stdout, "Project skills:")
	for _, skill := range projectSkills {
		fmt.Fprintf(os.Stdout, "  %s  %s\n", skill.Name, skill.Path)
	}
	return nil
}
