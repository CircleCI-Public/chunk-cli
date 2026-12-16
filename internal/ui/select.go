package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

type selectModel struct {
	label    string
	items    []string
	cursor   int
	done     bool
	canceled bool
}

func (m selectModel) Init() tea.Cmd {
	return nil
}

func (m selectModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if msg, ok := msg.(tea.KeyPressMsg); ok {
		switch msg.Code {
		case tea.KeyEscape:
			m.canceled = true
			return m, tea.Quit
		case 'c':
			if msg.Mod == tea.ModCtrl {
				m.canceled = true
				return m, tea.Quit
			}
		case tea.KeyEnter:
			m.done = true
			return m, tea.Quit
		case tea.KeyUp:
			if m.cursor > 0 {
				m.cursor--
			}
		case tea.KeyDown:
			if m.cursor < len(m.items)-1 {
				m.cursor++
			}
		case tea.KeyHome:
			m.cursor = 0
		case tea.KeyEnd:
			m.cursor = max(len(m.items)-1, 0)
		default:
			s := msg.Text
			if s == "g" {
				m.cursor = 0
			}
			if s == "G" {
				m.cursor = max(len(m.items)-1, 0)
			}
			if s == "k" && m.cursor > 0 {
				m.cursor--
			}
			if s == "j" && m.cursor < len(m.items)-1 {
				m.cursor++
			}
		}
	}
	return m, nil
}

func (m selectModel) View() tea.View {
	if m.done || m.canceled {
		return tea.NewView("")
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n", m.label)
	for i, item := range m.items {
		cursor := "  "
		if i == m.cursor {
			cursor = "> "
		}
		fmt.Fprintf(&b, "%s%s\n", cursor, item)
	}
	b.WriteString("\n(↑/↓ to move, Enter to select, Esc to cancel)\n")
	return tea.NewView(b.String())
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

	model := selectModel{label: label, items: items}
	p := tea.NewProgram(model)
	result, err := p.Run()
	if err != nil {
		return -1, fmt.Errorf("select prompt: %w", err)
	}

	m := result.(selectModel)
	if m.canceled {
		return -1, ErrCancelled
	}
	return m.cursor, nil
}
