package forj

import (
	"context"
	"os/exec"
	"time"

	"charm.land/bubbletea/v2"
)

// devCommandsLoaded ties help output to the palette request that selected the App.
type devCommandsLoaded struct {
	request  context.Context
	commands []devAppCommandOption
	err      string
}

// resetCommandPalette discards commands and arguments belonging to the previous App.
func (m *devBubbleModel) resetCommandPalette() {
	if m.cancelCommandLoad != nil {
		m.cancelCommandLoad()
	}
	m.commandLoad, m.cancelCommandLoad = nil, nil
	m.commands, m.commandError = nil, ""
	m.commandIndex, m.commandArgs, m.commandJump, m.commandArgsFocus = 0, "", "", false
}

// discoverCommands keeps subprocesses off the startup path and the Bubble Tea event loop.
func (m *devBubbleModel) discoverCommands() tea.Cmd {
	ctx, cancel := context.WithCancel(context.Background())
	m.commandLoad, m.cancelCommandLoad = ctx, cancel
	m.commandError = "Loading commands…"
	binary := activeDevAppBinaryPath()
	return func() tea.Msg {
		commands, err := loadDevAppCommands(ctx, binary)
		return devCommandsLoaded{ctx, commands, err}
	}
}

// loadDevAppCommands reads command metadata only when the user opens the palette.
func loadDevAppCommands(ctx context.Context, binary string) ([]devAppCommandOption, string) {
	output, err := runDevAppHelp(ctx, binary, "--help")
	if err != nil {
		return nil, "app help unavailable"
	}
	commands := parseDevAppHelpCommands(output)
	if len(commands) == 0 {
		return nil, "no app commands detected"
	}
	for i := range commands {
		if ctx.Err() != nil {
			return nil, "app help unavailable"
		}
		output, err := runDevAppHelp(ctx, binary, commands[i].Name, "--help")
		commands[i].AcceptsArgs = err == nil && parseDevAppCommandAcceptsArgs(output)
	}
	return commands, ""
}

// runDevAppHelp bounds each probe so a stalled command cannot hold the palette open.
func runDevAppHelp(ctx context.Context, binary string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	output, err := cmd.CombinedOutput()
	return string(output), err
}
