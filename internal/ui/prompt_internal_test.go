package ui

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

// runWith runs a field as the prompts do, but reading in and drawing on out.
func runWith(field huh.Field, in string, out io.Writer) error {
	return runForm(newForm(field).
		WithInput(strings.NewReader(in)).
		WithOutput(out).
		WithWidth(80).
		WithTimeout(3 * time.Second))
}

func TestConfirmField(t *testing.T) {
	for _, tc := range []struct {
		name   string
		preset bool
		in     string
		want   bool
		err    error
	}{
		{
			name: "y",
			in:   "y",
			want: true,
		},
		{
			name:   "n",
			preset: true,
			in:     "n",
			want:   false,
		},
		{
			name: "enter keeps default no",
			in:   "\r",
			want: false,
		},
		{
			name:   "enter keeps default yes",
			preset: true,
			in:     "\r",
			want:   true,
		},
		{
			name: "esc cancels",
			in:   "\x1b",
			err:  ErrCancelled,
		},
		{
			name: "ctrl+c cancels",
			in:   "\x03",
			err:  ErrCancelled,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := tc.preset
			err := runWith(confirmField("Replace?", &v), tc.in, io.Discard)
			if tc.err != nil {
				assert.Check(t, cmp.ErrorIs(err, tc.err))
				return
			}
			assert.NilError(t, err)
			assert.Check(t, cmp.Equal(v, tc.want))
		})
	}

	t.Run("TERM=dumb keeps the interactive prompt", func(t *testing.T) {
		t.Setenv("TERM", "dumb")
		var v bool
		err := runWith(confirmField("Replace?", &v), "\x1b", io.Discard)
		assert.Check(t, cmp.ErrorIs(err, ErrCancelled))
	})
}

// Any form error other than a cancel comes back wrapped with context.
func TestRunFormWrapsOtherErrors(t *testing.T) {
	var v string
	err := runForm(newForm(textField("Org", "", &v)).
		WithInput(strings.NewReader("")).
		WithOutput(io.Discard).
		WithTimeout(time.Millisecond))
	assert.Assert(t, err != nil)
	assert.Check(t, cmp.ErrorIs(err, huh.ErrTimeout))
	assert.Check(t, strings.HasPrefix(err.Error(), "prompt: "), "error %q lacks the prompt: prefix", err)
	assert.Check(t, !errors.Is(err, ErrCancelled))
}

func TestSelectField(t *testing.T) {
	for _, tc := range []struct {
		name  string
		items []string
		in    string
		want  int
	}{
		{
			name:  "enter takes the first",
			items: []string{"a", "b", "c"},
			in:    "\r",
			want:  0,
		},
		{
			name:  "j then enter",
			items: []string{"a", "b", "c"},
			in:    "j\r",
			want:  1,
		},
		{
			name:  "duplicate labels stay distinct",
			items: []string{"x", "x", "y"},
			in:    "j\r",
			want:  1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var idx int
			err := runWith(selectField("Pick", tc.items, &idx), tc.in, io.Discard)
			assert.NilError(t, err)
			assert.Check(t, cmp.Equal(idx, tc.want))
		})
	}
	for _, tc := range []struct {
		name string
		in   string
	}{
		{
			name: "esc cancels",
			in:   "\x1b",
		},
		{
			name: "ctrl+c cancels",
			in:   "\x03",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var idx int
			err := runWith(selectField("Pick", []string{"a", "b"}, &idx), tc.in, io.Discard)
			assert.Check(t, cmp.ErrorIs(err, ErrCancelled))
		})
	}
}

func TestMultiSelectField(t *testing.T) {
	for _, tc := range []struct {
		name    string
		checked []int
		in      string
		want    []int
		err     error
	}{
		{
			name:    "enter keeps what starts checked",
			checked: []int{0, 2},
			in:      "\r",
			want:    []int{0, 2},
		},
		{
			name:    "x toggles",
			checked: []int{0},
			in:      "xjx\r",
			want:    []int{1},
		},
		{
			name: "enter with nothing checked keeps asking",
			in:   "\rx\r",
			want: []int{0},
		},
		{
			name: "/ does not filter",
			in:   "/jx\r",
			want: []int{1},
		},
		{
			name:    "esc cancels",
			checked: []int{0},
			in:      "\x1b",
			err:     ErrCancelled,
		},
		{
			name:    "ctrl+c cancels",
			checked: []int{0},
			in:      "\x03",
			err:     ErrCancelled,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := tc.checked
			err := runWith(multiSelectField("Pick", []string{"a", "b", "c"}, &v), tc.in, io.Discard)
			if tc.err != nil {
				assert.Check(t, cmp.ErrorIs(err, tc.err))
				return
			}
			assert.NilError(t, err)
			assert.Check(t, cmp.DeepEqual(v, tc.want))
		})
	}
}

