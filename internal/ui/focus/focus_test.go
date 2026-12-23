package focus_test

import (
	"testing"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/ui/focus"
)

func TestStep(t *testing.T) {
	t.Parallel()
	abc := []string{"a", "b", "c"}
	for _, tc := range []struct {
		name    string
		stops   []string
		cur     string
		back    bool
		want    string
		wrapped bool
	}{
		{
			name:  "forward",
			stops: abc,
			cur:   "a",
			want:  "b",
		},
		{
			name:  "forward from the middle",
			stops: abc,
			cur:   "b",
			want:  "c",
		},
		{
			name:  "back",
			stops: abc,
			cur:   "c",
			back:  true,
			want:  "b",
		},
		{
			name:  "back from the middle",
			stops: abc,
			cur:   "b",
			back:  true,
			want:  "a",
		},
		{
			name:    "forward wraps past the last",
			stops:   abc,
			cur:     "c",
			want:    "a",
			wrapped: true,
		},
		{
			name:    "back wraps past the first",
			stops:   abc,
			cur:     "a",
			back:    true,
			want:    "c",
			wrapped: true,
		},
		{
			name:    "one stop, forward",
			stops:   []string{"a"},
			cur:     "a",
			want:    "a",
			wrapped: true,
		},
		{
			name:    "one stop, back",
			stops:   []string{"a"},
			cur:     "a",
			back:    true,
			want:    "a",
			wrapped: true,
		},
		// A control that left the ring: the next one is the first (the last when back), and nothing was passed.
		{
			name:  "cur not in stops, forward",
			stops: abc,
			cur:   "x",
			want:  "a",
		},
		{
			name:  "cur not in stops, back",
			stops: abc,
			cur:   "x",
			back:  true,
			want:  "c",
		},
		{
			name: "no stops keeps cur",
			cur:  "x",
			want: "x",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, wrapped := focus.Step(tc.stops, tc.cur, tc.back)
			assert.Check(t, cmp.Equal(got, tc.want))
			assert.Check(t, cmp.Equal(wrapped, tc.wrapped))
		})
	}
}

// Step is generic over any comparable: the screens step over their own stop types.
func TestStepOverInts(t *testing.T) {
	t.Parallel()
	got, wrapped := focus.Step([]int{4, 7}, 7, false)
	assert.Check(t, cmp.Equal(got, 4))
	assert.Check(t, wrapped)
}

func TestKeys(t *testing.T) {
	t.Parallel()
	k := focus.NewKeys()
	tab := tea.KeyPressMsg{Code: tea.KeyTab}
	shiftTab := tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	assert.Check(t, key.Matches(tab, k.Next))
	assert.Check(t, !key.Matches(tab, k.Prev))
	assert.Check(t, key.Matches(shiftTab, k.Prev))
	assert.Check(t, !key.Matches(shiftTab, k.Next))
	assert.Check(t, cmp.Equal(k.Next.Help().Key, "tab"))
	assert.Check(t, cmp.Equal(k.Prev.Help().Key, "shift+tab"))
	assert.Check(t, cmp.Equal(k.Next.Help().Desc, "next"))
	assert.Check(t, cmp.Equal(k.Prev.Help().Desc, "previous"))
}
