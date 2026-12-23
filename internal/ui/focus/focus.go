// Package focus is the keys that move the keyboard between a screen's
// controls, and the step along their order.
package focus

import (
	"slices"

	"charm.land/bubbles/v2/key"
)

// Keys move to the next control, and back.
type Keys struct{ Next, Prev key.Binding }

func NewKeys() Keys {
	return Keys{
		Next: key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "next")),
		Prev: key.NewBinding(key.WithKeys("shift+tab"), key.WithHelp("shift+tab", "previous")),
	}
}

// Step is the stop after cur in stops, or before it when back, wrapping;
// wrapped is whether it went past an end. A cur not in stops steps to the
// first stop (the last when back).
func Step[T comparable](stops []T, cur T, back bool) (next T, wrapped bool) {
	if len(stops) == 0 {
		return cur, false
	}
	i := slices.Index(stops, cur)
	last := len(stops) - 1
	switch {
	case i < 0 && back:
		return stops[last], false
	case i < 0:
		return stops[0], false
	case back && i == 0:
		return stops[last], true
	case back:
		return stops[i-1], false
	case i == last:
		return stops[0], true
	}
	return stops[i+1], false
}
