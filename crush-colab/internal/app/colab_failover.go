package app

import (
	"context"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/agent"
	"github.com/charmbracelet/crush/internal/colab"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/message"
)

// The Colab failover loop.
//
// A Colab box is remote, single-slot, and behind an ephemeral tunnel: it can
// stop answering at any moment, usually because the notebook was closed or the
// free GPU reclaimed. When that happens mid-task, the useful behaviour is not
// to surface an error and wait for the user — it is to find another tunnel
// that does answer, move the session there, compact the conversation so the
// new model understands it, and carry on.
//
// The rules, which mirror what the user asked for:
//
//   - A server is only "gone" after it has been silent for a full minute. A
//     slow first token on a T4 is not an outage.
//   - We only switch to a server that answered the probe we just ran. Never to
//     a maybes.
//   - Nothing happens when there is only one server: switching to nowhere is
//     worse than waiting.
//   - Before switching we cancel the in-flight turn (a session that is busy
//     cannot be compacted), and after switching we compact, then let the model
//     continue.
//
// The loop costs one cheap GET /health every few seconds and does nothing at
// all when the selected model is not a Colab tunnel.

// EnvColabAutoContinue controls whether a session whose server died picks the
// task back up on the new server. Set it to "0" or "false" to only switch and
// compact, leaving the next message to the user.
const EnvColabAutoContinue = "CRUSH_COLAB_AUTO_CONTINUE"

const (
	// colabStartupGrace lets the app finish starting before the first health
	// check, so a startup probe and the first turn do not overlap.
	colabStartupGrace = 5 * time.Second
	// colabIdleWait bounds how long failover waits for a cancelled turn to
	// unwind before compacting anyway.
	colabIdleWait = 15 * time.Second
	// colabMinMessagesToSummarize skips compaction on a conversation too
	// short to be worth a summarization request.
	colabMinMessagesToSummarize = 6
)

// startColabFailover runs the health loop until shutdown.
func (app *App) startColabFailover() {
	if colab.Disabled() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	app.cleanupFuncs = append(app.cleanupFuncs, func(context.Context) error {
		cancel()
		return nil
	})
	go app.colabFailoverLoop(ctx)
}

func (app *App) colabFailoverLoop(ctx context.Context) {
	time.Sleep(colabStartupGrace)
	watchdog := colab.NewWatchdog(colab.DefaultUnresponsiveAfter)
	ticker := time.NewTicker(colab.HealthCheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !app.checkColabServer(ctx, watchdog) {
				continue
			}
			if app.tryColabFailover(ctx, watchdog) {
				// Give the new server a moment before the next check so a
				// transient blip cannot cause a second switch.
				time.Sleep(colab.HealthCheckInterval)
			}
		}
	}
}

// checkColabServer health-checks the server the current selection points at.
// It returns true when that server has been silent long enough to act on.
func (app *App) checkColabServer(ctx context.Context, watchdog *colab.Watchdog) bool {
	cfg := app.config.Config()
	if cfg == nil {
		return false
	}
	sel, ok := cfg.Models[config.SelectedModelTypeLarge]
	if !ok || !colab.IsColabSelection(sel) {
		return false
	}
	server, ok := app.colabServerFor(sel.Provider)
	if !ok {
		return false
	}
	if err := watchdog.CheckHealth(ctx, server); err == nil {
		return false
	} else {
		slog.Debug("Colab server health check failed",
			"server", server.URL, "error", err)
	}
	return watchdog.Unresponsive(server.URL)
}

