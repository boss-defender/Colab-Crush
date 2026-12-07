package dialog

import (
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/ui/common"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// SideAnswerID is the identifier for the side-question answer dialog.
const SideAnswerID = "side-answer"

// SideAnswer shows the answer to a /btw question. It is deliberately not part
// of the chat: the main conversation must not change.
type SideAnswer struct {
	com      *common.Common
	question string
	answer   string
	errText  string
	loading  bool

	spinner spinner.Model
	help    help.Model
	vp      viewport.Model

	keyMap struct {
		Close key.Binding
		Up    key.Binding
		Down  key.Binding
	}
}

var _ Dialog = (*SideAnswer)(nil)
var _ LoadingDialog = (*SideAnswer)(nil)

// NewSideAnswer creates the answer dialog. Pass an empty answer while the
// request is in flight; SetAnswer fills it in.
func NewSideAnswer(com *common.Common, question, answer string) *SideAnswer {
	s := &SideAnswer{
		com:      com,
		question: question,
		answer:   answer,
		loading:  strings.TrimSpace(answer) == "",
	}
	s.help = help.New()
	s.help.Styles = com.Styles.DialogHelpStyles()

	s.spinner = spinner.New()
	s.spinner.Spinner = spinner.Dot
	s.spinner.Style = com.Styles.Dialog.Spinner

	s.vp = viewport.New()

	s.keyMap.Close = CloseKey
	s.keyMap.Up = key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑", "scroll"))
	s.keyMap.Down = key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓", "scroll"))
	return s
}

// ID implements Dialog.
func (s *SideAnswer) ID() string { return SideAnswerID }

// SetAnswer fills in a completed answer.
func (s *SideAnswer) SetAnswer(answer string) {
	s.answer = answer
	s.errText = ""
	s.loading = false
}

// SetError reports why the question could not be answered.
func (s *SideAnswer) SetError(err error) {
	s.errText = err.Error()
	s.loading = false
}

// StartLoading implements LoadingDialog.
func (s *SideAnswer) StartLoading() tea.Cmd {
	if s.loading {
		return s.spinner.Tick
	}
	return nil
}

// StopLoading implements LoadingDialog.
func (s *SideAnswer) StopLoading() { s.loading = false }

// HandleMsg implements Dialog.
func (s *SideAnswer) HandleMsg(msg tea.Msg) Action {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		if !s.loading {
			return nil
		}
		var cmd tea.Cmd
		s.spinner, cmd = s.spinner.Update(msg)
		return ActionCmd{Cmd: cmd}
	case tea.KeyPressMsg:
		if key.Matches(msg, s.keyMap.Close) {
			return ActionClose{}
		}
		var cmd tea.Cmd
		s.vp, cmd = s.vp.Update(msg)
		return ActionCmd{Cmd: cmd}
	case tea.MouseWheelMsg:
		s.vp, _ = s.vp.Update(msg)
	}
	return nil
}

// Draw implements Dialog.
func (s *SideAnswer) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	t := s.com.Styles
	width := max(36, min(88, area.Dx()-4))
	rc := NewRenderContext(t, width)
	rc.Title = "Side question · not added to the session"
	rc.Gap = 1

	inner := max(10, width-t.Dialog.View.GetHorizontalFrameSize())
	chrome := t.Dialog.View.GetVerticalFrameSize() + t.Dialog.Title.GetVerticalFrameSize() + 5
	bodyHeight := max(3, min(22, area.Dy()-chrome))
	s.vp.SetWidth(inner)
	s.vp.SetHeight(bodyHeight)

	question := t.Dialog.ListItem.InfoBlurred.Render(ansi.Truncate(s.question, inner, "…"))
	rc.AddPart(question)

	switch {
	case s.errText != "":
		s.vp.SetContent(t.Dialog.ListItem.InfoBlurred.Render(s.errText))
	case s.loading:
		s.vp.SetContent(s.spinner.View() + " Thinking…")
	default:
		s.vp.SetContent(s.answer)
	}
	rc.AddPart(s.vp.View())
	rc.Help = renderDialogHelp(t, &s.help, s, inner)

	DrawCenter(scr, area, rc.Render())
	return nil
}

// ShortHelp implements help.KeyMap.
func (s *SideAnswer) ShortHelp() []key.Binding {
	return []key.Binding{s.keyMap.Close, s.keyMap.Up, s.keyMap.Down}
}

// FullHelp implements help.KeyMap.
func (s *SideAnswer) FullHelp() [][]key.Binding {
	return [][]key.Binding{{s.keyMap.Close, s.keyMap.Up, s.keyMap.Down}}
}
