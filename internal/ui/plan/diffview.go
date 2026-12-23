package plan

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/CircleCI-Public/chunk-cli/internal/ui/theme"
)

// The diff view is the PR's diff from GitHub, full-screen inside the plan
// screen, drawn in place of the panes as the key list is.

// diffRows is the rows the view keeps for its header and its rule.
const diffRows = 2

// diffTimeout bounds one read of the diff.
const diffTimeout = 30 * time.Second

// tabWidth is the cells a tab in the diff expands to.
const tabWidth = 4

type diffView struct {
	url     string
	sha     string // the head sha the diff was fetched at
	pr      PullRequest
	lines   []string // diff split on "\n"
	top     int      // first visible line
	loading bool
	err     error
	notice  string // a message the diff view shows above the diff, "" for none
}

// diffMsg is the end of reading the diff of the PR at head sha.
type diffMsg struct {
	sha  string
	text string
	err  error
}

// loadDiff reads the PR's diff, which is of the head pr has.
func (m Model) loadDiff(url string, pr PullRequest) tea.Cmd {
	prs, ctx := m.prs, m.ctx
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, diffTimeout)
		defer cancel()
		text, err := prs.Diff(ctx, url)
		return diffMsg{sha: pr.HeadSHA, text: text, err: err}
	}
}

// openDiff opens the diff view on the PR as last read, and reads its diff.
func (m Model) openDiff() (Model, tea.Cmd) {
	url := clean(m.flow.PR)
	m.diff = &diffView{url: url, loading: true, sha: m.pr.HeadSHA, pr: m.pr}
	return m, tea.Batch(m.loadDiff(url, m.pr), m.spin.Tick)
}

// diffAfterMerge is what the open diff view does once a merge is done and has
// not merged: when the head moved, it says so and reads the diff at the new
// head; any other error it shows as its notice.
func (m *Model) diffAfterMerge(msg mergeDoneMsg) tea.Cmd {
	// A copy, as a copy of the screen may still read the view it had.
	c := *m.diff
	d := &c
	m.diff = d
	switch {
	case errors.Is(msg.err, ErrHeadChanged):
		d.notice = ErrHeadChanged.Error()
		d.sha, d.pr, d.loading, d.err, d.top = msg.pr.HeadSHA, msg.pr, true, nil, 0
		return tea.Batch(m.loadDiff(d.url, msg.pr), m.spin.Tick)
	case msg.err != nil:
		d.notice = msg.err.Error()
	}
	return nil
}

// applyDiff takes a diff read, unless the view is closed or has moved to
// another head since.
func (m Model) applyDiff(msg diffMsg) Model {
	if m.diff == nil || msg.sha != m.diff.sha {
		return m
	}
	c := *m.diff
	d := &c
	m.diff = d
	d.loading, d.err, d.top = false, msg.err, 0
	d.lines = nil
	if msg.err == nil {
		d.lines = strings.Split(strings.TrimSuffix(msg.text, "\n"), "\n")
	}
	return m
}

// diffKeys is the keys while the diff view is open: its own, and ctrl+s when
// the PR can be merged, all others off.
func (m Model) diffKeys(k keyMap) keyMap {
	d := keyMap{
		Up: k.Up, Down: k.Down, PageUp: k.PageUp, PageDown: k.PageDown,
		HalfUp: k.HalfUp, HalfDown: k.HalfDown, Top: k.Top, Bottom: k.Bottom,
		SendPlan: k.SendPlan, Quit: k.Quit,
		DiffClose: key.NewBinding(key.WithKeys("esc", "q"), key.WithHelp("esc", "close")),
		diffOpen:  true,
	}
	for _, b := range []*key.Binding{&d.Up, &d.Down, &d.PageUp, &d.PageDown, &d.HalfUp, &d.HalfDown, &d.Top, &d.Bottom} {
		b.SetEnabled(true)
	}
	d.Up.SetHelp("↑/↓", "scroll")
	d.Quit.SetEnabled(!m.back)
	d.SendPlan.SetEnabled(mergeOffered(m.flow, m.pr, m.prLoaded, m.merging))
	return d
}

