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

// newForm is a new plan's screen, the keyboard on its form.
func newForm(t *testing.T, width, height int) Model {
	t.Helper()
	m := New(context.Background(), newFakeStore(), "")
	return drive(t, m, tea.WindowSizeMsg{Width: width, Height: height})
}

// formRows is the screen as text, each row's trailing spaces trimmed:
// the form's values are padded to the screen's width.
func formRows(m Model) string {
	rows := strings.Split(ansi.Strip(m.Content()), "\n")
	for i, r := range rows {
		rows[i] = strings.TrimRight(r, " ")
	}
	return strings.Join(rows, "\n")
}

func TestCtrlXShowsTheNewPlanForm(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		width, height int
	}{
		{
			name:   "wide",
			width:  120,
			height: 40,
		},
		{
			// Below narrowBelow: one pane at a time.
			name:   "narrow",
			width:  80,
			height: 40,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := newForm(t, tc.width, tc.height)
			m = typeText(t, m, "Fix login")
			m = drive(t, m, press("enter")) // Title to Factory
			m = drive(t, m, press("enter")) // Factory to Request
			m = typeText(t, m, "The login page 500s")
			before := ansi.Strip(m.Content())

			m = drive(t, m, ctrlX)
			assert.Assert(t, m.Zoomed())
			got := formRows(m)
			rows := strings.Split(got, "\n")
			assert.Check(t, cmp.Len(rows, tc.height))
			assert.Check(t, cmp.Contains(rows[len(rows)-1], "leave full screen"))
			assert.Check(t, !strings.ContainsAny(got, "╭▌"), "chrome in fullscreen:\n%s", got)
			for _, want := range []string{"Title\nFix login\n", "Factory\nOrg default\n", "Request\nThe login page 500s"} {
				assert.Check(t, cmp.Contains(got, want))
			}

			// Read-only: typing changes nothing.
			m = typeText(t, m, "xq")
			assert.Check(t, m.Zoomed())
			assert.Check(t, cmp.Equal(m.input.Value(), "The login page 500s"))

			m = drive(t, m, press("esc"))
			assert.Check(t, !m.Zoomed())
			assert.Check(t, cmp.Equal(m.field, fieldRequest))
			assert.Check(t, cmp.Equal(ansi.Strip(m.Content()), before))
		})
	}
}

func TestCtrlXOnAnEmptyNewPlanFormIsNotBlank(t *testing.T) {
	t.Parallel()
	m := drive(t, newForm(t, 120, 40), ctrlX)
	got := formRows(m)
	for _, want := range []string{"Title\n", "Factory\nOrg default\n", "Request"} {
		assert.Check(t, cmp.Contains(got, want))
	}
	// Empty fields show no placeholder, so a copy takes only what was typed.
	assert.Check(t, !strings.Contains(got, titlePlaceholder))
	assert.Check(t, !strings.Contains(got, requestPlaceholder))
}

func TestNewPlanFormInFullScreenScrolls(t *testing.T) {
	t.Parallel()
	m := newForm(t, 120, 20)
	// Short lines keep the request under the textarea's character limit.
	lines := make([]string, 40)
	for i := range lines {
		lines[i] = fmt.Sprintf("r%d", i)
	}
	m.input.SetValue(strings.Join(lines, "\n"))
	before := ansi.Strip(m.Content())

	m = drive(t, m, ctrlX)
	end := formRows(m)
	// It opens at the end, where the typing was.
	assert.Check(t, cmp.Contains(end, "\nr39\n"), "not at the end:\n%s", end)
	assert.Check(t, !strings.Contains(end, "Title\n"))
	m = drive(t, m, tea.KeyPressMsg{Code: tea.KeyPgUp})
	assert.Check(t, formRows(m) != end, "pgup did not scroll")
	m = drive(t, m, press("esc"))
	assert.Check(t, cmp.Equal(ansi.Strip(m.Content()), before))
}

// A create still under way when full screen opens shows above the form,
// and once it lands full screen shows the created plan's Overview.
func TestNewPlanFormInFullScreenWhileCreating(t *testing.T) {
	t.Parallel()
	m := newForm(t, 120, 40)
	m.titleInput.SetValue("Fix login")
	m.input.SetValue("The login page 500s")
	m = pressAll(t, m, "enter") // Title to Request: no factory is listed
	var create tea.Cmd
	m, create = quiet(m).Update(press("enter")) // sends; the create is held
	assert.Assert(t, m.creating)

	m = drive(t, m, ctrlX)
	got := formRows(m)
	creating, title := strings.Index(got, "Creating the plan…"), strings.Index(got, "Title\nFix login")
	assert.Check(t, creating >= 0 && title > creating, "spinner not above the form:\n%s", got)

	for _, msg := range run(t, create) {
		m = drive(t, m, msg)
	}
	assert.Assert(t, m.created)
	assert.Check(t, m.Zoomed())
	got = formRows(m)
	assert.Check(t, !strings.Contains(got, "Factory\nOrg default"), "form still shows:\n%s", got)
	m = drive(t, m, press("esc"))
	assert.Check(t, !m.Zoomed())
	assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), "Overview"))
}

func TestNewPlanFormInFullScreenWrapsALongTitle(t *testing.T) {
	t.Parallel()
	m := newForm(t, 120, 40)
	title := strings.Repeat("word ", 40) + "END" // wider than 120 cells
	m.titleInput.SetValue(title)
	m = drive(t, m, ctrlX)
	got := ansi.Strip(m.Content())
	assert.Check(t, cmp.Contains(got, "END"), "title cut off:\n%s", got)
	for _, l := range strings.Split(got, "\n") {
		assert.Check(t, ansi.StringWidth(l) <= 120, "row wider than the screen: %q", l)
	}
}
