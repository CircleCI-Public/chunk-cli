// Package zoom is what a pane needs to be shown fullscreen: the keys that act
// while it is, and the hint row at the bottom.
package zoom

import (
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/CircleCI-Public/chunk-cli/internal/ui/theme"
)

// Keys while a pane is fullscreen.
type Keys struct {
	Toggle, Leave, Up, Down, PageUp, PageDown, HalfUp, HalfDown, Top, Bottom key.Binding
}

// NewKeys returns the bindings.
func NewKeys() Keys {
	return Keys{
		Toggle:   key.NewBinding(key.WithKeys("ctrl+x"), key.WithHelp("ctrl+x", "full screen")),
		Leave:    key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "leave full screen")),
		Up:       key.NewBinding(key.WithKeys("up", "k")),
		Down:     key.NewBinding(key.WithKeys("down", "j")),
		PageUp:   key.NewBinding(key.WithKeys("pgup")),
		PageDown: key.NewBinding(key.WithKeys("pgdown")),
		HalfUp:   key.NewBinding(key.WithKeys("ctrl+u")),
		HalfDown: key.NewBinding(key.WithKeys("ctrl+d")),
		Top:      key.NewBinding(key.WithKeys("g", "home")),
		Bottom:   key.NewBinding(key.WithKeys("G", "end")),
	}
}

// Scroll applies a scroll key to v and reports whether msg was one.
func Scroll(k Keys, msg tea.KeyPressMsg, v *viewport.Model) bool {
	switch {
	case key.Matches(msg, k.Up):
		v.ScrollUp(1)
	case key.Matches(msg, k.Down):
		v.ScrollDown(1)
	case key.Matches(msg, k.PageUp):
		v.PageUp()
	case key.Matches(msg, k.PageDown):
		v.PageDown()
	case key.Matches(msg, k.HalfUp):
		v.HalfPageUp()
	case key.Matches(msg, k.HalfDown):
		v.HalfPageDown()
	case key.Matches(msg, k.Top):
		v.GotoTop()
	case key.Matches(msg, k.Bottom):
		v.GotoBottom()
	default:
		return false
	}
	return true
}

// Rows is how many rows the hint takes on a screen h tall.
func Rows(h int) int {
	if h < 3 {
		return 0
	}
	return 1
}

// Hint is the dim bottom row, truncated to width.
func Hint(s theme.Styles, width int) string {
	if width <= 0 {
		return ""
	}
	return s.Dim.Render(ansi.Truncate("ctrl+x/esc leave full screen · ↑↓ pgup pgdn scroll", width, ""))
}
