package dialog

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/colab"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/list"
	"github.com/charmbracelet/crush/internal/ui/styles"
	uv "github.com/charmbracelet/ultraviolet"
)

const (
	// ColabID is the identifier for the Colab server dialog.
	ColabID              = "colab"
	colabDialogMaxWidth  = 76
	colabDialogMaxHeight = 18
)

// ColabRow is one line of the /connect dialog: a configured server, the
// "connect this URL" action for whatever is typed, or the prune action.
type ColabRow struct {
	// Kind is "server", "connect" or "prune".
	Kind string

	// Server fields.
	Slot          int
	URL           string
	Label         string
	Model         string
	Reachable     bool
	LatencyMS     int64
	ContextWindow int
	EffortLevels  []string
	ThinkingOff   bool
	Vision        bool
	Error         string
	Current       bool
	Disabled      bool

	// Connect fields.
	TypedURL string
	// Problem explains why TypedURL cannot be used, when it cannot.
	Problem string
}

// The actions the Colab dialog can return.
type (
	// ActionColabConnect adds a pasted tunnel URL.
	ActionColabConnect struct{ URL string }
	// ActionColabUse makes a configured server the session's model.
	ActionColabUse struct {
		Slot  int
		Model string
	}
	// ActionColabRemove deletes one server from the list.
	ActionColabRemove struct{ Slot int }
	// ActionColabPrune deletes every server that is not answering.
	ActionColabPrune struct{}
	// ActionColabRefresh re-probes every server and reopens the dialog.
	ActionColabRefresh struct{}
	// ActionColabStatus carries a message back into the reopened dialog.
	ActionColabStatus struct{ Message string }
)

// Colab is the /connect dialog: every configured Colab server with its live
// status, a place to paste a new tunnel URL, and the keys to remove one.
type Colab struct {
	com   *common.Common
	help  help.Model
	list  *list.FilterableList
	input textinput.Model

	currentSlot int
	rows        []ColabRow
	status      string
	// confirmRemove is the slot whose Ctrl+D is waiting for a second press.
	confirmRemove int

	keyMap struct {
		Select   key.Binding
		Next     key.Binding
		Previous key.Binding
		UpDown   key.Binding
		Remove   key.Binding
		Refresh  key.Binding
		Close    key.Binding
	}
}

// ColabItem is one row of the Colab dialog.
type ColabItem struct {
	pickerRow
	row ColabRow
	t   *styles.Styles
}

var (
	_ Dialog   = (*Colab)(nil)
	_ ListItem = (*ColabItem)(nil)
)

// NewColab builds the dialog from rows the caller probed, so opening it never
// blocks on the network. status is a message from the previous action, shown
// above the list.
func NewColab(com *common.Common, rows []ColabRow, currentSlot int, status string) *Colab {
	c := &Colab{com: com, currentSlot: currentSlot, rows: rows, status: status}

	h := help.New()
	h.Styles = com.Styles.DialogHelpStyles()
	c.help = h

	c.list = list.NewFilterableList()
	c.list.Focus()

	c.input = textinput.New()
	c.input.SetVirtualCursor(false)
	c.input.Placeholder = "Paste a Cloudflare tunnel URL to connect it"
	c.input.SetStyles(com.Styles.TextInput)
	c.input.Focus()

	c.keyMap.Select = key.NewBinding(
		key.WithKeys("enter", "ctrl+y"),
		key.WithHelp("enter", "connect or use"),
	)
	c.keyMap.Next = key.NewBinding(
		key.WithKeys("down", "ctrl+n"),
		key.WithHelp("↓", "next"),
	)
	c.keyMap.Previous = key.NewBinding(
		key.WithKeys("up", "ctrl+p"),
		key.WithHelp("↑", "previous"),
	)
	c.keyMap.UpDown = upDownKey("choose")
	c.keyMap.Remove = key.NewBinding(
		key.WithKeys("ctrl+d"),
		key.WithHelp("ctrl+d", "remove"),
	)
	c.keyMap.Refresh = key.NewBinding(
		key.WithKeys("ctrl+r"),
		key.WithHelp("ctrl+r", "re-check"),
	)
	c.keyMap.Close = CloseKey

	c.setItems()
	if len(c.list.Items()) > 0 {
		c.list.SetSelected(0)
	}
	return c
}

// ID implements Dialog.
func (c *Colab) ID() string { return ColabID }

