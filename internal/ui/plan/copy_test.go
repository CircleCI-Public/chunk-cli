package plan

import (
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/ui/textsel"
)

// clipboardOf is the text a command puts on the clipboard, or "" when it
// puts none.
func clipboardOf(cmd tea.Cmd) string {
	if cmd == nil {
		return ""
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			if got := clipboardOf(c); got != "" {
				return got
			}
		}
		return ""
	}
	// The message is tea's own, of an unexported type that is a string.
	if v := reflect.ValueOf(msg); v.Kind() == reflect.String {
		return v.String()
	}
	return ""
}

func motion(x, y int) tea.MouseMotionMsg {
	return tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft}
}

func release(x, y int) tea.MouseReleaseMsg {
	return tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft}
}

// dragged drags the mouse from one screen cell to another, and returns the
// screen as it is held at the end of the drag and what the release copies.
func dragged(t *testing.T, m Model, fromX, fromY, toX, toY int) (held Model, copied string) {
	t.Helper()
	m = drive(t, m, click(fromX, fromY))
	m = drive(t, m, motion(toX, toY))
	held, cmd := m.Update(release(toX, toY))
	return held, clipboardOf(cmd)
}

// planText is the screen column of the first character of the plan's text.
func planText(m Model) int { return m.planLeft() + 2 + gutterWidth }

func TestDraggingOverThePlanCopiesTheText(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 140, 40, twoParts)
	y := rowOf(t, m, "The flag exists.")
	x := planText(m)

	// "flag" is the fifth to the eighth character of the line.
	m, got := dragged(t, m, x+4, y, x+7, y)

	assert.Check(t, cmp.Equal(got, "flag"))
	assert.Check(t, cmp.Equal(ansi.Strip(m.status), "Copied 4 characters"))
}

func TestDraggingBackwardsCopiesTheSameText(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 140, 40, twoParts)
	y := rowOf(t, m, "The flag exists.")
	x := planText(m)

	_, got := dragged(t, m, x+7, y, x+4, y)

	assert.Check(t, cmp.Equal(got, "flag"))
}

func TestDraggingAcrossPlanPartsCopiesEachLine(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 140, 40, twoParts)
	from, to := rowOf(t, m, "The flag exists."), rowOf(t, m, "DESIGN")
	x := planText(m)

	_, got := dragged(t, m, x+4, from, x+5, to)

	lines := strings.Split(got, "\n")
	assert.Check(t, cmp.Equal(lines[0], "flag exists."))
	assert.Check(t, cmp.Equal(lines[len(lines)-1], "DESIGN"), "the last line should end where the drag did: %q", got)
	assert.Check(t, cmp.Contains(got, "\n\n"), "the blank line between the parts was dropped: %q", got)
}

func TestDraggingDoesNotCopyThePlansGutter(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 140, 40, twoParts)
	y := rowOf(t, m, "The flag exists.")

	// The drag starts on the cursor's gutter, left of the text.
	_, got := dragged(t, m, m.planLeft()+2, y, planText(m)+2, y)

	assert.Check(t, cmp.Equal(got, "The"))
}

func TestAClickWithoutADragCopiesNothing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		at   func(t *testing.T, m Model) (x, y int)
	}{
		{
			name: "pane",
			at:   func(t *testing.T, m Model) (int, int) { return planText(m) + 4, rowOf(t, m, "The flag exists.") },
		},
		{
			name: "header",
			at:   func(*testing.T, Model) (int, int) { return 3, 0 },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m, _ := planned(t, 140, 40, twoParts)
			x, y := tt.at(t, m)
			m, got := dragged(t, m, x, y, x, y)

			assert.Check(t, cmp.Equal(got, ""))
			assert.Check(t, cmp.Equal(m.status, ""))
			assert.Check(t, m.text.drag.Empty())
			assert.Check(t, !strings.Contains(m.Content(), "\x1b[7m"))
		})
	}
}

func TestDraggingOverTheOverviewCopiesTheTextWithoutItsCursor(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 140, 40, twoParts)
	y := rowOf(t, m, "✓ Created")
	assert.Assert(t, cmp.Contains(strings.Split(ansi.Strip(m.Content()), "\n")[y], "▶ ✓ Created"), "the cursor is not on the row")

	// The drag starts on the cursor's column, left of the text.
	_, got := dragged(t, m, 2, y, m.leftWidth()-3, y)

	assert.Check(t, strings.HasPrefix(got, "✓ Created"), "the cursor column was copied: %q", got)
	assert.Check(t, !strings.Contains(got, "▶"), "the cursor was copied: %q", got)
}

