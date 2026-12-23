package watch

import (
	"image"

	tea "charm.land/bubbletea/v2"

	"github.com/CircleCI-Public/chunk-cli/internal/ui/textsel"
)

// updateMouse forwards the mouse, and pastes, to the pane they are for: a
// press to the pane under it, which takes the keyboard; a drag's motion and
// release to the pane it began in; the wheel to the pane under it; a paste
// to the pane with the keyboard. The rule between the panes is neither's.
func (m Model) updateMouse(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(tea.PasteMsg); ok && m.zoomed() {
		return m, nil
	}
	r := m.layout()
	col := r.column()
	if m.chatShown && r.rule.Empty() {
		// The chat covers the screen, so it has the mouse.
		switch msg.(type) {
		case tea.MouseClickMsg:
			m.drag = dragChat
		case tea.MouseReleaseMsg:
			m.drag = dragNone
		}
		return m.forwardChat(msg, r.chat.Min)
	}
	if _, ok := msg.(tea.PasteMsg); ok {
		if m.chatFocused {
			return m.forwardChat(msg, r.chat.Min)
		}
		return m.forwardScreen(msg, r)
	}
	mouse, ok := msg.(tea.MouseMsg)
	if !ok || (!m.chatShown && m.planOpen) {
		return m.forwardScreen(msg, r)
	}
	p := image.Pt(mouse.Mouse().X, mouse.Mouse().Y)
	if !m.chatShown {
		// With no chat the flow list is the whole screen.
		p.X = min(p.X, col.Max.X-1)
	}
	switch msg := msg.(type) {
	case tea.MouseClickMsg:
		switch {
		case p.In(col):
			m.drag = dragMain
			var focus tea.Cmd
			if m.chatShown {
				m, focus = m.focusMain()
			}
			m.frame.Clear()
			if msg.Button == tea.MouseLeft && !m.planOpen {
				return m.pressFrame(p, r), focus
			}
			next, cmd := m.forwardScreen(msg, r)
			return next, tea.Batch(focus, cmd)
		case p.In(r.chat):
			m.drag = dragChat
			focused, focus := m.focusChat()
			next, cmd := focused.forwardChat(msg, r.chat.Min)
			return next, tea.Batch(focus, cmd)
		}
		return m, nil // the rule is neither pane's
	case tea.MouseMotionMsg, tea.MouseReleaseMsg:
		drag := m.drag
		if _, ok := msg.(tea.MouseReleaseMsg); ok {
			m.drag = dragNone
		}
		switch {
		case drag == dragChat:
			return m.forwardChat(msg, r.chat.Min)
		case m.frame.Held():
			return m.dragOrEndFrame(msg, col)
		case drag == dragMain, p.In(col):
			return m.forwardScreen(msg, r)
		}
		return m, nil
	case tea.MouseWheelMsg:
		switch {
		case p.In(col):
			return m.forwardScreen(msg, r)
		case p.In(r.chat):
			return m.forwardChat(msg, r.chat.Min)
		}
	}
	return m, nil
}

// pressFrame begins the flow list's selection at p. A press in the panes'
// rows is kept to the pane under it, so that a drag does not take in the
// pane beside it; one on the header or the footer is not.
func (m Model) pressFrame(p image.Point, r regions) Model {
	if m.flows != nil {
		list, preview := m.flows.Panes()
		for _, pane := range []image.Rectangle{list, preview} {
			if pane = pane.Add(r.main.Min); p.In(pane) {
				m.frame.PressIn(p, pane)
				return m
			}
		}
	}
	m.frame.Press(p.X, p.Y)
	return m
}

// dragOrEndFrame extends the flow list's selection with motion, kept inside
// the column, and copies it at the release.
func (m Model) dragOrEndFrame(msg tea.Msg, col image.Rectangle) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.MouseMotionMsg:
		m.frame.Move(min(max(msg.X, 0), col.Max.X-1), msg.Y)
	case tea.MouseReleaseMsg:
		text := m.frame.Release(m.screenView().Content)
		if text == "" {
			return m, nil
		}
		m.note = textsel.Note(text)
		return m, m.copyText(text)
	}
	return m, nil
}

// forwardChat hands msg to the chat, moved by its origin so it sees its own
// coordinates.
func (m Model) forwardChat(msg tea.Msg, origin image.Point) (Model, tea.Cmd) {
	var cmd tea.Cmd
	*m.chatView, cmd = m.chatView.Update(translate(msg, origin))
	return m, cmd
}

// forwardScreen hands msg to the plan screen, moved by the column's origin
// (the screen's, so unchanged), or to the flow list, moved by main's origin
// (below the header).
func (m Model) forwardScreen(msg tea.Msg, r regions) (Model, tea.Cmd) {
	if m.planOpen {
		return m.forwardPlan(translate(msg, r.column().Min))
	}
	if m.flowsOpen && m.flows != nil {
		var cmd tea.Cmd
		*m.flows, cmd = m.flows.Update(translate(msg, r.main.Min))
		return m, cmd
	}
	return m, nil
}

// translate is msg with a mouse event moved by -origin, so a pane sees its
// own coordinates; X and Y are clamped to 0.
func translate(msg tea.Msg, origin image.Point) tea.Msg {
	switch msg := msg.(type) {
	case tea.MouseClickMsg:
		msg.X, msg.Y = max(msg.X-origin.X, 0), max(msg.Y-origin.Y, 0)
		return msg
	case tea.MouseMotionMsg:
		msg.X, msg.Y = max(msg.X-origin.X, 0), max(msg.Y-origin.Y, 0)
		return msg
	case tea.MouseReleaseMsg:
		msg.X, msg.Y = max(msg.X-origin.X, 0), max(msg.Y-origin.Y, 0)
		return msg
	case tea.MouseWheelMsg:
		msg.X, msg.Y = max(msg.X-origin.X, 0), max(msg.Y-origin.Y, 0)
		return msg
	}
	return msg
}
