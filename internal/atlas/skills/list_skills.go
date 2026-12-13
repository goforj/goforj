package skills

import (
	"fmt"
	"os"

	"goforj.dev/command"
)

// ListSkillsCmd lists Atlas skills.
type ListSkillsCmd struct{}

// Define declares the command metadata for ListSkillsCmd.
func (c *ListSkillsCmd) Define(cmd *command.Command) {
	cmd.Name("atlas:list-skills")
	cmd.Summary("List Atlas skills")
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
