package flowlist

import (
	"charm.land/bubbles/v2/key"

	"github.com/CircleCI-Public/chunk-cli/internal/planstate"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/zoom"
)

// keyMap is the flow list's keys, as its help bar shows them.
type keyMap struct {
	Up, Down, Top, Bottom, PageUp, PageDown, HalfUp, HalfDown key.Binding
	Open, Resume, New, Quit                                   key.Binding
	// Chat is the host's; it is here for its hint.
	Chat, Delete key.Binding
	// Tab is only a hint: the host acts on it.
	Tab       key.Binding
	Zoom      key.Binding
	ForceQuit key.Binding
	// Help shows every key the screen answers to, and closes that list.
	Help key.Binding
	// showKeys is whether the key list is shown in place of the panes.
	showKeys bool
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

		Tab:    key.NewBinding(key.WithKeys("tab", "shift+tab"), key.WithHelp("tab", "chat")),
		Chat:   key.NewBinding(key.WithKeys("ctrl+o"), key.WithHelp("ctrl+o", "chat")),
		Delete: key.NewBinding(key.WithKeys("X"), key.WithHelp("X", "delete plan")),

		Zoom:      zoom.NewKeys().Toggle,
		ForceQuit: key.NewBinding(key.WithKeys("ctrl+c")),
	}
	k.Help = key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "keys"))
	k.showKeys = m.showKeys
	if m.showKeys {
		k.Help.SetHelp("?", "close")
	}
	k.Help.SetEnabled(m.ask == "")
	_, selected := m.selected()
	k.Zoom.SetEnabled(selected && m.ask == "")
	k.Chat.SetEnabled(m.chatKey)
	k.Tab.SetEnabled(m.chatStop && m.ask == "" && !m.showKeys)
	k.Zoom.SetHelp("ctrl+x", "full screen preview")
	k.Delete.SetEnabled(m.deletable() && m.ask == "")
	listed := len(m.flows) > 0
	for _, b := range []*key.Binding{&k.Up, &k.Down, &k.Top, &k.Bottom, &k.PageUp, &k.PageDown, &k.HalfUp, &k.HalfDown} {
		b.SetEnabled(listed)
	}
	k.Open.SetEnabled(listed)
	k.Resume.SetEnabled(m.resume().Kind != planstate.ResumeNone)
	return k
}

// ShortHelp is the footer's hints, most useful first. Hints the footer can
// drop first come last.
func (k keyMap) ShortHelp() []key.Binding {
	if k.showKeys {
		return []key.Binding{k.Help, k.Quit}
	}
	return []key.Binding{k.New, k.Up, k.Open, k.Resume, k.Tab, k.Chat, k.Delete, k.Quit, k.Help, k.Zoom}
}

// FullHelp is every key, grouped, for the key list.
func (k keyMap) FullHelp() [][]key.Binding {
	return [][]key.Binding{
		{k.Up, k.Top, k.PageUp, k.HalfUp},
		{k.Open, k.New, k.Resume, k.Delete, k.Tab, k.Chat, k.Zoom},
		{k.Quit, k.Help},
	}
}
