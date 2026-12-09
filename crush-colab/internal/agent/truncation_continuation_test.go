package agent

import (
	"context"
	"sync"
	"testing"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/stretchr/testify/require"
)

// sequenceFinishModel returns one text and finish reason per call, so a test
// can model a truncated first response and a clean second one.
type sequenceFinishModel struct {
	finishStreamModel

	mu      sync.Mutex
	calls   int
	texts   []string
	reasons []fantasy.FinishReason
}

func (m *sequenceFinishModel) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	m.mu.Lock()
	i := m.calls
	m.calls++
	m.mu.Unlock()
	text := m.texts[min(i, len(m.texts)-1)]
	reason := m.reasons[min(i, len(m.reasons)-1)]
	return func(yield func(fantasy.StreamPart) bool) {
		if !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeTextStart, ID: "1"}) {
			return
		}
		if !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeTextDelta, ID: "1", Delta: text}) {
			return
		}
		if !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeTextEnd, ID: "1"}) {
			return
		}
		yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeFinish, FinishReason: reason})
	}, nil
}

func TestTruncationContinuesWithAHiddenNudge(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	large := &sequenceFinishModel{
		texts:   []string{"partial answer", "the rest of the answer"},
		reasons: []fantasy.FinishReason{fantasy.FinishReasonLength, fantasy.FinishReasonStop},
	}
	small := &finishStreamModel{text: "title"}
	sa := testSessionAgent(env, large, small, "system")

	sess, err := env.sessions.Create(t.Context(), "session")
	require.NoError(t, err)
	_, err = sa.Run(t.Context(), SessionAgentCall{SessionID: sess.ID, Prompt: "write the whole thing"})
	require.NoError(t, err)

	require.Equal(t, 2, large.calls, "a truncated reply is continued exactly once here")

	msgs, err := env.messages.List(t.Context(), sess.ID)
	require.NoError(t, err)
	var userTexts []string
	var continuations int
	for _, msg := range msgs {
		if msg.Role == message.User {
			userTexts = append(userTexts, msg.Content().Text)
		}
		if msg.Role == message.Assistant && msg.FinishReason() == message.FinishReasonMaxTokens {
			continuations++
			require.Contains(t, msg.FinishPart().Message, "continued")
		}
	}
	require.Len(t, userTexts, 2)
	require.Contains(t, userTexts[0], "write the whole thing")
	require.Contains(t, userTexts[1], "Continue exactly where you stopped")
	require.Equal(t, 1, continuations)
}

func TestTruncationContinuationIsBounded(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	large := &sequenceFinishModel{
		texts:   []string{"partial"},
		reasons: []fantasy.FinishReason{fantasy.FinishReasonLength},
	}
	small := &finishStreamModel{text: "title"}
	sa := testSessionAgent(env, large, small, "system")

	sess, err := env.sessions.Create(t.Context(), "session")
	require.NoError(t, err)
	_, err = sa.Run(t.Context(), SessionAgentCall{SessionID: sess.ID, Prompt: "loop forever"})
	require.NoError(t, err)

	// The first request plus the bounded number of continuations, and no
	// more.
	require.Equal(t, maxTruncationContinuations+1, large.calls)
}
