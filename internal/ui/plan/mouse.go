package plan

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/CircleCI-Public/chunk-cli/internal/ui"
)

// doubleClick is how soon a second click on a block opens its comment.
const doubleClick = 400 * time.Millisecond

// lastClick is the block the previous click landed on, and when.
type lastClick struct {
	stop int
	at   time.Time
}

// updateMouse handles the mouse: the wheel scrolls the pane under it, a left
// click moves the keyboard to what was clicked, and dragging selects text to
// copy.
func (m Model) updateMouse(msg tea.MouseMsg) (Model, tea.Cmd) {
	if m.zoomed {
		return m, nil
	}
	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		return m.wheel(msg)
	case tea.MouseClickMsg:
		if msg.Button != tea.MouseLeft {
			return m, nil
		}
		return m.click(msg.Mouse())
	case tea.MouseMotionMsg:
		if msg.Button != tea.MouseLeft {
			return m, nil
		}
		if m.frame.Held() {
			return m.dragFrame(msg.Mouse()), nil
		}
		return m.dragText(msg.Mouse()), nil
	case tea.MouseReleaseMsg:
		if m.frame.Held() {
			return m.endFrame()
		}
		return m.endText()
	}
	return m, nil
}

// planLeft is the column the plan pane starts at.
func (m Model) planLeft() int {
	if m.narrow() {
		return 0
	}
	return m.leftWidth()
}

// inPane is which pane is drawn at column x, when a row of the panes is
// clicked.
func (m Model) inPane(x int) pane {
	if m.narrow() {
		return m.focus
	}
	if x >= m.leftWidth() {
		return panePlan
	}
	return paneOverview
}

// wheel scrolls the pane the pointer is over, whichever has the keyboard.
func (m Model) wheel(msg tea.MouseWheelMsg) (Model, tea.Cmd) {
	if msg.Y < m.topRows() || msg.Y >= m.height-footerRows {
		return m, nil
	}
	var cmd tea.Cmd
	if m.inPane(msg.X) == panePlan {
		m.planView, cmd = m.planView.Update(msg)
		return m, cmd
	}
	m.overviewView, cmd = m.overviewView.Update(msg)
	return m, cmd
}

// click handles a left click at mouse.
func (m Model) click(mouse tea.Mouse) (Model, tea.Cmd) {
	if m.width == 0 {
		return m, nil
	}
	m.clearText()
	if m.approving || m.approvingDesign {
		return m.beginFrame(mouse), nil
	}
	if m.confirming {
		return m.clickConfirm(mouse)
	}
	if m.askingReason {
		// A click keeps the plan, as any key but a reason does.
		m.askingReason, m.status = false, ""
		return m, nil
	}
	if m.quitting {
		m.quitting, m.status = false, ""
	}
	// A comment being written keeps the screen until it is saved or
	// cancelled: a click elsewhere would otherwise throw it away.
	if m.commenting {
		return m.beginFrame(mouse), nil
	}
	switch {
	case mouse.Y == 0:
		return m.beginFrame(mouse), nil
	case m.narrow() && mouse.Y == headerRows+stripRows:
		return m.clickTab(mouse.X)
	case mouse.Y >= m.height-footerRows:
		// The key hints and buttons are controls; a status or the
		// waiting line is text.
		if m.status != "" || m.moving != nil {
			return m.beginFrame(mouse), nil
		}
		return m.clickBar(mouse)
	case mouse.Y < m.topRows():
		return m.beginFrame(mouse), nil
	}
	var cmd tea.Cmd
	switch {
	case m.inPane(mouse.X) == panePlan:
		m, cmd = m.clickPlan(mouse)
	case m.focus != paneOverview:
		m, cmd = m.focusOn(paneOverview)
	}
	// The press may also begin a selection of text, if it is dragged.
	m = m.beginText(mouse)
	if !m.text.drag.Held() && !mouse.Mod.Contains(tea.ModShift) {
		// The press was outside the text of a pane: its title or border,
		// the plan's footer or the new plan's boxes.
		m = m.beginFrame(mouse)
	}
	return m, cmd
}

