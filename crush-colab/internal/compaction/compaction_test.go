package compaction

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/stretchr/testify/require"
)

func textMsg(id string, role message.MessageRole, text string) message.Message {
	return message.Message{ID: id, Role: role, Parts: []message.ContentPart{message.TextContent{Text: text}}}
}

func bigText(n int) string { return strings.Repeat("x", n*charsPerToken) }

func TestReserveHonorsThresholdPercent(t *testing.T) {
	t.Parallel()

	// 85% of 100k leaves 15k free.
	require.Equal(t, int64(15_000), Reserve(100_000, 0, 85))
	// A configured percent is exact, even on a small window.
	require.Equal(t, int64(3_000), Reserve(20_000, 0, 85))
	// 0 keeps the built-in reserve: 20% of a small window.
	require.Equal(t, int64(20_000), Reserve(100_000, 0, 0))
}

func TestReserveGrowsForPendingCompletion(t *testing.T) {
	t.Parallel()

	// The next request asks for 20k output; the reserve must cover it even
	// though 15% is only 15k.
	require.Equal(t, int64(20_000), Reserve(100_000, 20_000, 85))
	// The completion share is capped at 25% of the window.
	require.Equal(t, int64(25_000), Reserve(100_000, 200_000, 85))
}

func TestShouldCompact(t *testing.T) {
	t.Parallel()

	require.False(t, ShouldCompact(50_000, 100_000, 0, 85))
	require.True(t, ShouldCompact(86_000, 100_000, 0, 85))
	require.True(t, ShouldCompact(80_000, 100_000, 20_000, 85))
	// Unknown window never compacts, so a custom/local model is not
	// summarized on its first turn.
	require.False(t, ShouldCompact(50_000, 0, 0, 85))
}

func TestCheckpointOutputBudget(t *testing.T) {
	t.Parallel()

	tokens, tight := CheckpointOutputBudget(200_000, 10_000, 4_096)
	require.Equal(t, int64(4_096), tokens)
	require.False(t, tight)

	tokens, tight = CheckpointOutputBudget(200_000, 10_000, 64_000)
	require.Equal(t, int64(MaxCheckpointTokens), tokens)
	require.False(t, tight)

	tokens, _ = CheckpointOutputBudget(200_000, 10_000, 0)
	require.Equal(t, int64(MaxCheckpointTokens), tokens)

	tokens, tight = CheckpointOutputBudget(200_000, 196_000, 0)
	require.Equal(t, int64(4_000), tokens)
	require.False(t, tight)

	tokens, tight = CheckpointOutputBudget(200_000, 199_900, 0)
	require.Equal(t, int64(MinCheckpointTokens), tokens)
	require.True(t, tight)

	tokens, tight = CheckpointOutputBudget(0, 0, 0)
	require.Equal(t, int64(MaxCheckpointTokens), tokens)
	require.False(t, tight)
}

func TestTailBudget(t *testing.T) {
	t.Parallel()

	require.Equal(t, int64(9_600), TailBudget(64_000, 0))
	// A tiny window cannot keep the 4k floor: it is capped at half the window.
	require.Equal(t, int64(4_000), TailBudget(8_000, 0))
	require.Equal(t, int64(1_024), TailBudget(2_000, 0))
	// A configured tail is capped at a quarter of the window.
	require.Equal(t, int64(16_000), TailBudget(64_000, 100_000))
	require.Equal(t, int64(4_000), TailBudget(8_000, 100_000))
}

func TestPlanKeepsRecentTurns(t *testing.T) {
	t.Parallel()

	// Ten user turns of 1k tokens each, then a recent tail of two turns.
	var msgs []message.Message
	for i := 0; i < 10; i++ {
		msgs = append(msgs, textMsg(fmt.Sprintf("u%d", i), message.User, bigText(1_000)))
		msgs = append(msgs, textMsg(fmt.Sprintf("a%d", i), message.Assistant, bigText(1_000)))
	}

	cut := Plan(msgs, Policy{KeepRecentTokens: 2_500, MinTailTurns: 2})
	require.True(t, cut.Found)
	require.Equal(t, message.User, msgs[cut.Index].Role)
	require.Equal(t, "u8", cut.MessageID)
	require.LessOrEqual(t, cut.KeptTokens, int64(5_000))
}

func TestPlanNeverSplitsToolCallFromResult(t *testing.T) {
	t.Parallel()

	msgs := []message.Message{
		textMsg("u0", message.User, bigText(1_000)),
		{ID: "a0", Role: message.Assistant, Parts: []message.ContentPart{
			message.ToolCall{ID: "call-1", Name: "bash", Input: bigText(1_000)},
		}},
		{ID: "t0", Role: message.Tool, Parts: []message.ContentPart{
			message.ToolResult{ToolCallID: "call-1", Name: "bash", Content: bigText(1_000)},
		}},
		textMsg("u1", message.User, bigText(100)),
	}

	// An aggressive budget would want to cut inside the tool exchange; the
	// only legal cut is at the second user turn, so the call and its result
	// stay together.
	cut := Plan(msgs, Policy{KeepRecentTokens: 1, MinTailTurns: 0})
	require.True(t, cut.Found)
	require.Equal(t, "u1", cut.MessageID)
}

