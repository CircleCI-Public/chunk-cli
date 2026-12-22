package ui

import (
	"errors"
	"fmt"
	"os"
	"slices"

	"charm.land/bubbles/v2/key"
	"charm.land/huh/v2"
)

// ErrCancelled is returned when the user cancels input (Ctrl+C or Esc).
var ErrCancelled = errors.New("cancelled")

// promptKeys is huh's default keymap with Esc added to Quit (the one-shot
// prompts cancel on Esc) and the Select filter off (`/` does nothing).
func promptKeys() *huh.KeyMap {
	keys := huh.NewDefaultKeyMap()
	keys.Quit = key.NewBinding(key.WithKeys("ctrl+c", "esc"))
	keys.Select.Filter.SetEnabled(false)
	return keys
}

func newForm(field huh.Field) *huh.Form {
	return huh.NewForm(huh.NewGroup(field)).
		WithTheme(huh.ThemeFunc(promptTheme)).
		WithKeyMap(promptKeys()).
		// NewForm turns on line-by-line prompts for TERM=dumb; keep the interactive ones.
		WithAccessible(false)
}

func runForm(f *huh.Form) error {
	err := f.Run()
	if errors.Is(err, huh.ErrUserAborted) {
		return ErrCancelled
	}
	if err != nil {
		return fmt.Errorf("prompt: %w", err)
	}
	return nil
}

// run shows one field as a form on stdout.
func run(field huh.Field) error {
	if err := requireTTY(); err != nil {
		return err
	}
	return runForm(newForm(field).WithOutput(os.Stdout))
}

func confirmField(label string, v *bool) *huh.Confirm {
	return huh.NewConfirm().Title(label).Value(v)
}

func selectField(label string, items []string, v *int) *huh.Select[int] {
	opts := make([]huh.Option[int], len(items))
	for i, item := range items {
		opts[i] = huh.NewOption(item, i)
	}
	return huh.NewSelect[int]().Title(label).Options(opts...).Value(v)
}

func multiSelectField(label string, items []string, v *[]int) *huh.MultiSelect[int] {
	opts := make([]huh.Option[int], len(items))
	for i, item := range items {
		opts[i] = huh.NewOption(item, i)
	}
	return huh.NewMultiSelect[int]().Title(label).Options(opts...).
		// huh takes the title's row out of the list's height; without this the
		// last item is hidden.
		Height(len(items) + 1).
		Filterable(false).
		// huh shows this in place of the key help whenever nothing is chosen,
		// so it names the keys.
		Validate(func(chosen []int) error {
			if len(chosen) == 0 {
				return errors.New("pick at least one: x or space toggles, enter confirms")
			}
			return nil
		}).
		Value(v)
}

func textField(label, placeholder string, v *string) *huh.Input {
	return huh.NewInput().Title(label).Placeholder(placeholder).Value(v)
}

func hiddenField(label string, v *string) *huh.Input {
	return huh.NewInput().Title(label).EchoMode(huh.EchoModeNone).Value(v)
}

func orDefault(v, defaultVal string) string {
	if v == "" {
		return defaultVal
	}
	return v
}

// Confirm presents a y/n prompt and returns the boolean result.
// Returns ErrCancelled if the user presses Ctrl+C or Esc.
// Returns ErrNoTTY if stdin is not a terminal.
func Confirm(label string, defaultYes bool) (bool, error) {
	ok := defaultYes
	if err := run(confirmField(label, &ok)); err != nil {
		return false, err
	}
	return ok, nil
}

// SelectFromList presents a list of items and returns the selected index.
// Returns ErrCancelled if the user presses Ctrl+C or Esc.
// Returns ErrNoTTY if stdin is not a terminal.
func SelectFromList(label string, items []string) (int, error) {
	if err := requireTTY(); err != nil {
		return -1, err
	}
	if len(items) == 0 {
		return -1, fmt.Errorf("no items to select from")
	}
	var idx int
	if err := run(selectField(label, items, &idx)); err != nil {
		return -1, err
	}
	return idx, nil
}

// MultiSelect presents a checklist and returns the chosen indexes, at least one.
// The indexes in checked start selected.
// Returns ErrCancelled if the user presses Ctrl+C or Esc.
// Returns ErrNoTTY if stdin is not a terminal.
func MultiSelect(label string, items []string, checked []int) ([]int, error) {
	if err := requireTTY(); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("no items to select from")
	}
	chosen := slices.Clone(checked)
	if err := run(multiSelectField(label, items, &chosen)); err != nil {
		return nil, err
	}
	return chosen, nil
}

// PromptText prompts for text input with an optional default value shown as placeholder.
// If the user enters nothing and presses Enter, the default value is returned.
// Returns ErrCancelled if the user presses Ctrl+C or Esc.
// Returns ErrNoTTY if stdin is not a terminal.
func PromptText(label, defaultVal string) (string, error) {
	var v string
	if err := run(textField(label, defaultVal, &v)); err != nil {
		return "", err
	}
	return orDefault(v, defaultVal), nil
}

// PromptHidden prompts the user for hidden input (e.g. API keys).
// Returns ErrCancelled if the user presses Ctrl+C or Esc.
// Returns ErrNoTTY if stdin is not a terminal.
func PromptHidden(label string) (string, error) {
	var v string
	if err := run(hiddenField(label, &v)); err != nil {
		return "", err
	}
	return v, nil
}

// promptTheme is huh's ANSI-only theme with the confirm buttons drawn in the
// terminal's own colours, the chosen one reversed, so they stay readable
// whatever the palette.
func promptTheme(isDark bool) *huh.Styles {
	t := huh.ThemeBase16(isDark)
	t.Focused.FocusedButton = t.Focused.FocusedButton.UnsetForeground().UnsetBackground().Reverse(true).Bold(true)
	t.Focused.BlurredButton = t.Focused.BlurredButton.UnsetForeground().UnsetBackground()
	return t
}
