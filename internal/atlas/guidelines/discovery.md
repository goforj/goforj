## GoForj Projects

Before editing a repository, check the target directory and its ancestors for
`.goforj.yml`, even if you started elsewhere. If you find it, use the nearest
matching directory as the Project root.

- Before editing, read the Project's `AGENTS.md` if present and your agent's
  instructions in `CLAUDE.md`, `GEMINI.md` or `.github/copilot-instructions.md`.
- Read relevant skills in `.agents/skills/`, `.claude/skills/` or `.gemini/skills/`
  and applicable Copilot instructions in `.github/instructions/`.
- Check `.goforj.yml` and `go.mod`. Follow the Project's conventions for generators,
  schema definitions, commands and dependency injection.
- Run framework commands from the Project root.
- Use Atlas MCP only when it serves this Project. If the session started elsewhere,
  use the goforj-router project-tools and project-call tools with the absolute
  target directory as project_root on each call. Use application-info to check
  the CLI and Project module versions.
  If Atlas is unavailable, use local guidance, source and command help.