func TestTheSelectionIsDrawnOverTheText(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 140, 40, twoParts)
	y := rowOf(t, m, "The flag exists.")
	x := planText(m)

	m, _ = dragged(t, m, x+4, y, x+7, y)

	assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), "The flag exists."), "the selection changed the text")
	assert.Check(t, strings.Contains(m.Content(), "\x1b[7mflag"), "the selected text was not drawn in reverse")
}

func TestAKeyPressDropsTheSelectionAndItsNote(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		drag func(m Model) Model
	}{
		{
			name: "pane",
			drag: func(m Model) Model {
				y := rowOf(t, m, "The flag exists.")
				x := planText(m)
				m, _ = dragged(t, m, x+4, y, x+7, y)
				return m
			},
		},
		{
			name: "frame",
			drag: func(m Model) Model {
				m, _ = dragged(t, m, 1, 0, 20, 0)
				return m
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m, _ := planned(t, 140, 40, twoParts)
			m = tt.drag(m)
			assert.Assert(t, m.status != "")

			m = drive(t, m, press("tab"))

			assert.Check(t, m.text.drag.Empty())
			assert.Check(t, cmp.Equal(m.status, ""))
			assert.Check(t, !strings.Contains(m.Content(), "\x1b[7m"))
		})
	}
}

func TestAClickDropsTheSelection(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 140, 40, twoParts)
	y := rowOf(t, m, "The flag exists.")
	x := planText(m)
	m, _ = dragged(t, m, x+4, y, x+7, y)

	m = drive(t, m, click(x, y+2))

	assert.Check(t, m.text.drag.Empty())

	t.Run("a pane press after a frame drag", func(t *testing.T) {
		t.Parallel()
		m, _ := planned(t, 140, 40, twoParts)
		m, _ = dragged(t, m, 1, 0, 20, 0)
		assert.Assert(t, strings.Contains(strings.Split(m.Content(), "\n")[0], "\x1b[7m"), "the header was not highlighted")

		m = drive(t, m, click(x, y+2))

		assert.Check(t, !strings.Contains(strings.Split(m.Content(), "\n")[0], "\x1b[7m"))
	})
	t.Run("a header press after a pane drag", func(t *testing.T) {
		t.Parallel()
		m, _ := planned(t, 140, 40, twoParts)
		m, _ = dragged(t, m, x+4, y, x+7, y)
		assert.Assert(t, strings.Contains(m.Content(), "\x1b[7mflag"))

		m = drive(t, m, click(1, 0))

		assert.Check(t, m.text.drag.Empty())
		assert.Check(t, !strings.Contains(m.Content(), "\x1b[7m"))
	})
}

func TestTheCopyNoteDoesNotReplaceAStatusThatWasThere(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 140, 40, twoParts)
	m.status = warn("Wait for chunk to finish.")
	y := rowOf(t, m, "The flag exists.")
	x := planText(m)

	m = drive(t, m, click(x+4, y))
	m = drive(t, m, motion(x+7, y))
	m, cmd := m.Update(release(x+7, y))

	assert.Check(t, cmp.Equal(clipboardOf(cmd), "flag"), "the text is copied all the same")
	assert.Check(t, strings.Contains(m.status, "Wait for chunk"), "the note replaced the status: %q", m.status)
	m = drive(t, m, press("tab"))
	assert.Check(t, strings.Contains(m.status, "Wait for chunk"), "dropping the selection cleared the status")
}

func TestDraggingPastTheEdgeScrollsAndCopiesWhatCameInto(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 140, 20, longPlan())
	x := planText(m)
	top := rowOf(t, m, "OUTCOME")
	bottom := m.height - footerRows - 1
	before := m.planView.YOffset()

	m = drive(t, m, click(x, top))
	for range 25 {
		m = drive(t, m, motion(x+3, bottom+1))
	}
	_, cmd := m.Update(release(x+3, bottom+1))

	assert.Check(t, m.planView.YOffset() > before, "the drag past the bottom did not scroll the plan")
	got := clipboardOf(cmd)
	assert.Check(t, cmp.Contains(got, "OUTCOME"))
	assert.Check(t, cmp.Contains(got, "Paragraph 9 of the plan."), "text scrolled into view was not copied:\n%s", got)
}

