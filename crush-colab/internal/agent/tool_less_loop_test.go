package agent

import (
	"context"
	"sync"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/stretchr/testify/require"
)

// toolCallOnlyModel answers every request with a tool call, including the
// requests that offer no tools at all (the title, summary and side-question
// calls). Small and heavily quantised models served from a Colab tunnel do
// occasionally do this.
//
// It counts the requests and records the largest message list it was sent, so
// a loop that re-asks the model forever -- growing the request by two messages
// per step -- is caught instead of hanging the test.
type toolCallOnlyModel struct {
	finishStreamModel
	usage fantasy.Usage

	mu       sync.Mutex
	requests int
	maxMsgs  int
}

func (m *toolCallOnlyModel) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	m.mu.Lock()
	m.requests++
	if n := len(call.Prompt); n > m.maxMsgs {
		m.maxMsgs = n
	}
	usage := m.usage
	m.mu.Unlock()

	return func(yield func(fantasy.StreamPart) bool) {
		if !yield(fantasy.StreamPart{
			Type:          fantasy.StreamPartTypeToolCall,
			ID:            "loop-call",
			ToolCallName:  "probe",
			ToolCallInput: "{}",
		}) {
			return
		}
		yield(fantasy.StreamPart{
			Type:         fantasy.StreamPartTypeFinish,
			FinishReason: fantasy.FinishReasonToolCalls,
			Usage:        usage,
		})
	}, nil
}

func (m *toolCallOnlyModel) stats() (requests, maxMsgs int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.requests, m.maxMsgs
}

func TestStopOnToolCalls(t *testing.T) {
	t.Parallel()

	text := fantasy.StepResult{Response: fantasy.Response{
		Content: fantasy.ResponseContent{fantasy.TextContent{Text: "a summary"}},
	}}
	call := fantasy.StepResult{Response: fantasy.Response{
		Content: fantasy.ResponseContent{fantasy.ToolCallContent{
			ToolCallID: "1", ToolName: "bash", Input: "{}",
		}},
	}}

	require.False(t, stopOnToolCalls(nil), "no steps must not stop")
	require.False(t, stopOnToolCalls([]fantasy.StepResult{text}), "a text answer must not stop")
	require.True(t, stopOnToolCalls([]fantasy.StepResult{call}), "a tool call must stop")
	require.True(t, stopOnToolCalls([]fantasy.StepResult{text, call}),
		"only the newest step decides")
	require.False(t, stopOnToolCalls([]fantasy.StepResult{call, text}),
		"a later text step is not a stop")
}

// TestToolCallOnlyModelDoesNotLoopForever is the regression test for the
// unbounded loop that a tool-less agent falls into when the model answers it
// with a tool call. Before the fix, `Run` never returned: fantasy kept feeding
// a "tool not found" result back to the model, appending two messages per
// step, so a single summary request grew past ten thousand messages.
func TestToolCallOnlyModelDoesNotLoopForever(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	// The reported usage pushes the session past the auto-compaction
	// threshold immediately, so the summary path runs within the turn.
	large := &toolCallOnlyModel{usage: fantasy.Usage{InputTokens: 190_000, OutputTokens: 1}}
	small := &toolCallOnlyModel{}
	probe := fantasy.NewAgentTool("probe", "Return a test result.",
		func(_ context.Context, _ struct{}, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
			return fantasy.NewTextResponse("ok"), nil
		})
	agent := testSessionAgent(env, large, small, "system", probe)

	sess, err := env.sessions.Create(t.Context(), "session")
	require.NoError(t, err)

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = agent.Run(t.Context(), SessionAgentCall{SessionID: sess.ID, Prompt: "Do the thing."})
	}()

	select {
	case <-done:
	case <-time.After(60 * time.Second):
		requests, maxMsgs := large.stats()
		t.Fatalf("Run never returned: the tool-less loop is unbounded "+
			"(requests=%d, largest request=%d messages)", requests, maxMsgs)
	}

	requests, maxMsgs := large.stats()
	// The bound is generous: the turn is allowed to run its main steps,
	// compact several times and end. What it must not do is grow a single
	// request without limit, which is what the missing stop condition caused.
	require.LessOrEqual(t, requests, 200, "the turn issued too many requests")
	require.LessOrEqual(t, maxMsgs, 60,
		"a single request grew without bound; the tool-less agent did not stop")

	msgs, err := env.messages.List(t.Context(), sess.ID)
	require.NoError(t, err)
	require.NotEmpty(t, msgs, "the turn must still leave a record")
}
