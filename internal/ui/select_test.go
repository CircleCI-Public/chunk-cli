package ui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

func TestSelectMovementKeys(t *testing.T) {
	text := func(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: string(r)} }
	items := []string{"a", "b", "c", "d"}
	for _, tc := range []struct {
		name   string
		start  int
		key    tea.KeyPressMsg
		cursor int
	}{
		{
			name:   "down",
			key:    tea.KeyPressMsg{Code: tea.KeyDown},
			cursor: 1,
		},
		{
			name:   "j",
			key:    text('j'),
			cursor: 1,
		},
		{
			name:   "G",
			key:    text('G'),
			cursor: 3,
		},
		{
			name:   "end",
			key:    tea.KeyPressMsg{Code: tea.KeyEnd},
			cursor: 3,
		},
		{
			name:  "g",
			start: 3,
			key:   text('g'),
		},
		{
			name:  "home",
			start: 3,
			key:   tea.KeyPressMsg{Code: tea.KeyHome},
		},
		{
			name:   "up",
			start:  2,
			key:    tea.KeyPressMsg{Code: tea.KeyUp},
			cursor: 1,
		},
		{
			name:   "k",
			start:  2,
			key:    text('k'),
			cursor: 1,
		},
		{
			name:   "/ does not filter",
			start:  1,
			key:    text('/'),
			cursor: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var idx int
			f := huh.Field(selectField("Pick", items, &idx)).WithKeyMap(promptKeys())
			f.Focus()
			press := func(k tea.KeyPressMsg) {
				m, _ := f.Update(k)
				f = m.(huh.Field)
			}
			for range tc.start {
				press(tea.KeyPressMsg{Code: tea.KeyDown})
			}
			press(tc.key)
			got, _ := f.(*huh.Select[int]).Hovered()
			assert.Check(t, cmp.Equal(got, tc.cursor))
		})
	}
}

// With filtering on, `/` would open the filter and `j` would be typed into it.
func TestSelectSlashLeavesFilterOff(t *testing.T) {
	text := func(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: string(r)} }
	var idx int
	f := huh.Field(selectField("Pick", []string{"a", "b", "c", "d"}, &idx)).WithKeyMap(promptKeys())
	f.Focus()
	press := func(k tea.KeyPressMsg) {
		m, _ := f.Update(k)
		f = m.(huh.Field)
	}
	press(tea.KeyPressMsg{Code: tea.KeyDown})
	press(text('/'))
	press(text('j'))
	got, _ := f.(*huh.Select[int]).Hovered()
	assert.Check(t, cmp.Equal(got, 2))
}
