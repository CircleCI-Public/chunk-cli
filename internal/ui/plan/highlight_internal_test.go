package plan

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

func TestHighlight(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		lang   string
		code   []string
		styled bool
	}{
		{
			name:   "go with a tab",
			lang:   "go",
			code:   []string{"\treturn 1"},
			styled: true,
		},
		{
			name:   "language in capitals",
			lang:   "Go",
			code:   []string{"var x int"},
			styled: true,
		},
		{
			name:   "unknown language",
			lang:   "plan",
			code:   []string{"\ta\tb"},
			styled: false,
		},
		{
			name:   "no language",
			lang:   "",
			code:   []string{"\tfunc x() {}"},
			styled: false,
		},
		{
			name:   "text",
			lang:   "text",
			code:   []string{"func x() {}"},
			styled: false,
		},
		{
			name:   "multi-line tokens",
			lang:   "go",
			code:   []string{"x := `a", "b`", "/* c", "d */"},
			styled: true,
		},
		{
			name:   "trailing blank lines",
			lang:   "go",
			code:   []string{"x := 1", "", ""},
			styled: true,
		},
		{
			name:   "empty",
			lang:   "go",
			code:   nil,
			styled: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := Model{dark: true}.highlight(tc.lang, tc.code)
			assert.Assert(t, cmp.Len(got, len(tc.code)))
			found := false
			for i, l := range got {
				assert.Check(t, cmp.Equal(ansi.Strip(l), strings.ReplaceAll(tc.code[i], "\t", "    ")))
				if strings.Contains(l, "\x1b[") {
					found = true
				}
				if tc.name == "multi-line tokens" {
					assert.Check(t, strings.Contains(l, "\x1b["), "line %d is not styled: %q", i, l)
				}
			}
			assert.Check(t, cmp.Equal(found, tc.styled))
			if tc.name == "trailing blank lines" {
				assert.Check(t, strings.Contains(got[0], "\x1b["))
				assert.Check(t, cmp.Equal(got[1], ""))
				assert.Check(t, cmp.Equal(got[2], ""))
			}
		})
	}
}

func TestCarryStyle(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{
			name: "open style is carried",
			in:   []string{"\x1b[32mabcd", "efgh", "ij\x1b[m"},
			want: []string{"\x1b[32mabcd", "\x1b[32mefgh", "\x1b[32mij\x1b[m"},
		},
		{
			name: "reset is not carried",
			in:   []string{"\x1b[32mab\x1b[m", "cd"},
			want: []string{"\x1b[32mab\x1b[m", "cd"},
		},
		{
			name: "no style",
			in:   []string{"ab", "cd"},
			want: []string{"ab", "cd"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := carryStyle(tc.in)
			assert.Check(t, cmp.DeepEqual(got, tc.want))
		})
	}
}