// tryColabFailover probes the other servers and, if one of them answers,
// moves the session(s) there. It returns whether a switch happened.
func (app *App) tryColabFailover(ctx context.Context, watchdog *colab.Watchdog) bool {
	file, err := colab.Load()
	if err != nil {
		slog.Warn("Could not read the Colab server list", "error", err)
		return false
	}
	cfg := app.config.Config()
	sel, ok := cfg.Models[config.SelectedModelTypeLarge]
	if !ok {
		return false
	}
	fromSlot := colab.ProviderIDOf(sel)
	current, ok := file.Find(strconv.Itoa(fromSlot))
	if !ok {
		return false
	}

	servers := file.Active()
	if len(servers) < 2 {
		// Nothing to fail over to. Waiting is the correct behaviour.
		return false
	}

	prober := colab.ProberFor()
	endpoints := prober.ProbeAll(ctx, servers, true)
	var currentEp colab.Endpoint
	for _, ep := range endpoints {
		if ep.Slot == fromSlot {
			currentEp = ep
		}
	}
	for _, ep := range endpoints {
		if ep.Reachable {
			watchdog.OK(ep.URL)
		}
	}

	plan, ok := colab.PlanFor(currentEp, endpoints)
	if !ok {
		slog.Info("No healthy Colab server to fail over to, still waiting",
			"current", current.URL)
		return false
	}

	app.switchColabServer(ctx, plan)
	return true
}

// colabServerFor reads the servers file entry behind a provider id.
func (app *App) colabServerFor(providerID string) (colab.Server, bool) {
	file, err := colab.Load()
	if err != nil {
		return colab.Server{}, false
	}
	slot := colab.SlotFromProviderID(providerID)
	if slot == 0 {
		return colab.Server{}, false
	}
	return file.Find(strconv.Itoa(slot))
}

// switchColabServer performs the move: cancel, point at the new server,
// compact, continue.
func (app *App) switchColabServer(ctx context.Context, plan colab.Plan) {
	slog.Info("Failing over to another Colab server",
		"from", plan.From.URL, "to", plan.To.URL, "model", plan.To.ModelID)

	// Only root sessions are switched: a subagent runs in a child session
	// whose model follows its parent.
	coord := app.Agent()
	active := []string{}
	wasActive := map[string]bool{}
	if coord != nil {
		allActive := coord.ActiveSessions()
		active = app.rootSessions(allActive)
		for _, sessionID := range active {
			wasActive[sessionID] = true
		}
		// Cancel every request pinned to the dead server, not just the roots:
		// a dispatched subagent runs detached from its parent's context, so
		// cancelling the parent leaves it queued on a server that is gone and
		// holding a slot of the single-request gate.
		deadProvider := colab.ProviderID(plan.From.Slot)
		for _, sessionID := range allActive {
			model, err := coord.SessionModel(ctx, sessionID)
			if err == nil && model.ModelCfg.Provider == deadProvider {
				coord.Cancel(sessionID)
			}
		}
		for _, sessionID := range active {
			coord.Cancel(sessionID)
		}
	}

	// A dead tunnel usually fails a request outright rather than hanging, so
	// by the time the watchdog fires the session is idle again. It is still
	// pinned to the dead server, though, and leaving it there means the
	// user's next prompt fails too. Move the session they are looking at as
	// well, without cancelling anything.
	sessions := append([]string(nil), active...)
	if current, _ := app.currentSessionID.Load().(string); current != "" && !wasActive[current] {
		sess, err := app.Sessions.Get(ctx, current)
		if err == nil && sess.ParentSessionID == "" && app.sessionRunsOn(ctx, current, plan.From) {
			sessions = append(sessions, current)
		}
	}

	// The new server becomes the default for later sessions in this project,
	// so the user's next prompt here does not land on the dead tunnel again.
	// It is deliberately workspace-scoped: another project may be pinned to a
	// different Colab server, and a failover here must not move it.
	if err := app.config.UpdatePreferredModel(config.ScopeWorkspace, config.SelectedModelTypeLarge, plan.Selection); err != nil {
		slog.Warn("Could not save the failover model", "error", err)
	}
	if err := app.config.UpdatePreferredModel(config.ScopeWorkspace, config.SelectedModelTypeSmall, plan.Selection); err != nil {
		slog.Debug("Could not save the failover small model", "error", err)
	}

	autoContinue := colabAutoContinue()
	for _, sessionID := range sessions {
		if coord == nil {
			break
		}
		// A cancelled turn takes a moment to finish unwinding, and a busy
		// session cannot be summarized.
		waitForColabIdle(ctx, coord, sessionID)
		if err := coord.SetSessionModel(ctx, sessionID, plan.Selection); err != nil {
			slog.Warn("Could not move the session to the new Colab server",
				"session", sessionID, "error", err)
			continue
		}
		compacted := app.compactForColabSwitch(ctx, coord, sessionID, plan)
		// Continue a turn that was cut off. An idle session whose last turn
		// finished normally is only moved, never restarted: the server dying
		// after a completed answer is not a reason to make the model talk.
		if !autoContinue || (!wasActive[sessionID] && !app.lastTurnFailed(ctx, sessionID)) {
			continue
		}
		prompt := colabContinuePrompt(plan, compacted)
		go func(sessionID string) {
			if _, err := coord.Run(ctx, sessionID, prompt); err != nil {
				slog.Warn("Could not continue after failing over",
					"session", sessionID, "error", err)
			}
		}(sessionID)
	}
}

