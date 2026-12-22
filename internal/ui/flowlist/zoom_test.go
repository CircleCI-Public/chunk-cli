package flowlist_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/circleci"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/flowlist"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/plan"
)

var ctrlX = tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl}

// zoomRender renders a plan as 100 numbered lines, each as wide as width, so
// a test can see the width and scroll.
func zoomRender(m flowlist.Model) flowlist.Model {
	return flowlist.WithRender(m, func(s plan.Structure, width int, dark bool) []string {
		rows := make([]string, 100)
		for i := range rows {
			head := fmt.Sprintf("row%03d %s ", i, textOf(s))
			rows[i] = head + strings.Repeat("x", max(width-len(head), 0))
		}
		return rows
	})
}

var (
	zoomA = circleci.Flow{ID: "a", Title: "Alpha", State: "refine-proposal", Next: waitHuman, WaitingOn: "human"}
	zoomB = circleci.Flow{ID: "b", Title: "Beta", State: "refine-proposal", Next: waitHuman, WaitingOn: "human"}
)

func zoomDriver(t *testing.T, w, h int, list func(context.Context) ([]circleci.Flow, error)) *driver {
	d := newDriver(t, list, preview, zoomRender)
	d.send(tea.WindowSizeMsg{Width: w, Height: h})
	d.load()
	return d
}

func rowsOf(s string) []string { return strings.Split(s, "\n") }

// firstRow is the first row of the plan's text in rows.
func firstRow(rows []string) string {
	for _, r := range rows {
		if strings.HasPrefix(r, "row") {
			return r
		}
	}
	return ""
}

func TestZoomShowsThePreviewAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := zoomDriver(t, 120, 30, fixed(zoomA, zoomB))
		d.send(ctrlX)
		assert.Assert(t, d.m.Zoomed())
		d.step() // The render at the full width.
		d.send(tea.WindowSizeMsg{Width: 120, Height: 30})
		got := d.content()
		rows := rowsOf(got)
		assert.Equal(t, len(rows), 30)
		assert.Check(t, !strings.Contains(got, "Beta"), got)
		assert.Check(t, !strings.Contains(got, "delete plan"), got)
		assert.Check(t, !strings.Contains(got, "│"), got)
		assert.Check(t, firstRow(rows) != "", got)
		assert.Check(t, cmp.Contains(rows[29], "leave full screen"))
		wide := false
		for _, r := range rows {
			if strings.HasPrefix(r, "row") && len(strings.TrimRight(r, " ")) > d.m.PreviewWidthForTest()-4 {
				wide = true
			}
		}
		assert.Check(t, wide, got)
	})
}

func TestZoomScrollsWithoutChangingTheSelection(t *testing.T) {
	for _, tc := range []struct {
		name string
		keys []tea.KeyPressMsg
	}{
		{
			name: "down",
			keys: []tea.KeyPressMsg{press(tea.KeyDown)},
		},
		{
			name: "j",
			keys: []tea.KeyPressMsg{press('j')},
		},
		{
			name: "pgdown",
			keys: []tea.KeyPressMsg{{Code: tea.KeyPgDown}},
		},
		{
			name: "G",
			keys: []tea.KeyPressMsg{{Code: 'G', Text: "G"}},
		},
		{
			name: "G then g",
			keys: []tea.KeyPressMsg{{Code: 'G', Text: "G"}, press('g')},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := zoomDriver(t, 120, 30, fixed(zoomA, zoomB))
				d.send(ctrlX)
				d.step()
				d.send(tea.WindowSizeMsg{Width: 120, Height: 30})
				before := rowsOf(d.content())[0]
				for _, k := range tc.keys {
					d.send(k)
				}
				after := rowsOf(d.content())[0]
				if tc.name == "G then g" {
					assert.Check(t, cmp.Equal(after, before))
				} else {
					assert.Check(t, after != before, "first row did not change: %q", after)
				}
				// Leaving shows the first flow still selected.
				d.send(ctrlX)
				assert.Check(t, cmp.Contains(d.content(), "▶ Alpha"))
			})
		})
	}
}

