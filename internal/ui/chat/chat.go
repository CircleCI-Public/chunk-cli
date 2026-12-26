// Package chat is a conversation with an agent: the developer's messages, the
// agent's activity and replies, and an input. It reads the conversation
// through a poll function and sends through a send function, so its host
// decides where the agent runs. Its host forwards the messages IsMsg reports
// as the chat's own, and renders Content.
package chat

import (
	"context"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/CircleCI-Public/chunk-cli/internal/ui"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/clipboard"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/textsel"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/theme"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/zoom"
)

// pollInterval is how long the chat waits after a poll's result before it
// polls again, while it is open.
const pollInterval = 200 * time.Millisecond

// unreachable is the note under the conversation while the last poll failed.
const unreachable = "can't reach the chunk daemon"

// Entry is one thing in the conversation, as the chat shows it. Exactly one of
// Message, Activity, Reply and Problem is set; Op is set only beside Reply,
// naming the brief request it answers.
type Entry struct {
	Message, Activity, Reply, Problem string
	Op                                string
}

// maxBrief is the most bytes a brief may have.
const maxBrief = 32 << 10

// planCommand is what typed alone, as the whole input, asks for a plan brief.
const planCommand = "/plan"

const (
	briefNone  = "No plan brief came back; type /plan to try again"
	briefLost  = "The plan brief was lost; type /plan again"
	briefLabel = "Drafting a plan brief…"
)

// BriefMsg is a brief this window asked for, parsed from its reply: Title from
// a "# " first line, Request the rest.
type BriefMsg struct{ Title, Request string }

// parseBrief reads a brief reply: ok is false for one that is empty or longer
// than maxBrief. A first line of "# title" is the Title and the rest the
// Request; without one the whole brief is the Request.
func parseBrief(text string) (BriefMsg, bool) {
	if strings.TrimSpace(text) == "" || len(text) > maxBrief {
		return BriefMsg{}, false
	}
	first, rest, _ := strings.Cut(text, "\n")
	if title, ok := strings.CutPrefix(strings.TrimSuffix(first, "\r"), "# "); ok && strings.TrimSpace(title) != "" {
		return BriefMsg{Title: strings.TrimSpace(title), Request: strings.TrimSpace(rest)}, true
	}
	return BriefMsg{Request: strings.TrimSpace(text)}, true
}

// Update is what a poll read: the entries from the cursor asked for, as a
// chunkd.SessionLog has them.
type Update struct {
	Entries  []Entry
	Busy     bool
	Activity string
	// Next is the cursor to poll from for what comes after these entries.
	Next int
	// LogID names the conversation the entries are from; a new one means it
	// restarted.
	LogID string
}

// tickMsg asks for the next poll of chain seq.
type tickMsg struct{ seq int }

// polledMsg is the result of a poll of chain seq from after.
type polledMsg struct {
	seq    int
	after  int
	update Update
	err    error
}

// sentMsg is the result of sending text.
type sentMsg struct {
	text string
	err  error
}

// briefedMsg is the result of asking for a brief: op names the reply that
// will hold it.
type briefedMsg struct {
	text, op string
	err      error
}

// spinMsg is a tick of the chat's spinner while chain seq is current.
type spinMsg struct {
	seq  int
	tick tea.Msg
}

// noteFor is how long the status line says what was copied.
const noteFor = 2 * time.Second

// noteMsg ends the note of copy seq.
type noteMsg struct{ seq int }

// IsMsg is whether msg is one of the chat's own, for a host to route to it.
func IsMsg(msg tea.Msg) bool {
	switch msg.(type) {
	case tickMsg, polledMsg, sentMsg, briefedMsg, spinMsg, noteMsg:
		return true
	}
	return false
}

// entry is an Entry with its reply rendered at width, so a reply is not
// rendered again on every poll.
type entry struct {
	Entry
	rendered string
	width    int
}