// setItems rebuilds the list, including the connect row for whatever the user
// has typed.
func (c *Colab) setItems() {
	items := make([]list.FilterableItem, 0, len(c.rows)+1)
	typed := strings.TrimSpace(c.input.Value())
	if typed != "" {
		items = append(items, &ColabItem{
			pickerRow: newPickerRow(),
			row:       ColabRow{Kind: "connect", TypedURL: typed, Problem: colab.Implausible(typed)},
			t:         c.com.Styles,
		})
	}
	offline := 0
	for _, row := range c.rows {
		if row.Kind == "server" && !row.Reachable && !row.Disabled {
			offline++
		}
	}
	for _, row := range c.rows {
		items = append(items, &ColabItem{pickerRow: newPickerRow(), row: row, t: c.com.Styles})
	}
	if offline > 0 {
		items = append(items, &ColabItem{
			pickerRow: newPickerRow(),
			row:       ColabRow{Kind: "prune", Label: fmt.Sprintf("Remove the %d server(s) not answering", offline)},
			t:         c.com.Styles,
		})
	}
	c.list.SetItems(items...)
}

// HandleMsg implements [Dialog].
func (c *Colab) HandleMsg(msg tea.Msg) Action {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch {
		case key.Matches(msg, c.keyMap.Close):
			return ActionClose{}
		case key.Matches(msg, c.keyMap.Previous):
			c.confirmRemove = 0
			c.list.Focus()
			if c.list.IsSelectedFirst() {
				c.list.SelectLast()
				c.list.ScrollToBottom()
				break
			}
			c.list.SelectPrev()
			c.list.ScrollToSelected()
		case key.Matches(msg, c.keyMap.Next):
			c.confirmRemove = 0
			c.list.Focus()
			if c.list.IsSelectedLast() {
				c.list.SelectFirst()
				c.list.ScrollToTop()
				break
			}
			c.list.SelectNext()
			c.list.ScrollToSelected()
		case key.Matches(msg, c.keyMap.Refresh):
			return ActionColabRefresh{}
		case key.Matches(msg, c.keyMap.Remove):
			if item, ok := c.list.SelectedItem().(*ColabItem); ok && item.row.Kind == "server" {
				// Removing a server edits the user's file, so it takes two
				// presses: the first arms it and says what will happen.
				if c.confirmRemove != item.row.Slot {
					c.confirmRemove = item.row.Slot
					c.status = fmt.Sprintf("Press Ctrl+D again to remove server %d (%s).",
						item.row.Slot, orElse(item.row.Label, item.row.URL))
					return nil
				}
				c.confirmRemove = 0
				return ActionColabRemove{Slot: item.row.Slot}
			}
			return nil
		case key.Matches(msg, c.keyMap.Select):
			item, ok := c.list.SelectedItem().(*ColabItem)
			if !ok {
				break
			}
			switch item.row.Kind {
			case "connect":
				if item.row.Problem != "" {
					return ActionColabStatus{Message: item.row.Problem}
				}
				return ActionColabConnect{URL: item.row.TypedURL}
			case "prune":
				return ActionColabPrune{}
			case "server":
				if item.row.Disabled {
					return ActionColabStatus{Message: fmt.Sprintf(
						"Server %d is disabled (COLAB_AGENT_DISABLED=1).", item.row.Slot)}
				}
				if !item.row.Reachable {
					return ActionColabStatus{
						Message: fmt.Sprintf("Server %d is not answering: %s",
							item.row.Slot, orElse(item.row.Error, "no response")),
					}
				}
				return ActionColabUse{Slot: item.row.Slot, Model: item.row.Model}
			}
			return nil
		default:
			// Typing edits the URL box and refilters the list, so a pasted
			// URL always becomes the first, selectable row.
			prev := c.input.Value()
			var cmd tea.Cmd
			c.input, cmd = c.input.Update(msg)
			if c.input.Value() != prev {
				c.confirmRemove = 0
				// The box takes a URL, so it does not filter: hiding the
				// servers while a URL is being pasted would be backwards.
				c.setItems()
				c.list.ScrollToTop()
				c.list.SetSelected(0)
			}
			return ActionCmd{cmd}
		}
	case tea.PasteMsg:
		// Terminals send a pasted URL as a paste event, not as key presses.
		// Without this the dialog's whole point — paste the tunnel URL —
		// does nothing on any terminal that uses bracketed paste.
		prev := c.input.Value()
		var cmd tea.Cmd
		c.input, cmd = c.input.Update(msg)
		if c.input.Value() != prev {
			c.confirmRemove = 0
			c.setItems()
			c.list.ScrollToTop()
			c.list.SetSelected(0)
		}
		return ActionCmd{cmd}
	}
	return nil
}

// Cursor returns the cursor position relative to the dialog.
func (c *Colab) Cursor() *tea.Cursor {
	return InputCursor(c.com.Styles, c.input.Cursor())
}

