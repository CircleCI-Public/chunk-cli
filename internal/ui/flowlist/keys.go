package flowlist

import (
	"charm.land/bubbles/v2/key"

	"github.com/CircleCI-Public/chunk-cli/internal/planstate"
)

// keyMap is the flow list's keys, as its help bar shows them.
type keyMap struct {
	Up, Down, Top, Bottom, PageUp, PageDown, HalfUp, HalfDown key.Binding
	Open, Resume, New, Quit                                   key.Binding
	// Chat is the host's; it is here for its hint.
	Chat, Delete key.Binding
}

func (m Model) keys() keyMap {
	k := keyMap{
		Up:       key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/↓", "move")),
		Down:     key.NewBinding(key.WithKeys("down", "j")),
		Top:      key.NewBinding(key.WithKeys("g", "home"), key.WithHelp("g/G", "first/last")),
		Bottom:   key.NewBinding(key.WithKeys("G", "end")),
		PageUp:   key.NewBinding(key.WithKeys("pgup"), key.WithHelp("pgup/pgdn", "page")),
		PageDown: key.NewBinding(key.WithKeys("pgdown")),
		HalfUp:   key.NewBinding(key.WithKeys("ctrl+u"), key.WithHelp("ctrl+u/d", "half page")),
		HalfDown: key.NewBinding(key.WithKeys("ctrl+d")),
		Open:     key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "open")),
		Resume:   key.NewBinding(key.WithKeys("R"), key.WithHelp("R", "claim")),
		New:      key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "new plan")),
		Quit:     key.NewBinding(key.WithKeys("q", "ctrl+c"), key.WithHelp("q", "quit")),

		Chat:   key.NewBinding(key.WithKeys("ctrl+o"), key.WithHelp("ctrl+o", "chat")),
		Delete: key.NewBinding(key.WithKeys("X"), key.WithHelp("X", "delete plan")),
	}
	k.Chat.SetEnabled(m.chatKey)
	k.Delete.SetEnabled(m.deletable() && m.ask == "")
	listed := len(m.flows) > 0
	for _, b := range []*key.Binding{&k.Up, &k.Down, &k.Top, &k.Bottom, &k.PageUp, &k.PageDown, &k.HalfUp, &k.HalfDown} {
		b.SetEnabled(listed)
	}
	k.Open.SetEnabled(listed)
	k.Resume.SetEnabled(m.resume().Kind != planstate.ResumeNone)
	return k
}

// ShortHelp puts what starts something first, so it is the last to go on a
// narrow terminal.
func (k keyMap) ShortHelp() []key.Binding {
	return []key.Binding{k.New, k.Up, k.Open, k.Resume, k.Chat, k.Delete, k.Quit}
}

func (k keyMap) FullHelp() [][]key.Binding { return [][]key.Binding{k.ShortHelp()} }
