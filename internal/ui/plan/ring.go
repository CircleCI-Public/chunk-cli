package plan

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CircleCI-Public/chunk-cli/internal/ui/focus"
)

// stop is a control in the plan screen's ring.
type stop int

const (
	stopTitle stop = iota
	stopFactory
	stopRequest
	stopCreate
	stopOverview
	stopPlan
)

// String is the name the footer's tab hint gives the stop.
func (s stop) String() string {
	return [...]string{"title", "factory", "request", "create", "overview", "plan"}[s]
}

// factoryChoosable is whether the Factory box has a choice to make: the list
// has been read and holds a factory besides Org default.
func (m Model) factoryChoosable() bool { return m.factoriesLoaded && len(m.factories) > 0 }

// ringStops is the ring as the screen stands: the form's controls before the
// plan exists, the Overview after, then the plan.
func (m Model) ringStops() []stop {
	if m.created {
		return []stop{stopOverview, stopPlan}
	}
	s := []stop{stopTitle}
	if m.factoryChoosable() {
		s = append(s, stopFactory)
	}
	s = append(s, stopRequest)
	if !m.creating {
		s = append(s, stopCreate)
	}
	return append(s, stopPlan)
}

// current is the stop that has the keyboard, from focus and field.
func (m Model) current() stop {
	switch {
	case m.focus == panePlan:
		return stopPlan
	case m.created:
		return stopOverview
	}
	return [...]stop{fieldTitle: stopTitle, fieldFactory: stopFactory, fieldRequest: stopRequest, fieldCreate: stopCreate}[m.field]
}

// focusStop gives the keyboard to s.
func (m Model) focusStop(s stop) (Model, tea.Cmd) {
	switch s {
	case stopPlan:
		return m.focusOn(panePlan)
	case stopOverview:
		return m.focusOn(paneOverview)
	case stopTitle, stopFactory, stopRequest, stopCreate:
	}
	m.field = [...]field{stopTitle: fieldTitle, stopFactory: fieldFactory, stopRequest: fieldRequest, stopCreate: fieldCreate}[s]
	return m.focusOn(paneOverview)
}

// FocusEdge is whether tab (shift+tab when back) would wrap past this end
// of the ring, with no modal interaction open.
func (m Model) FocusEdge(back bool) bool {
	if m.showKeys || m.zoomed || m.askingReason || m.confirming || m.commenting {
		return false
	}
	if m.field == fieldCreate && m.creating && m.focus == paneOverview && !m.created {
		return false
	}
	_, wrapped := focus.Step(m.ringStops(), m.current(), back)
	return wrapped
}

// FocusEnd puts the keyboard on the ring's first control, or its last when back.
func (m Model) FocusEnd(back bool) (Model, tea.Cmd) {
	s := m.ringStops()
	if len(s) == 0 {
		return m, nil
	}
	if back {
		return m.focusStop(s[len(s)-1])
	}
	return m.focusStop(s[0])
}

// WithChatStop is whether the host's chat follows this screen's last
// control, for the footer's tab hint.
func (m Model) WithChatStop(on bool) Model {
	m.chatStop = on
	return m
}

// SetKeyboard is whether the screen has the keyboard: off, it draws no
// focused pane, box or cursor, and keeps where its focus was.
func (m Model) SetKeyboard(on bool) (Model, tea.Cmd) {
	m.away = !on
	if !on {
		m.titleInput.Blur()
		m.input.Blur()
		m.commentInput.Blur()
		m.drawPlan()
		m.renderLeft()
		return m, nil
	}
	m.drawPlan()
	m.renderLeft()
	if m.commenting {
		return m, m.commentInput.Focus()
	}
	if m.focus == paneOverview && !m.created {
		return m, m.focusField(m.field)
	}
	return m, nil
}