// clickTab picks the Overview or the plan from the tabs of a narrow screen.
func (m Model) clickTab(x int) (Model, tea.Cmd) {
	for i, s := range m.tabSpans() {
		switch {
		case !s.has(x) || i == m.narrowTab():
		case i == narrowOverview:
			return m.focusOn(paneOverview)
		default:
			return m.focusOn(panePlan)
		}
	}
	return m, nil
}

// clickPlan focuses the plan and puts the cursor on the block clicked. A
// shift-click selects from the cursor to the block, and a second click on a
// block opens its comment.
func (m Model) clickPlan(mouse tea.Mouse) (Model, tea.Cmd) {
	var cmd tea.Cmd
	if m.focus != panePlan {
		m, cmd = m.focusOn(panePlan)
	}
	stop := m.stopAt(mouse.Y)
	if stop < 0 {
		return m, cmd
	}
	now := time.Now()
	double := m.lastClick != nil && m.lastClick.stop == stop && now.Sub(m.lastClick.at) < doubleClick
	m.lastClick = &lastClick{stop: stop, at: now}

	switch {
	case mouse.Mod.Contains(tea.ModShift) && stop < len(m.blocks) && m.cursor < len(m.blocks):
		if m.anchor < 0 {
			m.anchor = m.cursor
		}
		m.moveCursor(stop)
		return m, cmd
	case double:
		m.anchor = -1
		m.moveCursor(stop)
		m.lastClick = nil
		if !m.keys().Comment.Enabled() {
			return m, cmd
		}
		return m, tea.Batch(cmd, m.openCommentEditor())
	}
	m.anchor = -1
	m.moveCursor(stop)
	return m, cmd
}

// stopAt is the plan's stop drawn at screen row y, or -1 when that row is not
// in the plan's view. The rows between two blocks belong to the block above.
func (m Model) stopAt(y int) int {
	top := m.topRows() + 1 + padY
	if y < top || y >= top+m.planView.Height() || len(m.blockTop) == 0 {
		return -1
	}
	line := y - top + m.planView.YOffset()
	at := -1
	for i := range m.blockTop {
		if m.blockTop[i] <= line {
			at = i
		}
	}
	return at
}

// clickBar presses the action bar's main button when it is the one clicked.
func (m Model) clickBar(mouse tea.Mouse) (Model, tea.Cmd) {
	if mouse.Y != m.height-footerRows+1 {
		return m, nil
	}
	main, right := m.barRight()
	if main == "" {
		return m, nil
	}
	inner := m.width - borderSize - 2
	// The bar's text starts after its border and padding, and the buttons
	// are set against its right edge.
	left := 2 + inner - lipgloss.Width(right)
	if mouse.X < left || mouse.X >= left+lipgloss.Width(main) {
		return m, nil
	}
	if len(queuedComments(m.comments)) > 0 {
		return m.deliver()
	}
	return m.askToApprove(), nil
}

// confirmYesAt is where the question's yes is drawn in text, the status
// without its styling: the y of the hint the question ends with, with its
// brackets when it is the default.
func confirmYesAt(text string, defaultYes bool) (left, width int) {
	hint := ui.ConfirmHint(defaultYes)
	start := len(text) - len(hint)
	if start < 0 || !strings.HasSuffix(text, hint) {
		return -1, 0
	}
	yes := strings.SplitN(hint, "/", 2)[0] // the yes half of the hint
	return ansi.StringWidth(text[:start]), ansi.StringWidth(yes)
}

// clickConfirm answers the question in the status bar: a click on the
// yes of its hint says yes, and a click anywhere else says no.
func (m Model) clickConfirm(mouse tea.Mouse) (Model, tea.Cmd) {
	left, width := confirmYesAt(ansi.Strip(m.status), m.confirmDefault)
	if mouse.Y != m.height-footerRows+1 || left < 0 || mouse.X < 2+left || mouse.X >= 2+left+width {
		m.declineConfirm()
		return m, nil
	}
	m.confirming, m.status = false, ""
	return m.answerYes()
}
