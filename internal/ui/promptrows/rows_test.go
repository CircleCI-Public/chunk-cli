package promptrows

import (
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

func TestNewStylesUseTheANSIPalette(t *testing.T) {
	for _, dark := range []bool{true, false} {
		st := NewStyles(dark)
		muted := "8"
		if dark {
			muted = "7"
		}
		for name, tc := range map[string]struct {
			got  any
			want string
		}{
			"Dim": {
				got:  st.Dim.GetForeground(),
				want: "8",
			},
			"VDim": {
				got:  st.VDim.GetForeground(),
				want: "8",
			},
			"Muted": {
				got:  st.Muted.GetForeground(),
				want: muted,
			},
		} {
			_, basic := tc.got.(ansi.BasicColor)
			assert.Check(t, basic, "dark=%v %s is %T", dark, name, tc.got)
			assert.Check(t, cmp.Equal(tc.got, any(lipgloss.Color(tc.want))), "dark=%v %s", dark, name)
		}
	}
}