// sessionRunsOn reports whether a session's pinned model is the given server.
func (app *App) sessionRunsOn(ctx context.Context, sessionID string, ep colab.Endpoint) bool {
	coord := app.Agent()
	if coord == nil {
		return false
	}
	model, err := coord.SessionModel(ctx, sessionID)
	if err != nil {
		return false
	}
	return model.ModelCfg.Provider == colab.ProviderID(ep.Slot)
}

// lastTurnFailed reports whether a session's most recent assistant message
// ended in an error, which is how a dead tunnel usually shows up.
func (app *App) lastTurnFailed(ctx context.Context, sessionID string) bool {
	msgs, err := app.Messages.List(ctx, sessionID)
	if err != nil {
		return false
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != message.Assistant {
			continue
		}
		return msgs[i].IsErrorLike()
	}
	return false
}

// compactForColabSwitch folds the conversation into a summary the new model
// can read, and leaves a note explaining the move. It reports whether a
// summary was actually written, so the continuation prompt does not claim a
// compaction that never happened.
func (app *App) compactForColabSwitch(ctx context.Context, coord agent.Coordinator, sessionID string, plan colab.Plan) bool {
	sess, err := app.Sessions.Get(ctx, sessionID)
	if err == nil && sess.MessageCount < colabMinMessagesToSummarize {
		// Nothing worth compacting; a short chat already fits.
		return false
	}
	if err := coord.Summarize(ctx, sessionID); err != nil {
		// Summarization is best-effort: the new server can read the full
		// transcript too, it just costs more context.
		slog.Warn("Could not compact the session after failing over",
			"session", sessionID, "error", err)
		return false
	}
	coord.AddNote(sessionID,
		"You are now running on "+plan.To.ModelID+" ("+plan.To.Host()+
			"); the previous Colab server stopped responding and the conversation was compacted. "+
			"Continue the task from where it stopped instead of starting over.")
	return true
}

// rootSessions keeps the sessions that are not subagents.
func (app *App) rootSessions(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		sess, err := app.Sessions.Get(context.Background(), id)
		if err == nil && sess.ParentSessionID != "" {
			continue
		}
		out = append(out, id)
	}
	return out
}

func waitForColabIdle(ctx context.Context, coord agent.Coordinator, sessionID string) {
	deadline := time.Now().Add(colabIdleWait)
	for time.Now().Before(deadline) {
		if !coord.IsSessionBusy(sessionID) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func colabContinuePrompt(plan colab.Plan, compacted bool) string {
	carried := "and the conversation above was carried over to the new model"
	if compacted {
		carried = "and the conversation above was compacted for the new model"
	}
	return "Your previous server (" + plan.From.Host() + ") stopped responding, so this session moved to " +
		plan.To.ModelID + " (" + plan.To.Host() + ") " + carried + ". " +
		"Continue the task you were on from where it stopped. Do not redo work that is already finished, " +
		"and say briefly what you are picking up."
}

// colabAutoContinue reports whether a dead server should be followed by an
// automatic continuation. On by default; the environment can turn it off.
func colabAutoContinue() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvColabAutoContinue))) {
	case "0", "false", "no", "off":
		return false
	}
	return true
}
