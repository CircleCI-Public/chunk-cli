package plan

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

func click(x, y int) tea.MouseClickMsg {
	return tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}
}

// planned is a screen of the given size showing text.
func planned(t *testing.T, width, height int, text string) (Model, *fakeStore) {
	t.Helper()
	store := newFakeStore()
	store.TextV = text
	m := New(context.Background(), store, "plan it")
	// The tests are not to touch the clipboard of the machine they run on.
	m.copyText = tea.SetClipboard
	m = drive(t, m, tea.WindowSizeMsg{Width: width, Height: height})
	return startPlan(t, m, "Plan"), store
}

// rowOf is the screen row whose text contains s.
func rowOf(t *testing.T, m Model, s string) int {
	t.Helper()
	for y, l := range strings.Split(ansi.Strip(m.Content()), "\n") {
		if strings.Contains(l, s) {
			return y
		}
	}
	t.Fatalf("no row has %q:\n%s", s, ansi.Strip(m.Content()))
	return -1
}

func TestClickingAPaneGivesItTheKeyboard(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 140, 40, twoParts)
	assert.Assert(t, cmp.Equal(m.focus, paneOverview), "the Overview should start with the keyboard")
	m = drive(t, m, click(m.planLeft()+10, 10+stripRows))
	assert.Check(t, cmp.Equal(m.focus, panePlan), "clicking the plan did not focus it")
	m = drive(t, m, click(5, 10+stripRows))
	assert.Check(t, cmp.Equal(m.focus, paneOverview), "clicking the Overview did not focus it")
}

func TestClickingABlockMovesTheCursorToIt(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 140, 40, twoParts)
	m = drive(t, m, click(m.planLeft()+10, rowOf(t, m, "DESIGN")))
	assert.Check(t, cmp.Equal(m.focus, panePlan))
	assert.Check(t, cmp.Equal(m.cursor, 2))
}

func TestShiftClickSelectsFromTheCursor(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 140, 40, twoParts)
	m = drive(t, m, click(m.planLeft()+10, rowOf(t, m, "OUTCOME")))
	shift := click(m.planLeft()+10, rowOf(t, m, "DESIGN"))
	shift.Mod = tea.ModShift
	m = drive(t, m, shift)
	lo, hi := m.selection()
	assert.Check(t, m.selecting())
	assert.Check(t, cmp.Equal(lo, 0))
	assert.Check(t, cmp.Equal(hi, 2))
}

func TestDoubleClickOpensTheComment(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 140, 40, twoParts)
	y := rowOf(t, m, "The flag exists.")
	m = drive(t, m, click(m.planLeft()+10, y))
	assert.Assert(t, !m.commenting, "one click opened the editor")
	m = drive(t, m, click(m.planLeft()+10, y))
	assert.Assert(t, m.commenting, "a double click did not open the editor")
	assert.Check(t, cmp.Equal(m.cursor, 1))
	// Clicks are ignored while the comment is written.
	m = drive(t, m, click(5, 10+stripRows))
	assert.Check(t, m.commenting, "a click left the comment being written")
	assert.Check(t, cmp.Equal(m.focus, panePlan))
}

func TestClickingTheTabsSwitchesPanes(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 70, 30, twoParts)
	y := rowOf(t, m, "Overview")
	m = drive(t, m, click(5, y))
	assert.Assert(t, cmp.Equal(m.focus, paneOverview), "clicking the Overview tab left the Overview")
	m = drive(t, m, click(18, y))
	assert.Assert(t, cmp.Equal(m.focus, panePlan), "clicking the plan tab did not open the plan")
	m = drive(t, m, click(3, y))
	assert.Check(t, cmp.Equal(m.focus, paneOverview), "clicking the Overview tab did not bring the Overview back")
}

func TestClickingApproveAsksThenYesApprovesThePlan(t *testing.T) {
	t.Parallel()
	m, store := planned(t, 140, 40, "# Plan\n\n## 5. Units\n\n### Unit 1: Add the flag\n")
	store.UnitsV = []Unit{{Name: "Unit 1: Add the flag"}}
	m = refreshed(t, m)
	bar := m.height - footerRows + 1
	_, right := m.barRight()
	m = drive(t, m, click(m.width-4, bar))
	assert.Assert(t, m.confirming, "clicking Approve did not ask (right=%q)", ansi.Strip(right))
	// A click elsewhere is a no.
	n := drive(t, m, click(3, 5+stripRows))
	assert.Assert(t, !n.confirming && store.Approved == 0, "a click elsewhere did not decline")
	text := ansi.Strip(m.status)
	left, width := confirmYesAt(text, true)
	assert.Assert(t, left >= 0, "the question has no yes: %q", text)
	assert.Check(t, cmp.Equal(width, 3))
	m = drive(t, m, click(2+left+1, bar))
	assert.Check(t, cmp.Equal(store.Approved, 1))
	assert.Check(t, m.Approved)
}

