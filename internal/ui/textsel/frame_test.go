package textsel_test

import (
	"image"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/ui/textsel"
)

const (
	columnLeft  = 13
	columnRight = 24
)

var panedBounds = image.Rect(columnLeft, 1, columnRight, 4)

func TestADragOverAFrameCopiesItsTextWithoutBorders(t *testing.T) {
	frame := "chunk plan / test        3 units\n" +
		"╭────────────────╮\n" +
		"│ hello there    │\n" +
		"╰────────────────╯"

	gapped := "first line\n" +
		"\n" +
		"╭────╮\n" +
		"second line\n" +
		"╰────╯"

	columns := "left text  │ right text\n" +
		"left more  │ right more\n" +
		"left last  │ right last"

	paned := "header row of the frame, which is wide\n" + columns + "\nfooter row of the frame, which is wide"

	columnBounds := image.Rect(columnLeft, 0, columnRight, 3)

	tests := []struct {
		name         string
		frame        string
		release      string
		bounds       image.Rectangle
		fromX, fromY int
		toX, toY     int
		want         string
	}{
		{
			name:  "header row partial",
			frame: frame,
			toX:   13,
			want:  "chunk plan / t",
		},
		{
			name:  "boxed input row",
			frame: frame,
			fromY: 1,
			toX:   17,
			toY:   3,
			want:  "hello there",
		},
		{
			name:  "blank line and border-only row inside the drag",
			frame: gapped,
			toX:   10,
			toY:   4,
			want:  "first line\n\nsecond line",
		},
		{
			name:  "press and release in the same cell",
			frame: frame,
			fromX: 3,
			toX:   3,
		},
		{
			name:    "release frame shorter than the drawn one",
			frame:   frame,
			release: strings.Join(strings.Split(frame, "\n")[:2], "\n"),
			toX:     17,
			toY:     3,
			want:    "chunk plan / test        3 units",
		},
		{
			name:  "backwards drag",
			frame: frame,
			fromX: 17,
			fromY: 3,
			toY:   1,
			want:  "hello there",
		},
		{
			name:   "drag down one column of two",
			frame:  columns,
			bounds: columnBounds,
			fromX:  columnLeft,
			toX:    columnRight - 1,
			toY:    2,
			want:   "right text\nright more\nright last",
		},
		{
			name:   "drag down one column, past its edges",
			frame:  columns,
			bounds: columnBounds,
			fromX:  columnLeft + 2,
			fromY:  2,
			toX:    0,
			want:   "right text\nright more\nrig",
		},
		{
			name:   "drag past the bottom row",
			frame:  paned,
			bounds: panedBounds,
			fromX:  columnLeft,
			fromY:  1,
			toX:    columnRight - 1,
			toY:    4,
			want:   "right text\nright more\nright last",
		},
		{
			name:   "drag far below the frame",
			frame:  paned,
			bounds: panedBounds,
			fromX:  columnLeft,
			fromY:  1,
			toX:    columnRight - 1,
			toY:    40,
			want:   "right text\nright more\nright last",
		},
		{
			name:   "drag above the top row",
			frame:  paned,
			bounds: panedBounds,
			fromX:  columnRight - 1,
			fromY:  3,
			toX:    columnLeft,
			toY:    0,
			want:   "right text\nright more\nright last",
		},
		{
			name:   "drag to a negative row",
			frame:  paned,
			bounds: panedBounds,
			fromX:  columnRight - 1,
			fromY:  3,
			toX:    columnLeft,
			toY:    -5,
			want:   "right text\nright more\nright last",
		},
		{
			name:  "a press outside every pane stays unbounded",
			frame: paned,
			toX:   3,
			toY:   4,
			want:  "header row of the frame, which is wide\nleft text   right text\nleft more   right more\nleft last   right last\nfoot",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			release := tc.release
			if release == "" {
				release = tc.frame
			}
			var f textsel.Frame
			if !tc.bounds.Empty() {
				f.PressIn(image.Pt(tc.fromX, tc.fromY), tc.bounds)
			} else {
				f.Press(tc.fromX, tc.fromY)
			}
			f.Move(tc.toX, tc.toY)
			got := f.Release(release)
			assert.Check(t, cmp.Equal(got, tc.want))
		})
	}
}

func TestFrameDrawHighlightsOnlyTheSelection(t *testing.T) {
	frame := "chunk plan / test        3 units\n" +
		"╭────────────────╮\n" +
		"│ hello there    │\n" +
		"╰────────────────╯"

	var f textsel.Frame
	assert.Check(t, cmp.Equal(f.Draw(frame), frame))

	f.Press(0, 0)
	assert.Check(t, f.Move(5, 0))
	drawn := f.Draw(frame)
	assert.Check(t, cmp.Contains(drawn, "\x1b[7m"))

	f.Clear()
	assert.Check(t, !strings.Contains(f.Draw(frame), "\x1b[7m"))
	assert.Check(t, !f.Held())
}

func TestFrameDrawInAColumnLeavesTheOtherUnhighlighted(t *testing.T) {
	frame := "left text  │ right text\n" +
		"left more  │ right more\n" +
		"left last  │ right last"

	var f textsel.Frame
	f.PressIn(image.Pt(columnLeft, 0), image.Rect(columnLeft, 0, columnRight, 3))
	assert.Check(t, f.Move(columnRight+5, 2))

	for i, line := range strings.Split(f.Draw(frame), "\n") {
		start := strings.Index(line, "\x1b[7m")
		assert.Assert(t, start >= 0, "row %d has no highlight", i)
		assert.Check(t, cmp.Equal(ansi.Strip(line[:start]), "left "+[]string{"text", "more", "last"}[i]+"  │ "))
		assert.Check(t, cmp.Equal(ansi.Strip(line), strings.Split(frame, "\n")[i]))
	}
}
