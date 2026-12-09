package agent

import (
	"fmt"
	"strings"

	"charm.land/fantasy"

	"github.com/charmbracelet/crush/internal/colab"
)

// orchestrationGuidance describes how much delegation the current provider can
// actually absorb. Crush already runs parallel tool calls concurrently and the
// `agent` tool is a parallel tool, so the missing piece for a small Colab
// server is not a new scheduler: it is telling the model when fanning out is
// worth it and when it only queues.
//
// A hosted provider returns "", leaving the base prompt untouched. A Colab
// tunnel with one llama.cpp slot gets a "do not fan out for inference" note;
// a multi-slot server gets an explicit budget. The result is appended to the
// system prompt for that request only; it is not persisted.
func orchestrationGuidance(providerID string, agentTools []fantasy.AgentTool) string {
	hasAgent := false
	hasDispatch := false
	for _, tool := range agentTools {
		switch tool.Info().Name {
		case AgentToolName:
			hasAgent = true
		case AgentDispatchToolName:
			hasDispatch = true
		}
	}
	if !hasAgent && !hasDispatch {
		return ""
	}

	limits := colab.SubagentConcurrency(providerID)
	if limits <= 0 {
		// A hosted provider has no per-server slot limit we know about. The
		// base coder prompt already covers parallel tool calls and fan-out.
		return ""
	}

	var b strings.Builder
	b.WriteString("\n\n<orchestration>\n")
	if limits == 1 {
		b.WriteString("This model is served by one generation slot. Subagents still give you context isolation, but they cannot generate in parallel: a second one queues behind the first and pays prompt processing twice. Do not fan out several subagents to go faster. Prefer direct tools, or use `agent` for one self-contained investigation whose output would otherwise fill your context. Use `agent_dispatch` only when you have independent work you can continue while it runs.\n")
	} else {
		fmt.Fprintf(&b, "This model is served by %d generation slots. You may run up to %d independent subagents concurrently with parallel `agent` calls (or `agent_dispatch` for background work); beyond that they queue. Fan out only when the scopes are genuinely independent and the answer to one does not change what another should do.\n", limits, limits)
	}
	b.WriteString("Good fan-out: separate files or modules, independent searches, a review running beside an implementation. Bad fan-out: two agents editing overlapping files, a chain where step two needs step one's answer, or many agents on one small server just to look busy.\n")
	b.WriteString("</orchestration>")
	return b.String()
}
