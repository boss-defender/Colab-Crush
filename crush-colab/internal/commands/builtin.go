package commands

import (
	"embed"
	"io/fs"
	"path"
	"strings"
)

// Built-in slash commands. These are ordinary custom commands shipped in the
// binary: invoking one sends its body to the model, exactly like a command in
// ~/.config/crush/commands. They are not skills, so they do not enter the
// system prompt or its skill catalog; a user command with the same name wins.
//
//go:embed builtin/*.md
var builtinCommandsFS embed.FS

// BuiltinCommands returns the default command set, sorted by file name.
func BuiltinCommands() []CustomCommand {
	entries, err := fs.ReadDir(builtinCommandsFS, "builtin")
	if err != nil {
		return nil
	}
	commands := make([]CustomCommand, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		content, err := builtinCommandsFS.ReadFile(path.Join("builtin", entry.Name()))
		if err != nil {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ".md")
		id := userCommandPrefix + name
		commands = append(commands, CustomCommand{
			ID:      id,
			Name:    name,
			Content: string(content),
		})
	}
	return commands
}