// Model is a chat with an agent: the conversation, an input, and the agent's
// activity while it works.
type Model struct {
	ctx  context.Context
	send func(ctx context.Context, text, context string) error
	// brief asks for a plan brief; nil when the host has none.
	brief func(ctx context.Context, context string) (op string, err error)
	poll  func(ctx context.Context, after int) (Update, error)
	// reason is why the chat is not available, "" when it is.
	reason string

	place, context string

	entries []entry
	// logID and next are the conversation the entries are from and the
	// cursor to poll from next.
	logID string
	next  int
	// busy and activity are the agent's, as the last poll read them.
	busy     bool
	activity string
	// sending is how many of the chat's own sends wait on the daemon.
	sending int
	sendErr string
	// briefing is how many brief requests wait on the daemon.
	briefing int
	// waitOp is the brief this window asked for and has not yet read, and
	// waitLog the conversation it was asked in, "" until a poll names it.
	waitOp, waitLog string
	// pollFailed is whether the last poll failed.
	pollFailed bool
	// seq is the current poll chain's; a result or tick of another is
	// stale, so bumping it ends the chain.
	seq int

	// drag is the conversation's text selected with the mouse.
	drag textsel.Drag
	// frame is the selection of the rest of the chat's text: the header, the
	// status line and the input.
	frame textsel.Frame
	// note says what was last copied, for noteFor; noteSeq is that
	// copy's, so an earlier copy's expiry leaves a later note.
	note    string
	noteSeq int
	// copyText is the clipboard. It is a field so tests can swap in
	// tea.SetClipboard rather than touch the machine's clipboard.
	copyText func(string) tea.Cmd

	input  textarea.Model
	view   viewport.Model
	spin   spinner.Model
	width  int
	height int
	dark   bool
	// zoomed is whether the conversation fills the screen alone.
	zoomed bool
}

// New is a chat that sends with send, the developer's text and the place's
// context, and reads with poll. A poll with a new LogID means the
// conversation restarted, and the chat reads it again from 0.
func New(ctx context.Context, send func(ctx context.Context, text, context string) error,
	poll func(ctx context.Context, after int) (Update, error)) Model {
	in := textarea.New()
	in.Placeholder = "Ask about your plans…"
	in.ShowLineNumbers = false
	in.Prompt = ""
	in.KeyMap.InsertNewline.SetKeys("shift+enter", "ctrl+j")
	in.SetHeight(inputRows)
	inStyles := in.Styles()
	inStyles.Focused.CursorLine = lipgloss.NewStyle()
	in.SetStyles(inStyles)

	view := viewport.New()
	// The input has the keyboard; the conversation scrolls with the page
	// keys alone.
	view.KeyMap = viewport.KeyMap{PageDown: view.KeyMap.PageDown, PageUp: view.KeyMap.PageUp}

	return Model{
		ctx:   ctx,
		send:  send,
		poll:  poll,
		input: in,
		view:  view,
		spin:  spinner.New(spinner.WithSpinner(spinner.Dot)),
		dark:  true,

		copyText: clipboard.Copy,
	}
}

// Unavailable is a chat that says why and takes no input.
func Unavailable(reason string) Model {
	m := New(context.Background(), nil, nil)
	m.reason = reason
	return m
}

// WithBrief lets typing /plan ask brief for a plan brief of the conversation,
// with the place's context. The brief callback returns the op that tags the
// reply holding the brief.
func (m Model) WithBrief(brief func(ctx context.Context, context string) (op string, err error)) Model {
	m.brief = brief
	if brief != nil {
		m.input.Placeholder = "Ask about your plans, or type /plan for a plan brief…"
	}
	return m
}

// WithPlace sets the header's place and the context each message is sent with.
func (m Model) WithPlace(place, context string) Model {
	m.place, m.context = place, context
	return m
}

// Open starts polling from 0, so the whole conversation shows, and focuses
// the input. A host calls it each time the chat is shown, and Close when it
// is hidden; Focus and Blur move only the keyboard, and leave polling as it
// is.
func (m Model) Open() (Model, tea.Cmd) {
	if m.reason != "" {
		return m, nil
	}
	m.seq++
	m.input.Focus()
	return m, tea.Batch(m.pollFrom(0), m.spinTick())
}

// Close stops polling; the conversation shown is kept, but not what is
// selected in it or the note of a copy.
func (m Model) Close() Model {
	m.seq++
	m.input.Blur()
	m.drag.Clear()
	m.frame.Clear()
	m.note = ""
	return m
}

// Focus gives the input the keyboard, and leaves polling as it is. It does
// nothing on an Unavailable chat.
func (m Model) Focus() (Model, tea.Cmd) {
	if m.reason != "" {
		return m, nil
	}
	return m, m.input.Focus()
}

// Blur takes the keyboard from the input, and leaves polling as it is.
func (m Model) Blur() Model {
	m.input.Blur()
	return m
}

// Zoomed is whether the conversation fills the screen alone.
func (m Model) Zoomed() bool { return m.zoomed }

// SetZoom shows the conversation alone on the whole screen, or puts the chat
// back. It drops a selection in progress and the copy note, and leaves the
// draft in the input as it is; the caller resizes.
func (m Model) SetZoom(on bool) Model {
	m.zoomed = on
	m.drag.Clear()
	m.note = ""
	return m
}

