package zoom_test

import (
	"fmt"
	"strings"
	"testing"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/ui/theme"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/zoom"
)

func press(s string) tea.KeyPressMsg {
	switch s {
	case "pgdown":
		return tea.KeyPressMsg{Code: tea.KeyPgDown}
	case "pgup":
		return tea.KeyPressMsg{Code: tea.KeyPgUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "end":
		return tea.KeyPressMsg{Code: tea.KeyEnd}
	case "home":
		return tea.KeyPressMsg{Code: tea.KeyHome}
	case "ctrl+d":
		return tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}
	case "ctrl+u":
		return tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
	case "G":
		return tea.KeyPressMsg{Code: 'G', Text: "G"}
	}
	r := []rune(s)[0]
	return tea.KeyPressMsg{Code: r, Text: s}
}

func TestRows(t *testing.T) {
	assert.Check(t, cmp.Equal(zoom.Rows(40), 1))
	assert.Check(t, cmp.Equal(zoom.Rows(3), 1))
	assert.Check(t, cmp.Equal(zoom.Rows(2), 0))
	assert.Check(t, cmp.Equal(zoom.Rows(0), 0))
}

func TestHintTruncates(t *testing.T) {
	st := theme.New(true)
	assert.Check(t, cmp.Equal(ansi.Strip(zoom.Hint(st, 200)), "ctrl+x/esc leave full screen · ↑↓ pgup pgdn scroll"))
	assert.Check(t, ansi.StringWidth(zoom.Hint(st, 20)) <= 20)
	assert.Check(t, cmp.Equal(zoom.Hint(st, 0), ""))
}

func TestScroll(t *testing.T) {
	k := zoom.NewKeys()
	lines := make([]string, 100)
	for i := range lines {
		lines[i] = fmt.Sprint("line ", i)
	}
	v := viewport.New(viewport.WithWidth(20), viewport.WithHeight(10))
	v.SetContent(strings.Join(lines, "\n"))

	ok := zoom.Scroll(k, press("pgdown"), &v)
	assert.Check(t, ok)
	assert.Check(t, cmp.Equal(v.YOffset(), 10))
	ok = zoom.Scroll(k, press("pgup"), &v)
	assert.Check(t, ok)
	assert.Check(t, cmp.Equal(v.YOffset(), 0))

	ok = zoom.Scroll(k, press("down"), &v)
	assert.Check(t, ok)
	assert.Check(t, cmp.Equal(v.YOffset(), 1))
	ok = zoom.Scroll(k, press("j"), &v)
	assert.Check(t, ok)
	assert.Check(t, cmp.Equal(v.YOffset(), 2))
	ok = zoom.Scroll(k, press("k"), &v)
	assert.Check(t, ok)
	ok = zoom.Scroll(k, press("up"), &v)
	assert.Check(t, ok)
	assert.Check(t, cmp.Equal(v.YOffset(), 0))

	ok = zoom.Scroll(k, press("G"), &v)
	assert.Check(t, ok)
	assert.Check(t, v.AtBottom())
	ok = zoom.Scroll(k, press("home"), &v)
	assert.Check(t, ok)
	assert.Check(t, cmp.Equal(v.YOffset(), 0))
	ok = zoom.Scroll(k, press("end"), &v)
	assert.Check(t, ok)
	assert.Check(t, v.AtBottom())
	ok = zoom.Scroll(k, press("g"), &v)
	assert.Check(t, ok)
	assert.Check(t, cmp.Equal(v.YOffset(), 0))

	ok = zoom.Scroll(k, press("ctrl+d"), &v)
	assert.Check(t, ok)
	assert.Check(t, cmp.Equal(v.YOffset(), 5))
	ok = zoom.Scroll(k, press("ctrl+u"), &v)
	assert.Check(t, ok)
	assert.Check(t, cmp.Equal(v.YOffset(), 0))

	ok = zoom.Scroll(k, press("down"), &v)
	assert.Check(t, ok)
	ok = zoom.Scroll(k, press("x"), &v)
	assert.Check(t, !ok)
	assert.Check(t, cmp.Equal(v.YOffset(), 1))
}