// Draw implements [Dialog].
func (c *Colab) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	t := c.com.Styles
	f := newPickerFrame(t, area, colabDialogMaxWidth, colabDialogMaxHeight, &c.input, &c.help, c)
	f.Title = "Colab servers"
	contentRows := min(max(1, len(c.list.Items())), 8)
	f.fitHeight(area, contentRows+6)
	f.addInput()

	if c.status != "" {
		f.AddPart(t.Dialog.ListItem.InfoBlurred.Padding(0, 1).Width(f.innerWidth).Render(c.status))
	}

	c.list.SetSize(f.innerWidth, contentRows)
	visible := len(c.list.FilteredItems())
	if c.list.Height() >= visible {
		c.list.ScrollToTop()
	} else {
		c.list.ScrollToSelected()
	}
	if c.list.Height() > 0 {
		f.AddPart(t.Dialog.List.Height(c.list.Height()).Render(c.list.Render()))
	}
	f.AddPart(t.Dialog.ListItem.InfoBlurred.Padding(0, 1).Width(f.innerWidth).
		Render("Edit by hand: crush-colab model path"))

	view := f.Render()
	cur := c.Cursor()
	DrawCenterCursor(scr, area, view, cur)
	return cur
}

// ShortHelp implements [help.KeyMap].
func (c *Colab) ShortHelp() []key.Binding {
	return dialogHelp(c.keyMap.Select, c.keyMap.Close, c.keyMap.Remove, c.keyMap.Refresh)
}

// FullHelp implements [help.KeyMap].
func (c *Colab) FullHelp() [][]key.Binding {
	return [][]key.Binding{
		{c.keyMap.Select, c.keyMap.Remove},
		{c.keyMap.UpDown, c.keyMap.Refresh, c.keyMap.Close},
	}
}

// Filter implements [list.FilterableItem]. The connect row matches whatever
// was typed so it stays reachable; servers match on everything about them.
func (c *ColabItem) Filter() string {
	if c.row.Kind == "connect" {
		return c.row.TypedURL
	}
	return strings.Join([]string{
		c.row.Label, c.row.Model, c.row.URL, fmt.Sprint(c.row.Slot),
	}, " ")
}

// ID implements [ListItem].
func (c *ColabItem) ID() string {
	return fmt.Sprintf("colab-%s-%d", c.row.Kind, c.row.Slot)
}

// Render implements [list.FilterableItem].
func (c *ColabItem) Render(width int) string {
	switch c.row.Kind {
	case "connect":
		if c.row.Problem != "" {
			return c.render(defaultListItemStyles(c.t), "Connect "+c.row.TypedURL, c.row.Problem, width)
		}
		return c.render(defaultListItemStyles(c.t), "Connect "+c.row.TypedURL, "add and detect", width)
	case "prune":
		return c.render(defaultListItemStyles(c.t), orElse(c.row.Label, "Remove disconnected servers"), "", width)
	}

	marker := "●"
	info := "offline"
	if c.row.Reachable {
		info = fmt.Sprintf("ready %dms", c.row.LatencyMS)
	} else {
		marker = "○"
	}
	if c.row.Disabled {
		marker = "○"
		info = "disabled"
	}
	if c.row.Current {
		marker = "◆"
	}

	title := fmt.Sprintf("%s %d  %s", marker, c.row.Slot, orElse(c.row.Label, c.row.URL))
	if c.row.Reachable {
		// The label already names the server, so the right column is the
		// facts needed to choose between servers, not the host: a
		// trycloudflare hostname alone eats the whole column.
		var facts []string
		if c.row.ContextWindow > 0 {
			facts = append(facts, humanCtx(c.row.ContextWindow))
		}
		if len(c.row.EffortLevels) > 0 {
			levels := strings.Join(c.row.EffortLevels, "/")
			if c.row.ThinkingOff {
				levels += "/off"
			}
			facts = append(facts, levels)
		}
		if c.row.Vision {
			facts = append(facts, "vision")
		}
		info = strings.Join(facts, " · ")
	} else {
		info = orElse(c.row.Error, "not answering")
	}
	return c.render(defaultListItemStyles(c.t), title, info, width)
}

// Host is the tunnel host shown next to a server row.
func (r ColabRow) Host() string {
	u := strings.TrimSpace(r.URL)
	u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	u = strings.TrimSuffix(strings.TrimRight(u, "/"), "/v1")
	if i := strings.IndexAny(u, "/?#"); i >= 0 {
		u = u[:i]
	}
	return u
}

// render draws a row through the shared picker row machinery.
func (c *ColabItem) render(t ListItemStyles, title, info string, width int) string {
	return c.pickerRow.render(t, title, info, width)
}

func orElse(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

func humanCtx(n int) string {
	switch {
	case n >= 1024 && n%1024 == 0:
		return fmt.Sprintf("%dk", n/1024)
	case n >= 1000:
		return fmt.Sprintf("%.0fk", float64(n)/1000)
	default:
		return fmt.Sprintf("%d", n)
	}
}
