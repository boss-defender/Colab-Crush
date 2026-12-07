package commands

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBuiltinCommands(t *testing.T) {
	t.Parallel()

	cmds := BuiltinCommands()
	require.NotEmpty(t, cmds)

	seen := map[string]bool{}
	for _, cmd := range cmds {
		require.NotEmpty(t, cmd.ID)
		require.NotEmpty(t, cmd.Content)
		require.False(t, seen[cmd.ID], "duplicate builtin command %q", cmd.ID)
		seen[cmd.ID] = true
	}

	for _, want := range []string{"user:commit", "user:review", "user:test", "user:worktree", "user:verify"} {
		require.True(t, seen[want], "missing builtin command %q", want)
	}
}

func TestMergeBuiltinCommandsUserWins(t *testing.T) {
	t.Parallel()

	user := CustomCommand{ID: "user:commit", Name: "user:commit", Content: "my own commit command"}
	merged := mergeBuiltinCommands([]CustomCommand{user})

	var found *CustomCommand
	for i := range merged {
		if merged[i].ID == "user:commit" {
			found = &merged[i]
			break
		}
	}
	require.NotNil(t, found)
	require.Equal(t, "my own commit command", found.Content)
}