func TestMultiSelectFieldDrawsEveryItem(t *testing.T) {
	var v []int
	f := huh.Field(multiSelectField("Pick", []string{"first", "second", "third"}, &v)).
		WithTheme(huh.ThemeFunc(promptTheme)).
		WithKeyMap(promptKeys())
	f.Focus()
	m, _ := f.Update(nil)
	view := m.View()
	for _, item := range []string{"first", "second", "third"} {
		assert.Check(t, cmp.Contains(view, item))
	}
}

// A checklist that opens with nothing checked opens on this text instead of the key help.
func TestMultiSelectFieldNamesKeysWhenNothingChecked(t *testing.T) {
	var v []int
	form := newForm(multiSelectField("Pick", []string{"a", "b"}, &v)).WithWidth(80)
	form.Init()
	m, _ := form.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	assert.Check(t, cmp.Contains(m.View(), "pick at least one: x or space toggles, enter confirms"))
}

func TestTextField(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want string
		err  error
	}{
		{
			name: "typed text",
			in:   "acme\r",
			want: "acme",
		},
		// Enter on an empty field leaves v empty (the default is only a
		// placeholder); PromptText turns that into defaultVal with orDefault.
		{
			name: "enter on empty leaves it empty",
			in:   "\r",
			want: "",
		},
		{
			name: "esc cancels",
			in:   "\x1b",
			err:  ErrCancelled,
		},
		{
			name: "ctrl+c cancels",
			in:   "\x03",
			err:  ErrCancelled,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v string
			err := runWith(textField("Org", "default-org", &v), tc.in, io.Discard)
			if tc.err != nil {
				assert.Check(t, cmp.ErrorIs(err, tc.err))
				return
			}
			assert.NilError(t, err)
			assert.Check(t, cmp.Equal(v, tc.want))
		})
	}
}

func TestOrDefault(t *testing.T) {
	assert.Check(t, cmp.Equal(orDefault("", "default-org"), "default-org"))
	assert.Check(t, cmp.Equal(orDefault("acme", "default-org"), "acme"))
}

func TestHiddenField(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want string
		err  error
	}{
		{
			name: "typed token",
			in:   "s3cr3t-tok\r",
			want: "s3cr3t-tok",
		},
		{
			name: "esc cancels",
			in:   "\x1b",
			err:  ErrCancelled,
		},
		{
			name: "ctrl+c cancels",
			in:   "\x03",
			err:  ErrCancelled,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v string
			var out bytes.Buffer
			err := runWith(hiddenField("Token", &v), tc.in, &out)
			if tc.err != nil {
				assert.Check(t, cmp.ErrorIs(err, tc.err))
				return
			}
			assert.NilError(t, err)
			assert.Check(t, cmp.Equal(v, tc.want))
			assert.Check(t, !strings.Contains(out.String(), tc.want), "the typed token was drawn")
		})
	}
}

func TestPromptThemeButtonsUseTheTerminalsColours(t *testing.T) {
	unset := lipgloss.NewStyle()
	for _, isDark := range []bool{true, false} {
		t.Run(map[bool]string{true: "dark", false: "light"}[isDark], func(t *testing.T) {
			s := promptTheme(isDark)
			for name, b := range map[string]lipgloss.Style{
				"focused": s.Focused.FocusedButton,
				"blurred": s.Focused.BlurredButton,
			} {
				assert.Check(t, cmp.DeepEqual(b.GetForeground(), unset.GetForeground()), name)
				assert.Check(t, cmp.DeepEqual(b.GetBackground(), unset.GetBackground()), name)
			}
			assert.Check(t, s.Focused.FocusedButton.GetReverse())
		})
	}
}
