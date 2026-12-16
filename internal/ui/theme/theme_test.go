package theme

import (
	"image/color"
	"reflect"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

func TestNewUsesTheTerminalPalette(t *testing.T) {
	for _, tc := range []struct {
		dark                                    bool
		brand, accentFg, accentBg, muted, field string
	}{
		{
			dark:     false,
			brand:    "4",
			accentFg: "15",
			accentBg: "4",
			muted:    "8",
			field:    "7",
		},
		{
			dark:     true,
			brand:    "3",
			accentFg: "0",
			accentBg: "3",
			muted:    "7",
			field:    "0",
		},
	} {
		st := New(tc.dark)
		assert.Check(t, cmp.Equal(st.Brand.GetForeground(), lipgloss.Color(tc.brand)), "dark=%v Brand", tc.dark)
		assert.Check(t, cmp.Equal(st.Accent.GetForeground(), lipgloss.Color(tc.accentFg)), "dark=%v Accent fg", tc.dark)
		assert.Check(t, cmp.Equal(st.Accent.GetBackground(), lipgloss.Color(tc.accentBg)), "dark=%v Accent bg", tc.dark)
		assert.Check(t, cmp.Equal(st.Muted.GetForeground(), lipgloss.Color(tc.muted)), "dark=%v Muted", tc.dark)
		assert.Check(t, cmp.Equal(st.Field.GetBackground(), lipgloss.Color(tc.field)), "dark=%v Field bg", tc.dark)
		wantLogo := Navy
		if tc.dark {
			wantLogo = Yellow
		}
		assert.Check(t, cmp.Equal(st.Logo.GetForeground(), wantLogo), "dark=%v Logo", tc.dark)
		// Every style, whatever its name, uses only ANSI 0-15 or no colour.
		v := reflect.ValueOf(st)
		for i := range v.NumField() {
			if v.Type().Field(i).Name == "Logo" {
				continue
			}
			s, ok := v.Field(i).Interface().(lipgloss.Style)
			if !ok {
				continue
			}
			for _, c := range []color.Color{s.GetForeground(), s.GetBackground()} {
				_, basic := c.(ansi.BasicColor)
				_, none := c.(lipgloss.NoColor)
				assert.Check(t, basic || none, "dark=%v %s uses %T %v", tc.dark, v.Type().Field(i).Name, c, c)
			}
		}
	}
}

func TestPane(t *testing.T) {
	st := New(true)

	top := func(w int, title string) string {
		out := st.Pane(true, w, 4, title, strings.Join(bodyLines(w-2, 2), "\n"))
		return ansi.Strip(strings.Split(out, "\n")[0])
	}
	assert.Check(t, cmp.Equal(top(13, "title"), "╭─ title ───╮"), "fitting title")
	// A title wider than the edge is clipped so the line stays w wide and keeps its corner.
	long := top(13, "a very long title that cannot fit")
	assert.Check(t, cmp.Equal(lipgloss.Width(long), 13), "long title: %q", long)
	assert.Check(t, strings.HasSuffix(long, "─╮"), "long title: %q", long)
	// Fewer than 5 columns inside the corners: no title.
	for _, w := range []int{3, 4, 5, 6} {
		plain := "╭" + strings.Repeat("─", w-2) + "╮"
		assert.Check(t, cmp.Equal(top(w, "title"), plain), "w=%d: want a plain edge", w)
	}
	assert.Check(t, cmp.Equal(top(13, ""), "╭"+strings.Repeat("─", 11)+"╮"), "empty title: want a plain edge")
	for _, dims := range []struct {
		w int
		h int
	}{
		{
			w: 7,
			h: 4,
		},
		{
			w: 8,
			h: 4,
		},
		{
			w: 9,
			h: 4,
		},
		{
			w: 13,
			h: 4,
		},
		{
			w: 22,
			h: 4,
		},
		{
			w: 20,
			h: 6,
		},
		{
			w: 30,
			h: 10,
		},
		{
			w: 10,
			h: 5,
		},
	} {
		body := strings.Join(bodyLines(dims.w-2, dims.h-2), "\n")
		out := st.Pane(true, dims.w, dims.h, "title", body)
		lines := strings.Split(out, "\n")
		assert.Check(t, cmp.Equal(len(lines), dims.h), "w=%d h=%d: line count", dims.w, dims.h)
		for i, l := range lines {
			assert.Check(t, cmp.Equal(lipgloss.Width(l), dims.w), "w=%d h=%d: line %d width: %q", dims.w, dims.h, i, l)
		}
	}

	body := strings.Repeat("x", 18)
	out := st.Pane(true, 20, 6, "title", body+"\n"+strings.Join(bodyLines(18, 3), "\n"))
	lines := strings.Split(out, "\n")
	assert.Check(t, cmp.Equal(ansi.Strip(lines[1]), "│"+body+"│"), "a body line exactly w-2 wide was rewrapped: %q", lines[1])

	got := ansi.Strip(strings.Split(st.Pane(true, 20, 6, "title", strings.Join(bodyLines(18, 4), "\n")), "\n")[0])
	assert.Check(t, cmp.Equal(got, "╭─ title ──────────╮"), "stripped title line")

	focused := st.Pane(true, 20, 6, "t", strings.Join(bodyLines(18, 4), "\n"))
	unfocused := st.Pane(false, 20, 6, "t", strings.Join(bodyLines(18, 4), "\n"))
	// The compositor re-encodes a cell's style, so compare the colour: the
	// line starts with the border's SGR parameter, then ╭.
	for _, c := range []struct {
		name string
		got  string
		edge lipgloss.Style
	}{
		{
			name: "focused",
			got:  focused,
			edge: st.Brand,
		},
		{
			name: "unfocused",
			got:  unfocused,
			edge: st.VDim,
		},
	} {
		want, _, _ := strings.Cut(c.edge.Render("╭"), "╭")
		assert.Check(t, strings.HasPrefix(c.got, want+"╭"), "%s pane does not start with its edge colour then ╭: %q", c.name, c.got)
	}
}

// bodyLines returns n lines, each exactly w cells wide.
func bodyLines(w, n int) []string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = strings.Repeat("x", w)
	}
	return lines
}

func TestLogo(t *testing.T) {
	assert.Check(t, cmp.Equal(lipgloss.Width(Logo), 30))
	assert.Check(t, cmp.Equal(len(strings.Split(Logo, "\n")), 5))
}