// SetSize lays the chat out for a w×h screen.
func (m Model) SetSize(w, h int) Model {
	// A height change moves the status and input rows, a width change rewraps.
	if w != m.width || h != m.height {
		m.frame.Clear()
	}
	m.width, m.height = w, h
	m.input.SetWidth(max(w-borderSize-2*padX, 1))
	m.view.SetWidth(w)
	if m.zoomed {
		m.view.SetHeight(max(1, h-zoom.Rows(h)))
		m.render()
		return m
	}
	m.view.SetHeight(max(h-headerRows-statusRows-inputRows-borderSize, 1))
	m.render()
	return m
}

const (
	headerRows = 1
	// statusRows is the line under the conversation for the agent at work.
	statusRows = 1
	inputRows  = 3
	borderSize = 2
	padX       = 1
	// bubbleChrome is a bubble's border and padding.
	bubbleChrome = borderSize + 2
)

func (m Model) pollFrom(after int) tea.Cmd {
	ctx, poll, seq := m.ctx, m.poll, m.seq
	return func() tea.Msg {
		u, err := poll(ctx, after)
		return polledMsg{seq: seq, after: after, update: u, err: err}
	}
}

func (m Model) noteExpiry() tea.Cmd {
	seq := m.noteSeq
	return tea.Tick(noteFor, func(time.Time) tea.Msg { return noteMsg{seq: seq} })
}

// pane is the conversation where Content draws it.
func (m *Model) pane() textsel.Pane {
	y := headerRows
	if m.zoomed {
		y = 0
	}
	return textsel.Pane{View: &m.view, X: 0, Y: y, Margin: padX, Framed: true}
}

func (m Model) spinTick() tea.Cmd {
	seq, tick := m.seq, m.spin.Tick
	return func() tea.Msg { return spinMsg{seq: seq, tick: tick()} }
}

func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.dark = msg.IsDark()
		for i := range m.entries {
			m.entries[i].width = 0
		}
		m.render()
		return m, nil
	case tickMsg:
		if msg.seq != m.seq {
			return m, nil
		}
		return m, m.pollFrom(m.next)
	case polledMsg:
		return m.polled(msg)
	case sentMsg:
		m.sending--
		if msg.err != nil {
			m.restore(msg.text, msg.err)
		}
		m.render()
		return m, nil
	case briefedMsg:
		m.briefing--
		if msg.err != nil {
			m.restore(msg.text, msg.err)
			m.render()
			return m, nil
		}
		m.waitOp, m.waitLog = msg.op, m.logID
		cmd := m.checkBrief()
		m.render()
		return m, cmd
	case spinMsg:
		if msg.seq != m.seq {
			return m, nil
		}
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg.tick)
		seq := m.seq
		return m, func() tea.Msg {
			if cmd == nil {
				return nil
			}
			return spinMsg{seq: seq, tick: cmd()}
		}
	case tea.KeyPressMsg:
		return m.key(msg)
	case tea.PasteMsg:
		if m.reason != "" {
			return m, nil
		}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	case tea.MouseClickMsg:
		m.drag.Clear()
		m.frame.Clear()
		m.note = ""
		if msg.Button != tea.MouseLeft {
			return m, nil
		}
		// An unavailable chat has no conversation, only the frame.
		if m.reason != "" || !m.drag.Press(m.pane(), msg.X, msg.Y) {
			m.frame.Press(msg.X, msg.Y)
		}
		return m, nil
	case tea.MouseMotionMsg:
		if msg.Button != tea.MouseLeft {
			return m, nil
		}
		if m.frame.Held() {
			// Clamped to the chat, which may sit beside another screen.
			m.frame.Move(min(max(msg.X, 0), m.width-1), min(max(msg.Y, 0), m.height-1))
			return m, nil
		}
		m.drag.Move(m.pane(), msg.X, msg.Y)
		return m, nil
	case tea.MouseReleaseMsg:
		var text string
		if m.frame.Held() {
			text = m.frame.Release(m.Content())
		} else {
			text = m.drag.Release(m.pane())
		}
		if text == "" {
			return m, nil
		}
		m.note = textsel.Note(text)
		m.noteSeq++
		return m, tea.Batch(m.copyText(text), m.noteExpiry())
	case noteMsg:
		if msg.seq == m.noteSeq {
			m.note = ""
		}
		return m, nil
	case tea.MouseWheelMsg:
		var cmd tea.Cmd
		m.view, cmd = m.view.Update(msg)
		return m, cmd
	}
	return m, nil
}

