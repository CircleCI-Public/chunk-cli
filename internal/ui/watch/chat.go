package watch

import (
	"image/color"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"

	"github.com/CircleCI-Public/chunk-cli/internal/ui/chat"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/focus"
)

// WithChat lets ctrl+o open the chat newChat makes,
// made once on first open.
func (m Model) WithChat(newChat func() chat.Model) Model {
	m.newChat = newChat
	if m.flows != nil {
		*m.flows = m.flows.WithChatKey()
	}
	return m
}

// updateChat handles a key while the chat has the keyboard, or ctrl+o to
// show it or give it the keyboard; handled is false for a key the screens
// should have.
func (m Model) updateChat(msg tea.KeyPressMsg) (_ Model, _ tea.Cmd, handled bool) {
	if m.newChat == nil {
		return m, nil, false
	}
	k := m.keys()
	if m.chatFocused && m.chatView.Zoomed() {
		switch {
		case key.Matches(msg, k.Zoom, k.Unfocus):
			*m.chatView = m.chatView.SetZoom(false)
			return m, nil, true
		case key.Matches(msg, k.ForceQuit):
			*m.chatView = m.chatView.SetZoom(false)
			return m.quitWithPlansFromChat()
		}
		// In full screen the chat gets every other key, and only scrolls.
		var cmd tea.Cmd
		*m.chatView, cmd = m.chatView.Update(msg)
		return m, cmd, true
	}
	if m.screenZoomed() {
		// The screen has the keyboard, and ignores ctrl+o in full screen.
		return m, nil, false
	}
	if m.chatFocused && key.Matches(msg, k.Zoom) {
		*m.chatView = m.chatView.SetZoom(true)
		return m, nil, true
	}
	if key.Matches(msg, k.Chat) {
		var cmd tea.Cmd
		switch {
		case !m.chatShown:
			m, cmd = m.showChat()
		case m.chatFocused:
			m, cmd = m.hideChat()
		default:
			m, cmd = m.focusChat()
		}
		return m, cmd, true
	}
	fk := focus.NewKeys()
	back := key.Matches(msg, fk.Prev)
	if key.Matches(msg, fk.Next, fk.Prev) && m.chatInRing() {
		if m.chatFocused {
			next, cmd := m.leaveChatTo(back)
			return next, cmd, true
		}
		if m.screenFocusEdge(back) {
			next, cmd := m.focusChat()
			return next, cmd, true
		}
	}
	if !m.chatFocused {
		return m, nil, false
	}
	switch {
	case key.Matches(msg, k.Unfocus):
		if !m.layout().rule.Empty() {
			next, cmd := m.focusMain()
			return next, cmd, true
		}
		next, cmd := m.hideChat()
		return next, cmd, true
	case key.Matches(msg, k.ForceQuit):
		return m.quitWithPlansFromChat()
	}
	var cmd tea.Cmd
	*m.chatView, cmd = m.chatView.Update(msg)
	return m, cmd, true
}

// quitWithPlansFromChat is ctrl+c in the chat: quit, or ask about unsent
// plan input on Flows.
func (m Model) quitWithPlansFromChat() (_ Model, _ tea.Cmd, handled bool) {
	next, cmd := m.quitWithPlans()
	if !next.confirmPlanQuit {
		return next, cmd, true // tea.Quit; the chat's session runs on in the daemon
	}
	// The question is asked on Flows: beside the chat, or instead of
	// one that covered the screen.
	var cmds []tea.Cmd
	if !next.layout().rule.Empty() {
		next, cmd = next.focusMain()
		cmds = append(cmds, cmd)
	} else {
		next, cmd = next.hideChat()
		cmds = append(cmds, cmd)
	}
	if next.planOpen {
		note := next.note
		next, cmd = next.showFlows()
		next.note = note
		cmds = append(cmds, cmd)
	}
	return next, tea.Batch(cmds...), true
}

// showChat shows the chat beside the screen showing, which is kept as it
// is but narrowed, and gives it the keyboard.
func (m Model) showChat() (Model, tea.Cmd) {
	if m.chatView == nil {
		c := m.newChat()
		if !m.hasDarkBG {
			c, _ = c.Update(tea.BackgroundColorMsg{Color: color.White})
		}
		m.chatView = &c
	}
	place, ctx := m.chatPlace()
	c, open := m.chatView.WithPlace(place, ctx).Open()
	*m.chatView = c
	m.chatShown, m.chatFocused = true, true
	m, size := m.resize()
	return m, tea.Batch(open, size)
}

