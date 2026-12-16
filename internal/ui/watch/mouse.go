package watch

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CircleCI-Public/chunk-cli/internal/ui/textsel"
)

// updateMouse forwards the mouse, and pastes, to the pane they are for: a
// press to the pane under it, which takes the keyboard; a drag's motion and
// release to the pane it began in; the wheel to the pane under it; a paste
// to the pane with the keyboard. The rule between the panes is neither's.
func (m Model) updateMouse(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.chatShown && !m.sideBySide() {
		// The chat covers the screen, so it has the mouse.
		switch msg.(type) {
		case tea.MouseClickMsg:
			m.drag = dragChat
		case tea.MouseReleaseMsg:
			m.drag = dragNone
		}
		return m.forwardChat(msg, 0)
	}
	if _, ok := msg.(tea.PasteMsg); ok {
		if m.chatFocused {
			return m.forwardChat(msg, 0)
		}
		return m.forwardScreen(msg)
	}
	mouse, ok := msg.(tea.MouseMsg)
	if !ok || (!m.chatShown && m.planOpen) {
		return m.forwardScreen(msg)
	}
	edge, x := m.mainWidth(), mouse.Mouse().X
	if !m.chatShown {
		// With no chat the flow list is the whole screen.
		x = min(x, edge-1)
	}
	offset := edge + 1
	switch msg := msg.(type) {
	case tea.MouseClickMsg:
		switch {
		case x < edge:
			m.drag = dragMain
			if m.chatShown {
				m = m.focusMain()
			}
			m.frame.Clear()
			if msg.Button == tea.MouseLeft && !m.planOpen {
				m = m.pressFrame(x, msg.Y)
				return m, nil
			}
			return m.forwardScreen(msg)
		case x > edge:
			m.drag = dragChat
			focused, focus := m.focusChat()
			next, cmd := focused.forwardChat(msg, offset)
			return next, tea.Batch(focus, cmd)
		}
		return m, nil
	case tea.MouseMotionMsg, tea.MouseReleaseMsg:
		drag := m.drag
		if _, ok := msg.(tea.MouseReleaseMsg); ok {
			m.drag = dragNone
		}
		switch {
		case drag == dragChat:
			return m.forwardChat(msg, offset)
		case m.frame.Held():
			return m.dragOrEndFrame(msg, edge)
		case drag == dragMain, x < edge:
			return m.forwardScreen(msg)
		}
		return m, nil
	case tea.MouseWheelMsg:
		switch {
		case x < edge:
			return m.forwardScreen(msg)
		case x > edge:
			return m.forwardChat(msg, offset)
		}
	}
	return m, nil
}

// headerRows is the rows watch draws above the flow list.
const headerRows = 1

// pressFrame begins the flow list's selection at (x, y). A press in the
// panes' rows is kept to the pane under it, so that a drag does not take in
// the pane beside it; one on the header or the footer is not.
func (m Model) pressFrame(x, y int) Model {
	m.inPanes = false
	if m.flows == nil {
		m.frame.Press(x, y)
		return m
	}
	list, preview, rows := m.flows.Panes()
	if y < headerRows || y >= headerRows+rows {
		m.frame.Press(x, y)
		return m
	}
	pane := list
	if x >= preview[0] && x < preview[1] {
		pane = preview
	}
	m.inPanes = true
	m.frame.PressIn(x, y, pane[0], pane[1])
	return m
}

// dragOrEndFrame extends the flow list's selection with motion, kept inside
// the flow list, and copies it at the release.
func (m Model) dragOrEndFrame(msg tea.Msg, edge int) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.MouseMotionMsg:
		y := msg.Y
		if m.inPanes && m.flows != nil {
			_, _, rows := m.flows.Panes()
			y = min(max(y, headerRows), headerRows+rows-1)
		}
		m.frame.Move(min(max(msg.X, 0), edge-1), y)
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

// forwardChat hands msg to the chat with its X dx columns left, clamped
// to its first column.
func (m Model) forwardChat(msg tea.Msg, dx int) (Model, tea.Cmd) {
	var cmd tea.Cmd
	*m.chatView, cmd = m.chatView.Update(shiftX(msg, dx))
	return m, cmd
}

// forwardScreen hands msg to the plan screen or the flow list.
func (m Model) forwardScreen(msg tea.Msg) (Model, tea.Cmd) {
	if m.planOpen {
		return m.forwardPlan(msg)
	}
	if m.flowsOpen && m.flows != nil {
		var cmd tea.Cmd
		*m.flows, cmd = m.flows.Update(msg)
		return m, cmd
	}
	return m, nil
}

// shiftX is msg with a mouse event's X dx columns left, clamped to 0.
func shiftX(msg tea.Msg, dx int) tea.Msg {
	switch msg := msg.(type) {
	case tea.MouseClickMsg:
		msg.X = max(msg.X-dx, 0)
		return msg
	case tea.MouseMotionMsg:
		msg.X = max(msg.X-dx, 0)
		return msg
	case tea.MouseReleaseMsg:
		msg.X = max(msg.X-dx, 0)
		return msg
	case tea.MouseWheelMsg:
		msg.X = max(msg.X-dx, 0)
		return msg
	}
	return msg
}
