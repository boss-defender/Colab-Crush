package model

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/charmbracelet/crush/internal/question"
	"github.com/charmbracelet/crush/internal/ui/attachments"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/stretchr/testify/require"
)

// TestPrintableKeyRefocusesEditor pins the fix for the stuck-input state: while
// the chat had focus a printable key was dropped, so the session looked alive
// but the user could not type or even open the command palette with "/".
func TestPrintableKeyRefocusesEditor(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	u.com.Workspace = &testWorkspace{}
	u.attachments = attachments.New(nil, attachments.Keymap{})
	u.focus = uiFocusMain

	key := tea.KeyPressMsg{Code: 'x', Text: "x"}
	u.handleKeyPressMsg(key)
	require.Equal(t, uiFocusEditor, u.focus, "typing must move focus back to the editor")

	// Bubble Tea would redeliver the key now that focus changed; do the same
	// by hand and verify it lands in the textarea.
	u.handleKeyPressMsg(key)
	require.Contains(t, u.textarea.Value(), "x")
}

// TestSlashRefocusesEditor verifies the command key is not swallowed by chat
// focus either; it is a printable key and follows the same path.
func TestSlashRefocusesEditor(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	u.com.Workspace = &testWorkspace{}
	u.focus = uiFocusMain

	u.handleKeyPressMsg(tea.KeyPressMsg{Code: '/', Text: "/"})
	require.Equal(t, uiFocusEditor, u.focus)
}

func TestIsPrintableKeyRejectsChords(t *testing.T) {
	t.Parallel()

	require.True(t, isPrintableKey(tea.KeyPressMsg{Code: 'a', Text: "a"}))
	require.False(t, isPrintableKey(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}))
	require.False(t, isPrintableKey(tea.KeyPressMsg{Code: tea.KeyEnter}))
}

// TestRunCompleteClosesStalePermissionDialog: a permission dialog left open
// when its turn ended captured every key. RunComplete must resolve and close
// it, not only clear the pending turn.
func TestRunCompleteClosesStalePermissionDialog(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	ws := &testWorkspace{cfg: nil}
	u.com.Workspace = ws
	perm := permission.PermissionRequest{ID: "p1", SessionID: "s1", ToolName: "bash"}
	u.dialog.OpenDialog(dialog.NewPermissions(u.com, perm))

	u.clearStaleSessionPrompts("s1")

	require.Nil(t, u.dialog.Dialog(dialog.PermissionsID),
		"the stale permission dialog must close")
	require.Len(t, ws.deniedPermissions, 1)
	require.Equal(t, "p1", ws.deniedPermissions[0].ID)
}

// TestRunCompleteCancelsStaleQuestionForm is the question-tool equivalent: the
// inline form keeps editor focus, so it must be cancelled and removed.
func TestRunCompleteCancelsStaleQuestionForm(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	ws := &testWorkspace{cfg: nil}
	u.com.Workspace = ws
	form := dialog.NewQuestionForm(u.com.Styles, question.Request{
		ID:        "batch-1",
		SessionID: "s1",
		Questions: []question.Question{{ID: "q1", Type: question.TypeFreeText, Text: "Why?"}},
	})
	u.activeInline = form
	u.focus = uiFocusEditor

	u.clearStaleSessionPrompts("s1")

	require.Nil(t, u.activeInline)
	require.Equal(t, []string{"batch-1"}, ws.canceledQuestions)
}

// A completion for a different session must not tear down the prompt the user
// is looking at.
func TestRunCompleteLeavesAnotherSessionsPrompt(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	ws := &testWorkspace{cfg: nil}
	u.com.Workspace = ws
	perm := permission.PermissionRequest{ID: "p1", SessionID: "s1"}
	u.dialog.OpenDialog(dialog.NewPermissions(u.com, perm))

	u.clearStaleSessionPrompts("s2")

	require.NotNil(t, u.dialog.Dialog(dialog.PermissionsID))
	require.Empty(t, ws.deniedPermissions)
}