func TestTheSelectionStaysOnItsTextWhileThePlanScrolls(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 140, 20, longPlan())
	x := planText(m)
	y := rowOf(t, m, "Paragraph 0 of the plan.")
	m, _ = dragged(t, m, x, y, x+8, y)

	m = drive(t, m, tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})

	assert.Check(t, cmp.Equal(m.selectedText(), "Paragraph"), "scrolling moved the selection off its text")
}

func TestAShiftClickDoesNotBeginASelectionOfText(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 140, 40, twoParts)
	shift := click(planText(m), rowOf(t, m, "The flag exists."))
	shift.Mod = tea.ModShift

	m = drive(t, m, shift)

	assert.Check(t, !m.text.drag.Held())
}

func TestDraggingOverTheScreensChromeCopiesItsText(t *testing.T) {
	t.Parallel()
	planFocused := func(t *testing.T) Model {
		m, _ := planned(t, 100, 30, twoParts)
		return drive(t, m, press("tab"))
	}
	tests := []struct {
		name  string
		model func(t *testing.T) Model
		// at is the text of the row the drag goes along, or "" for row 0.
		at   string
		row  int
		want string
	}{
		{
			name:  "the header",
			model: func(t *testing.T) Model { m, _ := planned(t, 100, 30, twoParts); return m },
			want:  "chunk plan",
		},
		{
			name:  "the strip",
			model: func(t *testing.T) Model { m, _ := planned(t, 100, 30, twoParts); return m },
			row:   1,
			want:  "Planning",
		},
		{
			name:  "a pane title",
			model: func(t *testing.T) Model { m, _ := planned(t, 100, 30, twoParts); return m },
			at:    "Overview",
			want:  "Overview",
		},
		{
			name:  "the plan footer",
			model: planFocused,
			at:    "c to comment",
			want:  "c to comment on the highlighted part",
		},
		{
			name: "the new plan boxes",
			model: func(t *testing.T) Model {
				m := New(t.Context(), newFakeStore(), "plan it")
				return drive(t, m, tea.WindowSizeMsg{Width: 100, Height: 30})
			},
			at:   "Title of the plan",
			want: "Title of the plan",
		},
		{
			name: "the waiting line",
			model: func(t *testing.T) Model {
				m, _ := planned(t, 100, 30, twoParts)
				m.moving = &transition{kind: movingApprove, from: m.state, since: time.Now()}
				return m
			},
			at:   "waiting for factory to start",
			want: "Plan approved · waiting for factory",
		},
		{
			name: "a press while commenting",
			model: func(t *testing.T) Model {
				m, _ := planned(t, 100, 30, twoParts)
				m.commenting = true
				return m
			},
			at:   "Overview",
			want: "Overview",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := tt.model(t)
			y := tt.row
			if tt.at != "" {
				y = rowOf(t, m, tt.at)
			}

			// The footer is the plan pane's; its border is the cell to press.
			x := 1
			if tt.name == "the plan footer" {
				x = m.planLeft()
			}
			held, copied := dragged(t, m, x, y, 98, y)

			assert.Check(t, cmp.Contains(copied, tt.want))
			assert.Check(t, cmp.Equal(held.status, textsel.Note(copied)))
			assert.Check(t, strings.Contains(held.Content(), "\x1b[7m"))
		})
	}

	t.Run("only the left button starts it", func(t *testing.T) {
		t.Parallel()
		m, _ := planned(t, 100, 30, twoParts)
		m = drive(t, m, tea.MouseClickMsg{X: 1, Y: 0, Button: tea.MouseRight})
		m = drive(t, m, tea.MouseMotionMsg{X: 50, Y: 0, Button: tea.MouseRight})
		_, cmd := m.Update(tea.MouseReleaseMsg{X: 50, Y: 0, Button: tea.MouseRight})

		assert.Check(t, cmp.Equal(clipboardOf(cmd), ""))
	})
}

