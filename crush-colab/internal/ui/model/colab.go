package model

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/charmbracelet/crush/internal/colab"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/crush/internal/ui/util"
)

// /connect: the Colab server picker.
//
// It shows every configured tunnel with its live status, takes a pasted
// tunnel URL, and can remove a server. The probing happens off the Update
// goroutine, in a tea.Cmd, because a dead tunnel can take seconds to time out
// and the UI must stay responsive while it does.

// colabDialogMsg is the result of a Colab action that needed the network.
type colabDialogMsg struct {
	status string
	err    error
	// selection is a model the refresh decided on but could not write, since
	// a published config belongs to the store (see colab.applySelection).
	selection *config.SelectedModel
}

const colabOpTimeout = 30 * time.Second

// openColabDialog shows the picker with rows built from the last probe, so
// opening it is instant.
func (m *UI) openColabDialog(status string) tea.Cmd {
	m.colabDismissed = false
	if m.dialog.ContainsDialog(dialog.ColabID) {
		m.dialog.CloseDialog(dialog.ColabID)
	}
	rows, current := m.colabRows()
	picker := dialog.NewColab(m.com, rows, current, status)
	m.dialog.OpenDialog(picker)
	return nil
}

// colabRows merges the servers file with whatever the prober last learned,
// newest first by slot, and marks the one the session is using.
func (m *UI) colabRows() ([]dialog.ColabRow, int) {
	file, err := colab.Load()
	if err != nil {
		return nil, 0
	}
	servers := file.Configured()
	if len(servers) == 0 {
		return nil, 0
	}

	currentSlot := 0
	if cfg := m.com.Config(); cfg != nil {
		if sel, ok := cfg.Models[config.SelectedModelTypeLarge]; ok && colab.IsColabSelection(sel) {
			currentSlot = colab.ProviderIDOf(sel)
		}
	}

	prober := colab.ProberFor()
	rows := make([]dialog.ColabRow, 0, len(servers))
	for _, s := range servers {
		row := dialog.ColabRow{
			Kind:     "server",
			Slot:     s.Slot,
			URL:      s.URL,
			Label:    s.Label(),
			Model:    s.Model,
			Current:  s.Slot == currentSlot,
			Disabled: s.Disabled,
		}
		if ep, ok := prober.CachedByURL(s.URL); ok {
			row.Label = ep.Label()
			row.Model = ep.ModelID
			row.Reachable = ep.Reachable
			row.LatencyMS = ep.LatencyMS
			row.ContextWindow = ep.ContextWindow
			row.EffortLevels = ep.EffortLevels
			row.ThinkingOff = ep.ThinkingOff
			row.Vision = ep.Vision
			row.Error = ep.Err
		}
		rows = append(rows, row)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Slot < rows[j].Slot })
	return rows, currentSlot
}

// colabRefreshCmd re-probes every server, re-registers the providers and
// reopens the dialog with the result.
func (m *UI) colabRefreshCmd(status string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), colabOpTimeout)
		defer cancel()
		in, err := colab.Refresh(ctx, m.com.Config())
		if err != nil {
			return colabDialogMsg{err: err}
		}
		if status == "" {
			reachable := len(in.Reachable())
			status = fmt.Sprintf("%d of %d server(s) answering", reachable, len(in.Endpoints))
		}
		return colabDialogMsg{status: status, selection: in.Selection}
	}
}

// colabConnectCmd adds a pasted URL, detects its model and re-registers.
func (m *UI) colabConnectCmd(url string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), colabOpTimeout)
		defer cancel()

		file, err := colab.Load()
		if err != nil {
			return colabDialogMsg{err: err}
		}
		slot, err := file.Add(url)
		if err != nil {
			return colabDialogMsg{err: err}
		}
		server, _ := file.Find(strconv.Itoa(slot))
		ep := colab.ProberFor().Probe(ctx, server)
		if ep.Reachable && ep.ModelID != "" && ep.ModelID != "colab-model" {
			_ = file.SetModel(strconv.Itoa(slot), ep.ModelID)
		}
		if err := file.Save(); err != nil {
			return colabDialogMsg{err: err}
		}
		in, err := colab.Refresh(ctx, m.com.Config())
		if err != nil {
			return colabDialogMsg{err: err}
		}
		if !ep.Reachable {
			return colabDialogMsg{status: fmt.Sprintf(
				"Added server %d, but it is not answering: %s", slot, orUnknown(ep.Err)), selection: in.Selection}
		}
		return colabDialogMsg{status: fmt.Sprintf(
			"Connected server %d · %s", slot, ep.Label()), selection: in.Selection}
	}
}