// restore puts text back in the input, before anything typed since, and says
// why it was not sent.
func (m *Model) restore(text string, err error) {
	m.sendErr = err.Error()
	if v := m.input.Value(); v != "" {
		text += "\n" + v
	}
	m.input.SetValue(text)
}

// checkBrief looks in the conversation for the brief this window waits on:
// its tagged reply opens the screen, and a problem after the request ends the
// wait. Both clear the wait, so a re-read of the log opens nothing twice.
func (m *Model) checkBrief() tea.Cmd {
	if m.waitOp == "" {
		return nil
	}
	lastPlan := -1
	for i, e := range m.entries {
		if e.Reply != "" && e.Op == m.waitOp {
			m.waitOp, m.waitLog = "", ""
			brief, ok := parseBrief(e.Reply)
			if !ok {
				m.sendErr = briefNone
				return nil
			}
			return func() tea.Msg { return brief }
		}
		if e.Message == planCommand {
			lastPlan = i
		}
	}
	// A problem counts only after the request's own "/plan" in the log.
	for i := lastPlan + 1; lastPlan >= 0 && i < len(m.entries); i++ {
		if m.entries[i].Problem != "" {
			m.waitOp, m.waitLog = "", ""
			m.sendErr = briefNone
			return nil
		}
	}
	return nil
}

func (m Model) polled(msg polledMsg) (Model, tea.Cmd) {
	if msg.seq != m.seq {
		return m, nil
	}
	next := tea.Tick(pollInterval, func(time.Time) tea.Msg { return tickMsg{seq: msg.seq} })
	if msg.err != nil {
		m.pollFailed = true
		m.render()
		return m, next
	}
	u := msg.update
	if m.waitOp != "" {
		switch {
		case m.waitLog == "":
			m.waitLog = u.LogID
		case u.LogID != m.waitLog:
			// The daemon restarted, and took the request with it.
			m.waitOp, m.waitLog = "", ""
			m.sendErr = briefLost
		}
	}
	switch {
	case msg.after == 0:
		// A read from 0 is the whole conversation the daemon keeps.
		m.entries = nil
	case u.LogID != m.logID:
		// The conversation restarted, so its seqs are not the ones shown.
		m.entries, m.logID, m.next = nil, "", 0
		m.pollFailed = false
		m.render()
		return m, m.pollFrom(0)
	}
	for _, e := range u.Entries {
		m.entries = append(m.entries, entry{Entry: e})
	}
	m.logID, m.next = u.LogID, u.Next
	m.busy, m.activity = u.Busy, u.Activity
	m.pollFailed = false
	found := m.checkBrief()
	m.render()
	return m, tea.Batch(next, found)
}