// hideChat gives the screen its width back. The chat stops polling, and
// its session runs on in the daemon.
func (m Model) hideChat() (Model, tea.Cmd) {
	*m.chatView = m.chatView.Close().SetZoom(false)
	m.chatShown, m.chatFocused = false, false
	m.frame.Clear()
	return m.resize()
}

// chatInRing is whether the chat is a stop in the ring: shown beside the
// screen, not covering it.
func (m Model) chatInRing() bool { return m.chatShown && !m.layout().rule.Empty() }

// screenFocusEdge is whether tab (shift+tab when back) on the screen showing
// would leave it, with no modal interaction open.
func (m Model) screenFocusEdge(back bool) bool {
	switch {
	case m.planOpen && m.planScreen != nil:
		return m.planScreen.FocusEdge(back)
	case m.flowsOpen && m.flows != nil:
		return m.flows.FocusEdge(back)
	}
	return false
}

// leaveChatTo gives the keyboard to the screen beside the chat, at its first
// control, or at its last when back, and the chat stops having it.
func (m Model) leaveChatTo(back bool) (Model, tea.Cmd) {
	m, blur := m.focusMain()
	var cmd tea.Cmd
	switch {
	case m.planOpen && m.planScreen != nil:
		*m.planScreen, cmd = m.planScreen.FocusEnd(back)
		cmd = workspaceCmd(m.planKey, cmd)
	case m.flowsOpen && m.flows != nil:
		*m.flows, cmd = m.flows.FocusEnd(back)
	}
	return m, tea.Batch(blur, cmd)
}

// focusChat gives the keyboard to the shown chat, and takes it from the screen beside it.
func (m Model) focusChat() (Model, tea.Cmd) {
	var cmd tea.Cmd
	*m.chatView, cmd = m.chatView.Focus()
	m.chatFocused = true
	m, sync := m.syncChat()
	return m, tea.Batch(cmd, sync)
}

// focusMain gives the keyboard to the screen beside the chat, which keeps
// polling, at the control that had it.
func (m Model) focusMain() (Model, tea.Cmd) {
	*m.chatView = m.chatView.Blur()
	m.chatFocused = false
	return m.syncChat()
}

// syncChat tells every screen where the chat stands: whether it is a stop after
// the screen's last control, and whether it has the keyboard. A screen that is
// not showing is told too, so it is right when it is shown again.
func (m Model) syncChat() (Model, tea.Cmd) {
	ring, away := m.chatInRing(), m.chatFocused
	var cmds []tea.Cmd
	for key, ws := range m.planWorkspaces {
		var cmd tea.Cmd
		ws.screen, cmd = ws.screen.WithChatStop(ring).SetKeyboard(!away)
		cmds = append(cmds, workspaceCmd(key, cmd))
	}
	if m.flows != nil {
		var cmd tea.Cmd
		*m.flows, cmd = m.flows.WithChatStop(ring).SetKeyboard(!away)
		cmds = append(cmds, cmd)
	}
	return m, tea.Batch(cmds...)
}

// chatPlace is the chat's header place and the context its
// messages carry, from the screen showing.
func (m Model) chatPlace() (place, context string) {
	switch {
	case m.planOpen && m.planScreen != nil:
		if m.planScreen.ID() == "" {
			return "New plan", ""
		}
		title := oneLine(m.planScreen.Title())
		ctx := "[plan] " + m.planScreen.ID() + " " + title
		if f := m.planScreen.FlowText(); f != "" {
			ctx += "\n[flow] " + f
		}
		return title, ctx
	case m.flowsOpen && m.flows != nil:
		lines := []string{"[flows]"}
		for _, f := range m.flows.Flows() {
			lines = append(lines, f.ID+" "+f.State+" "+oneLine(f.Title))
		}
		if len(lines) > 1 {
			return "Flows", strings.Join(lines, "\n")
		}
	}
	return "Flows", ""
}

// oneLine is s on one line, for a line of the chat's context.
func oneLine(s string) string {
	return strings.TrimSpace(strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(s))
}