// colabRemoveCmd blanks one server and re-registers the rest.
func (m *UI) colabRemoveCmd(slot int) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), colabOpTimeout)
		defer cancel()
		file, err := colab.Load()
		if err != nil {
			return colabDialogMsg{err: err}
		}
		removed, err := file.Remove(strconv.Itoa(slot))
		if err != nil {
			return colabDialogMsg{err: err}
		}
		if err := file.Save(); err != nil {
			return colabDialogMsg{err: err}
		}
		in, err := colab.Refresh(ctx, m.com.Config())
		if err != nil {
			return colabDialogMsg{err: err}
		}
		return colabDialogMsg{
			status:    "Removed server " + strconv.Itoa(removed.Slot) + " · " + removed.URL,
			selection: in.Selection,
		}
	}
}

// colabPruneCmd removes every server that does not answer, after probing each
// one fresh.
func (m *UI) colabPruneCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), colabOpTimeout)
		defer cancel()
		file, err := colab.Load()
		if err != nil {
			return colabDialogMsg{err: err}
		}
		servers := file.Active()
		if len(servers) == 0 {
			return colabDialogMsg{status: "No servers to check"}
		}
		endpoints := colab.ProberFor().ProbeAll(ctx, servers, true)
		alive := make(map[int]bool, len(endpoints))
		for _, ep := range endpoints {
			if ep.Reachable {
				alive[ep.Slot] = true
			}
		}
		// Only probed servers are candidates: a disabled or malformed block
		// never answers and must not be swept up with the dead ones.
		removed := file.RemoveWhere(func(s colab.Server) bool { return s.Active() && !alive[s.Slot] })
		if len(removed) == 0 {
			return colabDialogMsg{status: "Every configured server answered; nothing removed"}
		}
		if err := file.Save(); err != nil {
			return colabDialogMsg{err: err}
		}
		in, err := colab.Refresh(ctx, m.com.Config())
		if err != nil {
			return colabDialogMsg{err: err}
		}
		return colabDialogMsg{
			status:    fmt.Sprintf("Removed %d disconnected server(s)", len(removed)),
			selection: in.Selection,
		}
	}
}

// colabUse moves the current session (and the default) onto a Colab server.
// Switching to a smaller context window compacts the conversation; that
// happens in the backend, which sees the real token counts.
func (m *UI) colabUse(slot int, modelID string) tea.Cmd {
	sel := config.SelectedModel{
		Provider: colab.ProviderID(slot),
		Model:    modelID,
	}
	cfg := m.com.Config()
	if cfg == nil {
		return util.ReportError(fmt.Errorf("configuration not found"))
	}
	if cfg.GetModel(sel.Provider, sel.Model) == nil {
		// The provider was just re-registered with a different model id;
		// refresh through the workspace and let the user pick again.
		return m.colabRefreshCmd("That server's model changed; pick it again")
	}

	sessionID := m.currentSessionID()
	if err := saveModelPick(m.com.Workspace, sessionID, config.SelectedModelTypeLarge, sel); err != nil {
		return util.ReportError(err)
	}
	if _, ok := cfg.Models[config.SelectedModelTypeSmall]; !ok {
		if err := m.com.Workspace.UpdatePreferredModel(config.ScopeGlobal,
			config.SelectedModelTypeSmall, sel); err != nil {
			return util.ReportError(err)
		}
	}

	name := modelID
	if m := cfg.GetModel(sel.Provider, sel.Model); m != nil && m.Name != "" {
		name = m.Name
	}
	return m.updateAgentModelCmd(func() tea.Msg {
		if err := m.com.Workspace.UpdateAgentModel(context.TODO()); err != nil {
			return util.ReportError(err)()
		}
		return util.NewInfoMsg("Model changed to " + name)
	})
}

func orUnknown(s string) string {
	if strings.TrimSpace(s) == "" {
		return "no response"
	}
	return s
}

// applyColabSelection applies a model selection the refresh path could not
// write itself. A published config is immutable to its readers, so the store's
// copy-on-write mutators are the only safe way to change it.
func (m *UI) applyColabSelection(sel config.SelectedModel) tea.Cmd {
	ws := m.com.Workspace
	return func() tea.Msg {
		ctx := context.Background()
		for _, kind := range []config.SelectedModelType{
			config.SelectedModelTypeLarge, config.SelectedModelTypeSmall,
		} {
			if err := ws.UpdatePreferredModel(config.ScopeGlobal, kind, sel); err != nil {
				return util.ReportError(err)()
			}
		}
		// The session may still be pinned to the server that was removed;
		// move it too, or every later turn rebuilds a model for a provider
		// that no longer exists.
		if sid := m.currentSessionID(); sid != "" {
			if _, current := ws.AgentSessionStatus(sid); current.ModelCfg.Provider != "" &&
				current.ModelCfg.Provider != sel.Provider {
				if cfg := m.com.Config(); cfg != nil {
					if _, live := cfg.Providers.Get(current.ModelCfg.Provider); !live {
						if err := ws.SetSessionModel(ctx, sid, sel); err != nil {
							return util.ReportError(err)()
						}
					}
				}
			}
		}
		if err := ws.UpdateAgentModel(ctx); err != nil {
			return util.ReportError(err)()
		}
		return util.NewInfoMsg("Using " + sel.Provider + "/" + sel.Model)
	}
}
