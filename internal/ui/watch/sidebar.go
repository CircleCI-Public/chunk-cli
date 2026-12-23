package watch

import (
	"image"

	tea "charm.land/bubbletea/v2"
)

const (
	// sideBySideFrom is the terminal width from which the chat sits beside
	// the screen; below it the chat covers the screen.
	sideBySideFrom = 100
	sidebarMin     = 36
	sidebarMax     = 60
)

// dragPane is the pane a mouse button press began in.
type dragPane int

const (
	dragNone dragPane = iota
	dragMain
	dragChat
)

// regions is where each part of the screen is drawn, in screen cells.
type regions struct {
	header, main, rule, chat image.Rectangle
}

// column is the header and main together: the column left of the rule.
func (r regions) column() image.Rectangle { return r.header.Union(r.main) }

// layout is where each region of the screen is drawn, and where a mouse
// event for it lands. A chat that covers the screen leaves the others empty.
func (m Model) layout() regions {
	screen := image.Rect(0, 0, m.width, m.height)
	switch {
	case m.chatShown && m.width < sideBySideFrom:
		return regions{chat: screen}
	case m.chatShown:
		side := min(max(m.width/3, sidebarMin), sidebarMax)
		edge := m.width - side
		return regions{
			main: image.Rect(0, 0, edge-1, m.height),
			rule: image.Rect(edge-1, 0, edge, m.height),
			chat: image.Rect(edge, 0, m.width, m.height),
		}.withHeader()
	}
	return regions{main: screen}.withHeader()
}

// withHeader takes one row off the top of main for the header.
func (r regions) withHeader() regions {
	body := min(r.main.Min.Y+1, r.main.Max.Y)
	r.header = image.Rect(r.main.Min.X, r.main.Min.Y, r.main.Max.X, body)
	r.main = image.Rect(r.main.Min.X, body, r.main.Max.X, r.main.Max.Y)
	return r
}

// resize lays the screens out for the terminal and the sidebar: the main
// size to every plan workspace and to the flow list under the header, and
// the chat its column, or the whole screen when it covers it. A chat that
// covers the screen has the keyboard, so keys never go to a hidden screen.
func (m Model) resize() (Model, tea.Cmd) {
	m.drag = dragNone
	m.frame.Clear()
	r := m.layout()
	col := r.column()
	size := tea.WindowSizeMsg{Width: col.Dx(), Height: col.Dy()}
	flowsSize := tea.WindowSizeMsg{Width: r.main.Dx(), Height: r.main.Dy()}
	if m.screenZoomed() {
		size = tea.WindowSizeMsg{Width: m.width, Height: m.height}
		flowsSize = size
	}
	var cmds []tea.Cmd
	for key := range m.planWorkspaces {
		var cmd tea.Cmd
		m, cmd = m.updateWorkspace(key, size)
		cmds = append(cmds, cmd)
	}
	if m.flows != nil {
		var cmd tea.Cmd
		*m.flows, cmd = m.flows.Update(flowsSize)
		cmds = append(cmds, cmd)
	}
	if m.chatView != nil && (!r.chat.Empty() || m.chatView.Zoomed()) {
		w, h := r.chat.Dx(), r.chat.Dy()
		if m.chatView.Zoomed() {
			w, h = m.width, m.height
		}
		*m.chatView = m.chatView.SetSize(w, h)
	}
	if m.chatShown && r.rule.Empty() && !m.chatFocused && !m.screenZoomed() {
		var cmd tea.Cmd
		m, cmd = m.focusChat()
		cmds = append(cmds, cmd)
	}
	m, sync := m.syncChat()
	return m, tea.Batch(append(cmds, sync)...)
}
