package model

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/charmbracelet/crush/internal/commands"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/crush/internal/ui/util"
)

// /btw: a quick side question answered with the session's context, without
// tools and without changing the conversation. The answer lives in its own
// dialog, never in the transcript.

// sideAnswerMsg carries the result of a side question back to the UI.
type sideAnswerMsg struct {
	question string
	answer   string
	err      error
}

// sideQuestionTimeout bounds one side question. A T4 with a large model can
// take a while, but five minutes means the request is dead.
const sideQuestionTimeout = 5 * time.Minute

// openSideQuestionDialog asks what to ask.
func (m *UI) openSideQuestionDialog() tea.Cmd {
	m.dialog.CloseDialog(dialog.CommandsID)
	if m.currentSessionID() == "" {
		return util.ReportWarn("Open a session first.")
	}
	args := []commands.Argument{{
		ID:          "question",
		Title:       "Question",
		Description: "Ask about this session; the answer is not added to it",
		Required:    true,
	}}
	argsDialog := dialog.NewArguments(
		m.com,
		"Side Question (/btw)",
		"Answered with this session's context, without tools and without changing it.",
		args,
		dialog.ActionSideQuestion{},
	)
	m.dialog.OpenDialog(argsDialog)
	return nil
}

// askSideQuestion opens the answer dialog in its loading state and starts
// the request. The dialog appears at once because a Colab answer can take a
// minute, and silence would look like a hang.
func (m *UI) askSideQuestion(question string) tea.Cmd {
	sessionID := m.currentSessionID()
	if sessionID == "" {
		return util.ReportWarn("Open a session first.")
	}
	m.sideAnswerDismissed = false
	answerDialog := dialog.NewSideAnswer(m.com, question, "")
	m.dialog.OpenDialog(answerDialog)

	return tea.Batch(answerDialog.StartLoading(), func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), sideQuestionTimeout)
		defer cancel()
		text, err := m.com.Workspace.AgentSideQuestion(ctx, sessionID, question)
		return sideAnswerMsg{question: question, answer: text, err: err}
	})
}

// oneLine flattens an answer to a short single line for a notification.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if runes := []rune(s); len(runes) > 120 {
		return string(runes[:117]) + "…"
	}
	return s
}