func TestZoomIgnoresOtherKeysAndQuitsOnCtrlC(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := zoomDriver(t, 120, 30, fixed(zoomA, zoomB))
		d.send(ctrlX)
		_, cmd := d.m.Update(press('q'))
		assert.Check(t, cmd == nil || func() bool { _, ok := cmd().(flowlist.QuitMsg); return !ok }())
		assert.Assert(t, d.m.Zoomed())
		_, cmd = d.m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
		assert.Assert(t, cmd != nil)
		_, ok := cmd().(flowlist.QuitMsg)
		assert.Check(t, ok)
	})
}

func TestZoomLeaves(t *testing.T) {
	for _, leave := range []tea.KeyPressMsg{{Code: tea.KeyEscape}, ctrlX} {
		synctest.Test(t, func(t *testing.T) {
			d := zoomDriver(t, 120, 30, fixed(zoomA, zoomB))
			want := d.content()
			d.send(ctrlX)
			assert.Assert(t, d.m.Zoomed())
			d.send(leave)
			assert.Assert(t, !d.m.Zoomed())
			d.step() // The render back at the pane's width.
			d.send(tea.WindowSizeMsg{Width: 120, Height: 30})
			assert.Check(t, cmp.Equal(d.content(), want))
		})
	}
}

func TestZoomWithNoFlowsDoesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := zoomDriver(t, 120, 30, fixed())
		d.send(ctrlX)
		assert.Check(t, !d.m.Zoomed())
	})
}

func TestZoomIgnoredWhileDeleteQuestionIsOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := zoomDriver(t, 120, 30, fixed(zoomA, zoomB))
		d.send(press('X'))
		d.send(ctrlX)
		assert.Check(t, !d.m.Zoomed())
		d.send(press('y'))
		assert.Check(t, cmp.DeepEqual(d.next(), flowlist.DeleteMsg{ID: "a", Title: "Alpha"}))
	})
}

func TestZoomEndsWhenTheFlowGoes(t *testing.T) {
	zoomC := circleci.Flow{ID: "c", Title: "Gamma", State: "refine-proposal", Next: waitHuman, WaitingOn: "human"}
	t.Run("all flows dropped", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			flows := []circleci.Flow{zoomA, zoomB}
			d := zoomDriver(t, 120, 30, func(context.Context) ([]circleci.Flow, error) { return flows, nil })
			d.send(ctrlX)
			assert.Assert(t, d.m.Zoomed())
			flows = nil
			d.send(d.m.Refresh()())
			for i := 0; i < 5 && d.m.Zoomed(); i++ {
				d.step()
			}
			assert.Check(t, !d.m.Zoomed())
		})
	})
	t.Run("selected flow dropped while others remain", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			flows := []circleci.Flow{zoomA, zoomB, zoomC}
			d := zoomDriver(t, 120, 30, func(context.Context) ([]circleci.Flow, error) { return flows, nil })
			d.send(press(tea.KeyDown))
			d.send(ctrlX)
			assert.Assert(t, d.m.Zoomed())
			flows = []circleci.Flow{zoomA, zoomC}
			d.send(d.m.Refresh()())
			for i := 0; i < 5 && d.m.Zoomed(); i++ {
				d.step()
			}
			assert.Check(t, !d.m.Zoomed())
		})
	})
}

func TestZoomWithPreviewHiddenShowsTheFullWidth(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := zoomDriver(t, 60, 30, fixed(zoomA, zoomB))
		assert.Check(t, !strings.Contains(d.content(), "row000"))
		d.send(ctrlX)
		d.step()
		d.send(tea.WindowSizeMsg{Width: 60, Height: 30})
		rows := rowsOf(d.content())
		first := firstRow(rows)
		assert.Check(t, first != "", rows)
		assert.Check(t, cmp.Equal(len(strings.TrimRight(first, " ")), 60))
	})
}

func TestZoomOnATinyScreenDoesNotPanic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := zoomDriver(t, 120, 30, fixed(zoomA, zoomB))
		d.send(ctrlX)
		for _, h := range []int{2, 1, 0} {
			d.send(tea.WindowSizeMsg{Width: 120, Height: h})
			assert.Check(t, !strings.Contains(d.content(), "leave full screen"))
		}
	})
}
