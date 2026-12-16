package textsel

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Frame is a selection over a whole drawn frame, in screen cells: no
// viewport and no scrolling. What is copied is cleaned of the box-drawing
// characters the frame is drawn with.
type Frame struct {
	sel  Selection
	held bool
	// bounded keeps every selected line to the cells [left, right).
	bounded     bool
	left, right int
}

// Press begins a selection at the cell (x, y).
func (f *Frame) Press(x, y int) {
	f.sel.Begin(Point{Line: y, Col: x}, 0)
	f.held = true
	f.bounded = false
}

// PressIn begins a selection at (x, y) that stays in the columns [left, right), for one column of a frame.
func (f *Frame) PressIn(x, y, left, right int) {
	f.bounded = true
	f.left, f.right = left, right
	f.sel.Begin(Point{Line: y, Col: f.clampX(x)}, left)
	f.held = true
}

// clampX keeps x in the columns of a bounded selection.
func (f Frame) clampX(x int) int {
	if !f.bounded {
		return x
	}
	return max(f.left, min(x, f.right-1))
}

// Move extends a held selection to (x, y); it is false when none is held.
func (f *Frame) Move(x, y int) bool {
	if !f.held {
		return false
	}
	f.sel.Extend(Point{Line: y, Col: f.clampX(x)})
	return true
}

// Held is whether a drag is in progress.
func (f Frame) Held() bool { return f.held }

// Clear selects nothing.
func (f *Frame) Clear() {
	f.sel.Clear()
	f.held = false
}

// Release ends the drag and is the selected text of frame, without styling,
// box-drawing characters or the spaces around each line. A line that is only
// border is dropped; a blank line stays. It clears the selection when
// nothing is selected.
func (f *Frame) Release(frame string) string {
	f.held = false
	lines := strings.Split(frame, "\n")
	f.sel.cut(len(lines) - 1)
	if f.bounded {
		for i, l := range lines {
			lines[i] = ansi.Cut(l, 0, f.right)
		}
	}
	var kept []string
	for _, l := range f.sel.Lines(lines) {
		clean := strings.TrimSpace(strings.Map(dropBorder, l))
		if clean == "" && strings.TrimSpace(l) != "" {
			continue
		}
		kept = append(kept, clean)
	}
	text := strings.Trim(strings.Join(kept, "\n"), "\n")
	if text == "" {
		f.sel.Clear()
	}
	return text
}

// Draw is frame with the selection drawn in reverse video.
func (f Frame) Draw(frame string) string {
	if f.sel.Empty() {
		return frame
	}
	lines := strings.Split(frame, "\n")
	sel := f.sel
	sel.cut(len(lines) - 1)
	if !f.bounded {
		return strings.Join(sel.Highlight(lines, 0, lipgloss.NewStyle().Reverse(true)), "\n")
	}
	style := lipgloss.NewStyle().Reverse(true)
	for i, l := range lines {
		from, to, ok := sel.span(i, min(trimmedWidth(l), f.right))
		if !ok {
			continue
		}
		lines[i] = lipgloss.StyleRanges(l, lipgloss.NewRange(from, to, style))
	}
	return strings.Join(lines, "\n")
}

// dropBorder removes the box-drawing characters.
func dropBorder(r rune) rune {
	if r >= 0x2500 && r <= 0x257F {
		return -1
	}
	return r
}
