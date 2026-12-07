package agent

import (
	"context"
	"sync"

	"charm.land/fantasy"

	"github.com/charmbracelet/crush/internal/colab"
	"github.com/charmbracelet/crush/internal/config"
)

// Subagent concurrency, sized to what the model's server can actually serve.
//
// Orchestration in crush is automatic: the model decides when a task splits
// into independent pieces, launches several `agent` calls in one message, and
// they run concurrently (the tool runtime allows five at a time). That is the
// right default for a hosted model, where a burst of parallel requests is
// absorbed by somebody else's fleet.
//
// A Colab GPU is not that. llama-server is started with a fixed number of
// slots — one, in every notebook seen so far — so five concurrent subagents do
// not finish five times sooner; they queue, and the ones that wait pay for
// prompt processing twice. The gate below keeps the parallelism the model asks
// for but never lets more requests be in flight than the server has slots.
//
// Providers with no opinion (anything that is not a Colab tunnel) return nil
// from the gate, which means "run as normal" and costs one map lookup.

// subagentGate returns the semaphore for the currently selected provider, or
// nil when the provider has no concurrency limit of its own.
func (c *coordinator) subagentGate() chan struct{} {
	cfg := c.cfg.Config()
	if cfg == nil {
		return nil
	}
	sel, ok := cfg.Models[config.SelectedModelTypeLarge]
	if !ok {
		return nil
	}
	limit := colab.SubagentConcurrency(sel.Provider)
	if limit <= 0 {
		return nil
	}

	c.subagentGatesMu.Lock()
	defer c.subagentGatesMu.Unlock()
	if c.subagentGates == nil {
		c.subagentGates = map[string]chan struct{}{}
	}
	gate, ok := c.subagentGates[sel.Provider]
	if !ok || cap(gate) != limit {
		gate = make(chan struct{}, limit)
		c.subagentGates[sel.Provider] = gate
	}
	return gate
}

// runSubAgentGated runs one subagent request, waiting first for room on the
// model's server. The slot is held for the request itself and released when it
// finishes, whichever path started it — a blocking call, a call that moved to
// the background, or a non-interactive run.
func (c *coordinator) runSubAgentGated(ctx context.Context, params subAgentParams) (fantasy.ToolResponse, error) {
	release, err := c.acquireSubagentSlot(ctx)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	defer release()
	return c.runSubAgent(ctx, params)
}

// acquireSubagentSlot waits for room to run a subagent request. The returned
// function releases the slot and is safe to call once.
func (c *coordinator) acquireSubagentSlot(ctx context.Context) (func(), error) {
	gate := c.subagentGate()
	if gate == nil {
		return func() {}, nil
	}
	select {
	case gate <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-gate }) }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
