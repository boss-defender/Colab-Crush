package agent

import (
	"context"
	"testing"

	"charm.land/fantasy"
	"github.com/stretchr/testify/require"
)

func testAgentTools(t *testing.T) []fantasy.AgentTool {
	t.Helper()
	noop := func(context.Context, struct{}, fantasy.ToolCall) (fantasy.ToolResponse, error) {
		return fantasy.NewTextResponse(""), nil
	}
	return []fantasy.AgentTool{
		fantasy.NewAgentTool(AgentToolName, "delegate", noop),
		fantasy.NewAgentTool(AgentDispatchToolName, "dispatch", noop),
	}
}

func TestOrchestrationGuidanceSingleSlotColab(t *testing.T) {
	t.Parallel()

	guidance := orchestrationGuidance("colab1", testAgentTools(t))
	require.Contains(t, guidance, "one generation slot")
	require.Contains(t, guidance, "Do not fan out")
	require.Contains(t, guidance, "</orchestration>")
}

func TestOrchestrationGuidanceHostedProviderIsUnchanged(t *testing.T) {
	t.Parallel()

	require.Empty(t, orchestrationGuidance("openai", testAgentTools(t)))
}

func TestOrchestrationGuidanceNeedsADelegationTool(t *testing.T) {
	t.Parallel()

	require.Empty(t, orchestrationGuidance("colab1", nil))
}
