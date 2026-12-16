package ui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

func TestSelectMovementKeys(t *testing.T) {
	text := func(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: string(r)} }
	items := []string{"a", "b", "c", "d"}
	for _, tc := range []struct {
		name   string
		items  []string
		start  int
		key    tea.KeyPressMsg
		cursor int
	}{
		{
			name:   "down",
			items:  items,
			key:    tea.KeyPressMsg{Code: tea.KeyDown},
			cursor: 1,
		},
		{
			name:   "j",
			items:  items,
			key:    text('j'),
			cursor: 1,
		},
		{
			name:   "G",
			items:  items,
			key:    text('G'),
			cursor: 3,
		},
		{
			name:   "end",
			items:  items,
			key:    tea.KeyPressMsg{Code: tea.KeyEnd},
			cursor: 3,
		},
		{
			name:  "g",
			items: items,
			start: 3,
			key:   text('g'),
		},
		{
			name:  "home",
			items: items,
			start: 3,
			key:   tea.KeyPressMsg{Code: tea.KeyHome},
		},
		{
			name:   "up",
			items:  items,
			start:  2,
			key:    tea.KeyPressMsg{Code: tea.KeyUp},
			cursor: 1,
		},
		{
			name:   "k",
			items:  items,
			start:  2,
			key:    text('k'),
			cursor: 1,
		},
		{
			name: "empty G",
			key:  text('G'),
		},
		{
			name: "empty end",
			key:  tea.KeyPressMsg{Code: tea.KeyEnd},
		},
		{
			name: "empty g",
			key:  text('g'),
		},
		{
			name: "empty home",
			key:  tea.KeyPressMsg{Code: tea.KeyHome},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := selectModel{items: tc.items, cursor: tc.start}
			next, _ := m.Update(tc.key)
			assert.Check(t, cmp.Equal(next.(selectModel).cursor, tc.cursor))
		})
	}
}