// A single long agentic turn has one user message at the front and hundreds
// of steps after it. Plan must still keep the recent steps verbatim rather
// than summarizing the whole turn.
func TestPlanKeepsRecentStepsInsideOneTurn(t *testing.T) {
	t.Parallel()

	msgs := []message.Message{textMsg("u0", message.User, "do the whole task")}
	for i := 0; i < 20; i++ {
		id := fmt.Sprintf("c%d", i)
		msgs = append(msgs, message.Message{ID: "a" + id, Role: message.Assistant, Parts: []message.ContentPart{
			message.ToolCall{ID: id, Name: "bash", Input: bigText(1_000)},
		}})
		msgs = append(msgs, message.Message{ID: "t" + id, Role: message.Tool, Parts: []message.ContentPart{
			message.ToolResult{ToolCallID: id, Name: "bash", Content: bigText(1_000)},
		}})
	}

	cut := Plan(msgs, Policy{KeepRecentTokens: 3_000, MinTailTurns: 2})
	require.True(t, cut.Found)
	require.Greater(t, cut.Index, 0, "a single-turn session still gets a tail")
	require.LessOrEqual(t, cut.KeptTokens, int64(6_000))
	require.True(t, cut.SplitTurn)
	// The cut starts at a step boundary, so every call before it has its
	// result on the same side.
	require.NotEqual(t, message.Tool, msgs[cut.Index].Role)
}

func TestPlanNothingToDoWhenTranscriptFits(t *testing.T) {
	t.Parallel()

	msgs := []message.Message{
		textMsg("u0", message.User, "small"),
		textMsg("a0", message.Assistant, "small"),
	}
	cut := Plan(msgs, Policy{KeepRecentTokens: 20_000})
	require.False(t, cut.Found)
}

func TestCheckpointFooterRoundTripsTheCut(t *testing.T) {
	t.Parallel()

	rendered := "the summary\n\n" + Info{
		ReplacedMessages: 12,
		ReplacedTokens:   34_000,
		KeptMessages:     5,
		KeptTokens:       9_000,
		CutMessageID:     "msg-cut-1",
		TranscriptPath:   "/tmp/x.txt",
	}.Render()

	info, ok := ParseInfo(rendered)
	require.True(t, ok)
	require.Equal(t, "msg-cut-1", info.CutMessageID)
	require.Equal(t, 5, info.KeptMessages)
	require.Equal(t, int64(9_000), info.KeptTokens)

	// A later compaction merges the prose, not the bookkeeping.
	require.Equal(t, "the summary", Body(rendered))
}

func TestEstimateCountsToolOutput(t *testing.T) {
	t.Parallel()

	msg := message.Message{ID: "t", Role: message.Tool, Parts: []message.ContentPart{
		message.ToolResult{ToolCallID: "c", Name: "read", Content: bigText(100)},
	}}
	require.GreaterOrEqual(t, Estimate(msg), int64(100))
	require.Equal(t, Estimate(msg), EstimateAll([]message.Message{msg}))
}

func TestPruneReplacesStaleOutputAndKeepsPointer(t *testing.T) {
	t.Parallel()

	msgs := []message.Message{
		textMsg("u0", message.User, "start"),
		{ID: "t0", Role: message.Tool, Parts: []message.ContentPart{
			message.ToolResult{ToolCallID: "c1", Name: "bash", Content: bigText(50_000) + "\nfull output: /tmp/opencode/spill.txt"},
		}},
		textMsg("u1", message.User, "next"),
	}

	policy := DefaultPrunePolicy
	policy.ProtectTokens = 1_000
	policy.MinimumReclaim = 1_000
	policy.ProtectTurns = 1
	policy.StartTokens = 0

	view, reclaimed := Prune(msgs, policy)
	require.Greater(t, reclaimed, int64(1_000))
	got := view[1].Parts[0].(message.ToolResult)
	require.Contains(t, got.Content, prunePrefix)
	require.Contains(t, got.Content, "full output: /tmp/opencode/spill.txt")
	// The original is untouched: pruning is a view decision.
	require.NotContains(t, msgs[1].Parts[0].(message.ToolResult).Content, prunePrefix)
}

func TestPruneSkipsUntilStartTokens(t *testing.T) {
	t.Parallel()

	msgs := []message.Message{
		{ID: "t0", Role: message.Tool, Parts: []message.ContentPart{
			message.ToolResult{ToolCallID: "c1", Name: "bash", Content: bigText(50_000)},
		}},
		textMsg("u1", message.User, "next"),
	}
	policy := DefaultPrunePolicy
	policy.ProtectTokens = 0
	policy.MinimumReclaim = 1
	policy.ProtectTurns = 0
	policy.StartTokens = 1_000_000
	_, reclaimed := Prune(msgs, policy)
	require.Zero(t, reclaimed)
}