// diffHeight is how many lines of the diff show.
func (m Model) diffHeight() int {
	rows := diffRows + 1
	if m.diff != nil && m.diff.notice != "" {
		rows++
	}
	return max(m.height-rows, 0)
}

func (m Model) updateDiffKey(msg tea.KeyPressMsg, k keyMap) (Model, tea.Cmd) {
	c := *m.diff
	d := &c
	m.diff = d
	h := m.diffHeight()
	switch {
	case key.Matches(msg, k.DiffClose):
		m.diff = nil
		return m, nil
	case key.Matches(msg, k.Quit):
		return m.quit(msg.String())
	case key.Matches(msg, k.SendPlan):
		return m.startMerge(d.sha)
	case key.Matches(msg, k.Up):
		d.top--
	case key.Matches(msg, k.Down):
		d.top++
	case key.Matches(msg, k.PageUp):
		d.top -= h
	case key.Matches(msg, k.PageDown):
		d.top += h
	case key.Matches(msg, k.HalfUp):
		d.top -= h / 2
	case key.Matches(msg, k.HalfDown):
		d.top += h / 2
	case key.Matches(msg, k.Top):
		d.top = 0
	case key.Matches(msg, k.Bottom):
		d.top = len(d.lines)
	}
	d.top = max(min(d.top, len(d.lines)-h), 0)
	return m, nil
}

func short(sha string) string { return sha[:min(len(sha), 7)] }

// diffContent is the diff view, filling the screen.
func (m Model) diffContent() string {
	d := m.diff
	w := max(m.width, 1)
	st := theme.New(m.dark)
	head := d.url
	if d.pr.Number != 0 {
		head = fmt.Sprintf("#%d  %s ← %s · %s", d.pr.Number, d.pr.Base, d.pr.Head, short(d.sha))
	}
	out := []string{
		ansi.Truncate(st.Emphasis.Render(head), w, "…"),
		m.style(m.faint()).Render(strings.Repeat("─", w)),
	}
	if d.notice != "" {
		out = append(out, ansi.Truncate(st.Warning.Render(d.notice), w, "…"))
	}
	h := m.diffHeight()
	var body []string
	switch {
	case d.loading:
		body = []string{m.style(m.purple()).Render(m.spin.View() + "loading diff…")}
	case errors.Is(d.err, ErrDiffTooLarge):
		body = []string{"GitHub will not send a diff this large; open " + d.url}
	case d.err != nil:
		body = []string{d.err.Error(), d.url}
	default:
		top := max(min(d.top, len(d.lines)-h), 0)
		end := min(top+h, len(d.lines))
		body = make([]string, 0, end-top)
		for _, l := range d.lines[top:end] {
			body = append(body, m.diffLine(l, w))
		}
	}
	for _, l := range body[:min(len(body), h)] {
		out = append(out, ansi.Truncate(l, w, "…"))
	}
	for len(out) < m.height-1 {
		out = append(out, "")
	}
	out = append(out, ansi.Truncate(theme.Help(st, w).View(m.keys()), w, "…"))
	return strings.Join(out, "\n")
}

// diffLine is one line of the diff, w cells wide at most, coloured by what it
// is.
func (m Model) diffLine(l string, w int) string {
	l = ansi.Truncate(strings.ReplaceAll(l, "\t", strings.Repeat(" ", tabWidth)), w, "")
	switch {
	case hasAnyPrefix(l, "+++ ", "--- ", "diff ", "index ", "new file", "deleted file", "similarity", "rename ", "@@"):
		return m.style(m.dim()).Render(l)
	case strings.HasPrefix(l, "+"):
		return m.style(m.green()).Render(l)
	case strings.HasPrefix(l, "-"):
		return m.style(m.red()).Render(l)
	}
	return l
}

func hasAnyPrefix(s string, prefixes ...string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}
