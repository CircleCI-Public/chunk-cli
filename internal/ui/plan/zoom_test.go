package plan

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

var (
	ctrlX = tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl}
	ctrlC = tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
)

func testZoomsAlone(t *testing.T, focus pane) {
	t.Helper()
	m, _ := planned(t, 120, 40, twoParts)
	m, _ = m.focusOn(focus)
	before := ansi.Strip(m.Content())
	beforeRows := strings.Split(before, "\n")
	paneWidth := m.planWidth()
	if focus == paneOverview {
		paneWidth = m.leftWidth()
	}

	m = drive(t, m, ctrlX)
	assert.Check(t, m.Zoomed())
	got := ansi.Strip(m.Content())
	rows := strings.Split(got, "\n")

	// The Overview's own timeline is drawn with │, so only the plan is
	// checked for it.
	chrome := "╭▌"
	if focus == panePlan {
		chrome += "│"
	}
	assert.Check(t, !strings.ContainsAny(got, chrome), "chrome in fullscreen:\n%s", got)
	for _, r := range []string{beforeRows[0], beforeRows[len(beforeRows)-1]} {
		r = strings.TrimSpace(r)
		assert.Check(t, r == "" || !strings.Contains(got, r), "%q still shows:\n%s", r, got)
	}
	assert.Check(t, cmp.Len(rows, 40))
	assert.Check(t, cmp.Contains(rows[len(rows)-1], "leave full screen"))
	atZero, widest := false, 0
	for _, l := range rows[:len(rows)-1] {
		if l != "" && l[0] != ' ' {
			atZero = true
		}
		widest = max(widest, ansi.StringWidth(l))
	}
	assert.Check(t, atZero, "no line starts at column 0:\n%s", got)
	assert.Check(t, widest > paneWidth, "widest line %d, pane %d:\n%s", widest, paneWidth, got)

	m = drive(t, m, press("esc"))
	assert.Check(t, !m.Zoomed())
	assert.Check(t, cmp.Equal(ansi.Strip(m.Content()), before))
}

func TestCtrlXShowsThePlanPaneAlone(t *testing.T) {
	t.Parallel()
	testZoomsAlone(t, panePlan)
}

func TestCtrlXShowsTheOverviewAlone(t *testing.T) {
	t.Parallel()
	testZoomsAlone(t, paneOverview)
}