func TestAFrameSelectionInAPaneStaysInItsColumns(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// from returns the screen column the press is on; the press row is the title row.
		from func(m Model) int
		to   func(m Model) int
		// toRow is the text of the row the drag ends on.
		toRow string
		// toY is the drag's end row, in place of toRow's when set.
		toY func(m Model) int
		// status is a note shown in the status row.
		status  string
		want    []string
		wantNot []string
	}{
		{
			name:    "from the plan title down the plan",
			from:    planText,
			to:      func(m Model) int { return planText(m) + 20 },
			toRow:   "The flag exists.",
			want:    []string{"The flag exists."},
			wantNot: []string{"Waiting on you"},
		},
		{
			name:    "from the Overview title right into the plan",
			from:    func(m Model) int { return 3 },
			to:      func(m Model) int { return planText(m) + 20 },
			toRow:   "",
			want:    []string{"Overview"},
			wantNot: []string{"The flag exists."},
		},
		{
			name:    "from the plan down past the footer",
			from:    planText,
			to:      func(m Model) int { return planText(m) + 20 },
			toY:     func(m Model) int { return m.height + 5 },
			status:  "Wait for chunk to finish.",
			want:    []string{"The flag exists."},
			wantNot: []string{"Wait for chunk to finish."},
		},
		{
			name:    "from the Overview title up above the header",
			from:    func(m Model) int { return 3 },
			to:      func(m Model) int { return planText(m) + 20 },
			toY:     func(m Model) int { return -3 },
			status:  "Wait for chunk to finish.",
			want:    []string{"Overview"},
			wantNot: []string{"The flag exists.", "Wait for chunk to finish."},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m, _ := planned(t, 140, 40, twoParts)
			if tt.status != "" {
				m.status = warn(tt.status)
			}
			rows := strings.Split(ansi.Strip(m.Content()), "\n")
			titleRow := rowOf(t, m, "Overview")
			toY := titleRow
			if tt.toRow != "" {
				toY = rowOf(t, m, tt.toRow)
			}
			if tt.toY != nil {
				toY = tt.toY(m)
			}
			before := m.planView.YOffset()

			held, copied := dragged(t, m, tt.from(m), titleRow, tt.to(m), toY)

			for _, w := range tt.want {
				assert.Check(t, cmp.Contains(copied, w))
			}
			for _, w := range tt.wantNot {
				assert.Check(t, !strings.Contains(copied, w), "copied %q", copied)
			}
			for _, row := range []int{0, m.height - footerRows + 1} {
				text := strings.TrimSpace(rows[row])
				if text == "" {
					continue
				}
				assert.Check(t, !strings.Contains(copied, text), "copied %q", copied)
			}
			assert.Check(t, cmp.Equal(held.planView.YOffset(), before))
		})
	}
}

func TestDraggingOverTheStatusCopiesIt(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 100, 30, twoParts)
	m.status = warn("Wait for chunk to finish.")
	y := m.height - footerRows + 1

	held, copied := dragged(t, m, 1, y, 98, y)

	assert.Check(t, cmp.Equal(copied, "Wait for chunk to finish."))
	assert.Check(t, strings.Contains(held.status, "Wait for chunk"), "the note replaced the status")
}

func TestDraggingOverTheKeyHintsSelectsNothing(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 100, 30, twoParts)
	y := m.height - footerRows + 1

	held, copied := dragged(t, m, 1, y, 60, y)

	assert.Check(t, cmp.Equal(copied, ""))
	assert.Check(t, !strings.Contains(held.Content(), "\x1b[7m"))
}

func TestResizingDropsAFrameSelection(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 100, 30, twoParts)
	m, _ = dragged(t, m, 1, 0, 20, 0)
	assert.Assert(t, strings.Contains(m.Content(), "\x1b[7m"))

	m = drive(t, m, tea.WindowSizeMsg{Width: 120, Height: 30})

	assert.Check(t, !strings.Contains(m.Content(), "\x1b[7m"))
}

func TestZoomCancelsADrag(t *testing.T) {
	t.Parallel()
	m, _ := planned(t, 140, 40, twoParts)
	y := rowOf(t, m, "The flag exists.")
	x := planText(m)
	m = drive(t, m, click(x+4, y))
	m = drive(t, m, motion(x+7, y))

	var cmd tea.Cmd
	m, cmd = m.Update(tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
	assert.Check(t, cmp.Equal(clipboardOf(cmd), ""))
	m, cmd = m.Update(tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
	assert.Check(t, cmp.Equal(clipboardOf(cmd), ""))
	assert.Check(t, cmp.Equal(m.selectedText(), ""))
	assert.Check(t, cmp.Equal(m.shown(textPlan), m.viewOf(textPlan).View()), "a selection is still drawn")
}
