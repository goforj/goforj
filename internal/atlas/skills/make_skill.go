package skills

import (
	"fmt"
	"os"

	"goforj.dev/command"
)

// MakeSkillCmd creates a project-owned Atlas skill.
type MakeSkillCmd struct {
	Name string
}

// Define declares the command metadata for MakeSkillCmd.
func (c *MakeSkillCmd) Define(cmd *command.Command) {
	cmd.Name("atlas:make-skill")
	cmd.Summary("Create a project-owned Atlas skill")
	cmd.Arg(&c.Name).Help("Skill name in lowercase kebab-case, such as checkout-rules")
}

// Run creates a project-owned Atlas skill template.
func (c *MakeSkillCmd) Run() error {
	path, err := ScaffoldProjectSkill(".", c.Name)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Created Atlas project skill: %s\n", path)
	return nil
}