func (m Model) key(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	m.drag.Clear()
	m.frame.Clear()
	m.note = ""
	if m.reason != "" {
		return m, nil
	}
	if m.zoomed {
		zoom.Scroll(zoom.NewKeys(), msg, &m.view) // the draft in m.input is never touched
		return m, nil
	}
	switch msg.String() {
	case "enter":
		text := strings.TrimSpace(m.input.Value())
		if text == "" {
			return m, nil
		}
		m.input.Reset()
		m.sendErr = ""
		ctx, send, context := m.ctx, m.send, m.context
		if text == planCommand && m.brief != nil {
			m.briefing++
			m.render()
			brief := m.brief
			return m, func() tea.Msg {
				op, err := brief(ctx, context)
				return briefedMsg{text: text, op: op, err: err}
			}
		}
		m.sending++
		m.render()
		return m, func() tea.Msg { return sentMsg{text: text, err: send(ctx, text, context)} }
	case "pgup", "pgdown":
		var cmd tea.Cmd
		m.view, cmd = m.view.Update(msg)
		return m, cmd
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

// render lays the conversation out in the view, which follows what is added
// to it unless the developer has scrolled up to read.
func (m *Model) render() {
	w := m.view.Width() - 2*padX
	if w <= 0 {
		return
	}
	st := theme.New(m.dark)
	parts := make([]string, 0, len(m.entries)+2)
	for i := range m.entries {
		e := &m.entries[i]
		switch {
		case e.Message != "":
			parts = append(parts, m.bubble(e.Message, w))
		case e.Activity != "":
			parts = append(parts, st.Success.Render("✓ ")+st.Dim.Render(ansi.Truncate(e.Activity, w-2, "…")))
		case e.Reply != "":
			if e.width != w {
				e.rendered, e.width = RenderMarkdown(e.Reply, m.dark, w), w
			}
			parts = append(parts, e.rendered)
		case e.Problem != "":
			parts = append(parts, ui.ErrorStyle.Width(w).Render(e.Problem))
		}
	}
	if m.sendErr != "" {
		parts = append(parts, ui.ErrorStyle.Width(w).Render(m.sendErr))
	}
	if m.pollFailed {
		parts = append(parts, st.VDim.Render(unreachable))
	}
	follow := m.view.AtBottom()
	m.drag.SetContent(m.pane(), lipgloss.NewStyle().Padding(0, padX).Render(strings.Join(parts, "\n\n")))
	if follow {
		m.view.GotoBottom()
	}
}

// bubble is text against the right edge of the conversation, in a rounded
// border, so it reads as the developer's side of it.
func (m Model) bubble(text string, w int) string {
	inner := max(w*85/100-bubbleChrome, 1)
	fit := min(lipgloss.Width(text), inner)
	b := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(theme.New(m.dark).VDim.GetForeground()).
		Padding(0, 1).Width(fit + bubbleChrome).Render(text)
	return lipgloss.PlaceHorizontal(w, lipgloss.Right, b)
}

// status is the line under the conversation: what was just copied, the
// agent's activity with the spinner while it works or a send waits, and
// blank otherwise.
func (m Model) status() string {
	if m.note != "" {
		return theme.New(m.dark).Dim.Render(ansi.Truncate(m.note, max(m.width-2*padX, 1), "…"))
	}
	if m.briefing > 0 || m.waitOp != "" {
		return theme.New(m.dark).Running.Render(ansi.Truncate(m.spin.View()+briefLabel, max(m.width-2*padX, 1), "…"))
	}
	if !m.busy && m.sending == 0 {
		return ""
	}
	a := m.activity
	if a == "" || !m.busy {
		a = "thinking…"
	}
	// The spinner's frames carry their own space after the dot.
	line := m.spin.View() + a
	return theme.New(m.dark).Running.Render(ansi.Truncate(line, max(m.width-2*padX, 1), "…"))
}

func (m Model) header() string {
	h := "chat"
	if m.place != "" {
		h += " · " + m.place
	}
	return theme.New(m.dark).Brand.Bold(true).Render(ansi.Truncate(h, max(m.width, 1), "…"))
}

// zoomHint is the row under a fullscreen conversation, with its newline, or
// "" on a screen too short for it.
func (m Model) zoomHint() string {
	if zoom.Rows(m.height) == 0 {
		return ""
	}
	return "\n" + zoom.Hint(theme.New(m.dark), m.width)
}

func (m Model) Content() string {
	if m.zoomed {
		if m.reason == "" {
			return m.drag.Draw(m.pane()) + m.zoomHint()
		}
		reason := theme.New(m.dark).Dim
		if m.width > 0 {
			reason = reason.Width(m.width)
		}
		// Padded or cut to the rows above the hint, so the frame is m.height
		// rows with the hint last, like the zoomed conversation.
		rows := strings.Split(reason.Render(m.reason), "\n")
		body := max(0, m.height-zoom.Rows(m.height))
		if len(rows) > body {
			rows = rows[:body]
		}
		for len(rows) < body {
			rows = append(rows, "")
		}
		return strings.Join(rows, "\n") + m.zoomHint()
	}
	if m.reason != "" {
		reason := theme.New(m.dark).Dim
		if m.width > 0 {
			// Wrapped, for a chat in a sidebar narrower than the reason.
			reason = reason.Width(m.width)
		}
		return m.frame.Draw(m.header() + "\n\n" + reason.Render(m.reason))
	}
	pad := lipgloss.NewStyle().Padding(0, padX)
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(theme.New(m.dark).VDim.GetForeground()).
		Padding(0, padX).Width(max(m.width, 1)).Render(m.input.View())
	return m.frame.Draw(lipgloss.JoinVertical(lipgloss.Left, m.header(), m.drag.Draw(m.pane()), pad.Render(m.status()), box))
}

// NewRenderer is a glamour renderer for the terminal's background that wraps
// at width.
func NewRenderer(dark bool, width int) (*glamour.TermRenderer, error) {
	return glamour.NewTermRenderer(
		glamour.WithStyles(markdownStyle(dark)),
		glamour.WithChromaFormatter("terminal16"),
		glamour.WithWordWrap(width),
	)
}

// RenderMarkdown renders md with glamour at width, or returns it as typed
// when it cannot be rendered.
func RenderMarkdown(md string, dark bool, width int) string {
	r, err := NewRenderer(dark, width)
	if err != nil {
		return md
	}
	out, err := r.Render(md)
	if err != nil {
		return md
	}
	return strings.Trim(out, "\n")
}