// An approval that warns of unsent comments defaults to no, so its y is bare
// and found at the end of the status, not at the "Y" of "Your".
func TestClickingYesOnTheUnsentCommentsQuestion(t *testing.T) {
	t.Parallel()
	ask := func(t *testing.T) (Model, *fakeStore) {
		t.Helper()
		m, store := planned(t, 140, 40, "# Plan\n\n## 5. Units\n\n### Unit 1: Add the flag\n")
		store.UnitsV = []Unit{{Name: "Unit 1: Add the flag"}}
		m = refreshed(t, m)
		m = pressAll(t, m, "tab", "c")
		m = typeText(t, m, "too vague")
		m = drive(t, m, press("enter"))
		m = drive(t, m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		assert.Assert(t, m.confirming)
		assert.Assert(t, strings.HasSuffix(ansi.Strip(m.status), "y/[n]"), "status %q", ansi.Strip(m.status))
		return m, store
	}

	t.Run("a click on the hint's y approves", func(t *testing.T) {
		t.Parallel()
		m, store := ask(t)
		text := ansi.Strip(m.status)
		left, width := confirmYesAt(text, false)
		assert.Assert(t, left >= 0)
		assert.Check(t, cmp.Equal(width, 1))
		m = drive(t, m, click(2+left, m.height-footerRows+1))
		assert.Check(t, cmp.Equal(store.Approved, 1))
	})

	t.Run("a click on the Y of Your does not", func(t *testing.T) {
		t.Parallel()
		m, store := ask(t)
		m = drive(t, m, click(2, m.height-footerRows+1))
		assert.Check(t, !m.confirming)
		assert.Check(t, cmp.Equal(store.Approved, 0))
	})
}

func TestAClickThatMissesClearsPendingStart(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	store.Existing = true
	store.TextV = "# Plan\n\n## 5. Units\n\n### Unit 1: Add the flag\n"
	store.StateV = "init"
	store.setWaitingOn("human")
	store.setEvents("prioritize", "end")
	store.setRequired("prioritize")
	m := New(context.Background(), store, "")
	m = drive(t, m, tea.WindowSizeMsg{Width: 140, Height: 40})
	m = refreshed(t, m)
	m = drive(t, m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	assert.Assert(t, m.pendingStart)
	m = drive(t, m, click(3, 5+stripRows))
	assert.Check(t, !m.confirming)
	assert.Check(t, !m.pendingStart)
}

func TestClickingSaveCommentsSavesThem(t *testing.T) {
	t.Parallel()
	m, store := planned(t, 140, 40, twoParts)
	m = drive(t, m, press("tab"))
	m = drive(t, m, press("c"))
	m = typeText(t, m, "tighten this")
	m = drive(t, m, press("enter"))
	// The button is set against the bar's right edge, with a hint beside it.
	main, right := m.barRight()
	left := 2 + m.width - borderSize - 2 - lipgloss.Width(right)
	assert.Assert(t, strings.Contains(ansi.Strip(main), "Save 1 comment"), "the bar offers %q", ansi.Strip(main))
	m = drive(t, m, click(left+1, m.height-footerRows+1))
	assert.Check(t, cmp.Len(store.Added, 1))
	assert.Check(t, cmp.Len(queuedComments(m.comments), 0))
}

func TestWheelScrollsThePaneUnderThePointer(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 140, 20, longPlan())
	// The Overview has the keyboard, but the pointer is over the plan.
	m = drive(t, m, tea.MouseWheelMsg{X: m.planLeft() + 10, Y: 8 + stripRows, Button: tea.MouseWheelDown})
	assert.Check(t, m.planView.YOffset() != 0, "the wheel over the plan did not scroll it")
	assert.Check(t, cmp.Equal(m.focus, paneOverview), "scrolling took the keyboard")
}

// A click on the right pane's title gives the plan the keyboard, as a click
// anywhere in it does, and both panes keep showing what they showed.
func TestClickingTheRightPanesTitleSwitchesNothing(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 140, 40, twoParts)
	before := ansi.Strip(m.Content())
	assert.Assert(t, cmp.Contains(before, "Plan"))
	m = drive(t, m, click(m.planLeft()+4, m.topRows()))
	after := ansi.Strip(m.Content())
	assert.Check(t, cmp.Contains(after, "DESIGN"), "a click on the title hid the plan")
	assert.Check(t, cmp.Contains(after, "ACTIVITY"), "a click on the title took the Overview away")
	assert.Check(t, cmp.Equal(m.focus, panePlan), "a click in the plan pane did not give it the keyboard")
}

// A narrow screen's tab row picks the Overview or the plan, with the strip
// one row tall.
func TestClickingANarrowTabPicksAPane(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 70, 30, twoParts)
	y := headerRows + stripRows
	spans := m.tabSpans()
	assert.Assert(t, cmp.Len(spans, 2))
	assert.Check(t, cmp.Contains(ansi.Strip(strings.Split(m.Content(), "\n")[y]), "Overview"))
	m = drive(t, m, click(spans[narrowPlan].start+1, y))
	assert.Check(t, cmp.Equal(m.focus, panePlan))
	m = drive(t, m, click(m.tabSpans()[narrowOverview].start+1, y))
	assert.Check(t, cmp.Equal(m.focus, paneOverview))
}