func TestFullScreenKeepsWhatIsOpen(t *testing.T) {
	t.Parallel()

	t.Run("a comment being written", func(t *testing.T) {
		t.Parallel()
		m, _ := planModel(t)
		m = drive(t, m, press("tab"))
		m = drive(t, m, press("c"))
		m = typeText(t, m, "draft")
		m = drive(t, m, ctrlX)
		assert.Assert(t, m.Zoomed())
		for _, k := range []string{"q", "s", "c"} {
			var cmd tea.Cmd
			m, cmd = m.Update(press(k))
			assert.Check(t, cmd == nil, "%s returned a command", k)
			assert.Check(t, m.Zoomed())
			assert.Check(t, cmp.Equal(m.commentInput.Value(), "draft"))
		}
		m = drive(t, m, ctrlX)
		assert.Check(t, !m.Zoomed())
		assert.Check(t, m.commenting)
		assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), "draft"))
	})

	t.Run("the end-reason question", func(t *testing.T) {
		t.Parallel()
		store := newFakeStore()
		store.TextV = twoParts
		store.StateV = "build"
		m := New(context.Background(), store, "plan it")
		m = drive(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
		m = startPlan(t, m, "Plan")
		m = pressAll(t, m, "x")
		assert.Assert(t, m.askingReason)
		want := ansi.Strip(m.Content())
		m = pressAll(t, drive(t, m, ctrlX), "esc")
		assert.Check(t, !m.Zoomed())
		assert.Check(t, m.askingReason)
		assert.Check(t, cmp.Equal(ansi.Strip(m.Content()), want))
	})

	t.Run("an approve confirm", func(t *testing.T) {
		t.Parallel()
		m := New(context.Background(), approvableStore(nil), "")
		m = drive(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
		m = refreshed(t, m)
		m = drive(t, m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		assert.Assert(t, m.confirming)
		want := ansi.Strip(m.Content())
		m = drive(t, drive(t, m, ctrlX), press("esc"))
		assert.Check(t, !m.Zoomed())
		assert.Check(t, m.confirming)
		assert.Check(t, cmp.Equal(ansi.Strip(m.Content()), want))
	})

	t.Run("a design confirm", func(t *testing.T) {
		t.Parallel()
		store := newFakeStore()
		store.TextV = "# Plan\n\n## 1. Outcome\n\nThe flag exists.\n\n## 5. Units\n"
		store.setEvents("address-comments", "approve-for-units", "approve-for-building", "end")
		store.setRequired("approve-for-units")
		m := New(context.Background(), store, "do it")
		m = drive(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
		m = startPlan(t, m, "Plan")
		m = drive(t, m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		assert.Assert(t, m.confirming)
		want := ansi.Strip(m.Content())
		m = drive(t, drive(t, m, ctrlX), ctrlX)
		assert.Check(t, !m.Zoomed())
		assert.Check(t, m.confirming)
		assert.Check(t, cmp.Equal(ansi.Strip(m.Content()), want))
	})

	t.Run("a shift selection", func(t *testing.T) {
		t.Parallel()
		m, _ := planModel(t)
		m = drive(t, m, press("tab"))
		m = pressAll(t, m, "down", "shift+down")
		assert.Assert(t, m.anchor >= 0)
		anchor, cursor := m.anchor, m.cursor
		m = pressAll(t, drive(t, m, ctrlX), "esc")
		assert.Check(t, !m.Zoomed())
		assert.Check(t, cmp.Equal(m.anchor, anchor))
		assert.Check(t, cmp.Equal(m.cursor, cursor))
	})

	t.Run("the new-plan form", func(t *testing.T) {
		t.Parallel()
		m := New(context.Background(), newFakeStore(), "")
		m = drive(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
		m = typeText(t, m, "My title")
		assert.Assert(t, cmp.Equal(m.titleInput.Value(), "My title"))
		want := ansi.Strip(m.Content())
		m = drive(t, m, ctrlX)
		assert.Assert(t, m.Zoomed())
		m = typeText(t, m, "zzz")
		m = drive(t, m, press("esc"))
		assert.Check(t, !m.Zoomed())
		assert.Check(t, cmp.Equal(m.titleInput.Value(), "My title"))
		assert.Check(t, cmp.Equal(ansi.Strip(m.Content()), want))
	})
}

func TestFullScreenScrolls(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	b.WriteString("## 1. Outcome\n\n")
	for i := range 120 {
		fmt.Fprintf(&b, "line number %d\n\n", i)
	}
	m, _ := planned(t, 120, 40, b.String())
	m, _ = m.focusOn(panePlan)
	m = drive(t, m, press("down"))
	m.planView.SetYOffset(5)
	before := ansi.Strip(m.Content())
	y := m.planView.YOffset()

	m = drive(t, m, ctrlX)
	top := ansi.Strip(m.Content())
	m = drive(t, m, tea.KeyPressMsg{Code: tea.KeyPgDown})
	assert.Check(t, ansi.Strip(m.Content()) != top, "pgdown did not scroll")
	m = drive(t, m, press("esc"))
	assert.Check(t, cmp.Equal(m.planView.YOffset(), y))
	assert.Check(t, cmp.Equal(ansi.Strip(m.Content()), before))
}

func TestFullScreenOnATinyTerminal(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 120, 2, twoParts)
	assert.Check(t, func() (ok bool) {
		defer func() { ok = recover() == nil }()
		m = drive(t, m, ctrlX)
		_ = m.Content()
		return true
	}())
	assert.Check(t, m.Zoomed())
	assert.Check(t, !strings.Contains(ansi.Strip(m.Content()), "leave full screen"))
}

func TestCtrlCInFullScreenQuits(t *testing.T) {
	t.Parallel()
	m, _ := planModel(t)
	m = drive(t, m, ctrlX)
	assert.Assert(t, m.Zoomed())
	m, cmd := m.Update(ctrlC)
	assert.Check(t, !m.Zoomed())
	_, ok := closedBy(cmd)
	assert.Check(t, ok, "ctrl+c in fullscreen did not close the screen")
}

func TestScreenMouseModeWhileZoomed(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 120, 40, twoParts)
	s := Screen{Model: m}
	assert.Check(t, cmp.Equal(s.View().MouseMode, tea.MouseModeCellMotion))
	s.Model.SetZoom(true)
	assert.Check(t, cmp.Equal(s.View().MouseMode, tea.MouseModeNone))
	s.Model.SetZoom(false)
	assert.Check(t, cmp.Equal(s.View().MouseMode, tea.MouseModeCellMotion))
}
