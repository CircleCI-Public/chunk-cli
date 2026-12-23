package plan

import (
	"charm.land/bubbles/v2/key"

	"github.com/CircleCI-Public/chunk-cli/internal/planstate"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/focus"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/zoom"
)

// keyMap is every key the planning screen answers to. The handlers match
// against it and the footer is drawn from it, as in chunk ui, so a hint
// cannot name a key that does nothing: a binding the current state has no use
// for is disabled, which both stops it matching and drops it from the footer.
type keyMap struct {
	// Request keys, for the left pane before the plan exists. Newline is the
	// textarea's own; it is here for its hint.
	Send, Newline key.Binding
	// RequestPageUp carries the hint for both; the input has no use for them.
	RequestPageUp, RequestPageDown key.Binding
	// Plan keys. The page keys move the highlight a page or half a page at a
	// time, as well as the view; PageUp carries the hint for all four.
	Up, Down, Top, Bottom key.Binding
	// ExtendUp carries the hint for both.
	ExtendUp, ExtendDown, ClearSelection key.Binding
	PageUp, PageDown                     key.Binding
	HalfUp, HalfDown                     key.Binding
	// SectionBack carries the hint for both.
	SectionBack, SectionNext key.Binding
	Comment, Delete, Resolve key.Binding
	// Edit opens the highlighted part of the plan in $EDITOR.
	Edit key.Binding
	// Next and Prev share a hint while both have somewhere to go.
	Next, Prev key.Binding
	// prevUnlisted is set when Next's hint already names Prev.
	prevUnlisted bool
	// SendComments saves the queued comments to factory, from the plan or the
	// Overview.
	SendComments key.Binding
	// While a comment is written.
	SaveComment, CancelComment key.Binding
	// Open opens the Sub-flows or Related row under the Overview's cursor, or
	// expands or collapses its Outcome or stage row.
	Open key.Binding
	// End asks for a reason, then ends the plan without its PR merging;
	// DeletePlan asks for a y, then deletes it. At the reason prompt the
	// End* keys pick the reason.
	End, DeletePlan                                   key.Binding
	EndComplete, EndCanceled, EndWontDo, EndDuplicate key.Binding

	// Ring is the tab and shift+tab bindings.
	Ring focus.Keys
	// Tab is Ring.Next with the stop it goes to as its hint, for the footer.
	Tab    key.Binding
	Switch key.Binding
	// Chat is the host's; it is here for its hint.
	Chat key.Binding
	// Zoom makes the focused pane fullscreen.
	Zoom     key.Binding
	SendPlan key.Binding
	// Resume has the default worker claim the plan when nobody holds it.
	Resume key.Binding
	// StopBuild releases the plan's claim, so the worker stops, after a y.
	StopBuild key.Binding
	Quit      key.Binding
	// Back returns to the host, which keeps the screen.
	Back key.Binding
	// Help shows every key the screen answers to, and closes that list.
	Help key.Binding
	// showKeys is whether the key list is shown in place of the panes.
	showKeys bool
	// DiffClose closes the diff view; diffOpen is whether it is open.
	DiffClose key.Binding
	diffOpen  bool
}

// keys returns the screen's bindings as they stand for the current focus and
// state.
func (m Model) keys() keyMap {
	newline := "ctrl+j"
	// A terminal that does not tell shift+enter from enter sends the
	// message on shift+enter, so it is only offered where it works.
	if m.disambiguates {
		newline = "shift+enter"
	}
	k := keyMap{
		Send:            key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "send")),
		Newline:         key.NewBinding(key.WithKeys("shift+enter", "ctrl+j"), key.WithHelp(newline, "new line")),
		RequestPageUp:   key.NewBinding(key.WithKeys("pgup"), key.WithHelp("pgup/pgdn", "scroll")),
		RequestPageDown: key.NewBinding(key.WithKeys("pgdown")),
		Up:              key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/↓", "move")),
		Down:            key.NewBinding(key.WithKeys("down", "j")),
		ExtendUp:        key.NewBinding(key.WithKeys("shift+up", "K"), key.WithHelp("shift+↑/↓", "select")),
		ExtendDown:      key.NewBinding(key.WithKeys("shift+down", "J")),
		ClearSelection:  key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "clear selection")),
		Top:             key.NewBinding(key.WithKeys("g", "home"), key.WithHelp("g/G", "first/last")),
		Bottom:          key.NewBinding(key.WithKeys("G", "end")),
		PageUp:          key.NewBinding(key.WithKeys("pgup"), key.WithHelp("pgup/pgdn", "page")),
		PageDown:        key.NewBinding(key.WithKeys("pgdown")),
		HalfUp:          key.NewBinding(key.WithKeys("ctrl+u"), key.WithHelp("ctrl+u/d", "half page")),
		HalfDown:        key.NewBinding(key.WithKeys("ctrl+d")),
		SectionBack:     key.NewBinding(key.WithKeys("["), key.WithHelp("[/]", "section")),
		SectionNext:     key.NewBinding(key.WithKeys("]")),
		Comment:         key.NewBinding(key.WithKeys("c", "enter"), key.WithHelp("c", "comment")),
		Edit:            key.NewBinding(key.WithKeys("e"), key.WithHelp("e", "edit")),
		Delete:          key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "delete comment")),
		Resolve:         key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "resolve comment")),
		Next:            key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "next comment")),
		Prev:            key.NewBinding(key.WithKeys("N"), key.WithHelp("N", "previous comment")),
		SendComments:    key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "save comments")),
		SaveComment:     key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "save comment")),
		CancelComment:   key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "cancel")),
		Open:            key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "open plan")),
		End:             key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "end plan")),
		DeletePlan:      key.NewBinding(key.WithKeys("X"), key.WithHelp("X", "delete plan")),
		Switch:          key.NewBinding(key.WithKeys("ctrl+p"), key.WithHelp("ctrl+p", "switch plan")),
		Zoom:            zoom.NewKeys().Toggle,
		Chat:            key.NewBinding(key.WithKeys("ctrl+o"), key.WithHelp("ctrl+o", "chat")),
		SendPlan:        key.NewBinding(key.WithKeys("ctrl+s"), key.WithHelp("ctrl+s", "approve plan")),
		Resume:          key.NewBinding(key.WithKeys("R"), key.WithHelp("R", "claim")),
		StopBuild:       key.NewBinding(key.WithKeys("S"), key.WithHelp("S", "stop")),
		Quit:            key.NewBinding(key.WithKeys("ctrl+c"), key.WithHelp("ctrl+c", "quit")),
	}
	// The reason prompt says what these do, so they carry no hint.
	k.EndComplete = key.NewBinding(key.WithKeys("m"))
	k.EndCanceled = key.NewBinding(key.WithKeys("c"))
	k.EndWontDo = key.NewBinding(key.WithKeys("w"))
	k.EndDuplicate = key.NewBinding(key.WithKeys("d"))

	// Esc and q go back to the host, unless there is a comment to cancel, a
	// selection to clear or a question to answer no to; q only where no text
	// is being typed. Going back stops nothing: the host keeps the screen.
	idle, qWorks := m.backKeys(&k)
	k.Switch.SetEnabled(m.inbox)
	k.Help = key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "keys"))
	k.showKeys = m.showKeys
	if m.showKeys {
		k.Help.SetHelp("?", "close")
	}
	k.Help.SetEnabled((idle && qWorks) || m.showKeys)

	// The plan's keys act in the plan only; the Overview has its own.
	inPlan := m.focus == panePlan && !m.commenting
	inOverview := m.focus == paneOverview && m.created && !m.commenting
	m.requestKeys(&k)
	for _, b := range []*key.Binding{&k.ExtendUp, &k.ExtendDown, &k.Up, &k.Down, &k.Top, &k.Bottom, &k.PageUp, &k.PageDown, &k.HalfUp, &k.HalfDown, &k.SectionBack, &k.SectionNext, &k.Comment} {
		b.SetEnabled(inPlan && len(m.blocks) > 0)
	}
	m.overviewKeys(&k, inOverview)
	m.factoryKeys(&k)
	// Esc clears a selection before it leaves.
	k.ClearSelection.SetEnabled(inPlan && m.selecting())
	if m.selecting() {
		k.Comment.SetHelp("c", "comment on selection")
	}
	m.commentKeys(&k, inPlan)
	// A comment on a part since rewritten has no text in the plan to edit.
	k.Edit.SetEnabled(inPlan && m.cursor < len(m.blocks) && !m.editing && !m.savingComments)
	k.SendComments.SetEnabled((inPlan || inOverview) && !m.savingComments && m.takesComments() &&
		(len(queuedComments(m.comments)) > 0 || m.pendingHandOff))
	k.SaveComment.SetEnabled(m.commenting)
	k.CancelComment.SetEnabled(m.commenting)
	m.ringKeys(&k)
	k.Resume.SetEnabled(m.resumeOffered())
	k.StopBuild.SetEnabled(m.stopOffered())
	m.endKeys(&k)
	if mergeOffered(m.flow, m.pr, m.prLoaded, m.merging) {
		k.SendPlan.SetHelp("ctrl+s", "merge PR")
		k.SendPlan.SetEnabled(true)
	}
	if m.diff != nil {
		return m.diffKeys(k)
	}
	return k
}

// backKeys sets the bindings that leave the screen, and returns whether no
// text is being handled (idle) and whether q works.
func (m Model) backKeys(k *keyMap) (idle, qWorks bool) {
	back := "back"
	if m.inbox {
		back = "back to plans"
	}
	idle = !m.commenting && !m.confirming && !m.askingReason && !m.selecting()
	qWorks = m.focus == panePlan || m.created
	k.Back = key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", back))
	if qWorks {
		k.Back = key.NewBinding(key.WithKeys("esc", "q"), key.WithHelp("esc", back))
	}
	k.Back.SetEnabled(m.back && idle)
	// A screen with no host quits on ctrl+c, and on q where no text is typed.
	// A hosted screen does not answer ctrl+c.
	k.Quit = key.NewBinding(key.WithKeys("ctrl+c"), key.WithHelp("ctrl+c", "quit"))
	if idle && qWorks {
		k.Quit = key.NewBinding(key.WithKeys("q", "ctrl+c"), key.WithHelp("q", "quit"))
	}
	k.Quit.SetEnabled(!m.back)
	return idle, qWorks
}

// ringKeys sets the bindings that move the keyboard around the ring.
func (m Model) ringKeys(k *keyMap) {
	k.Ring = focus.NewKeys()
	k.Tab = k.Ring.Next
	k.Tab.SetHelp("tab", m.focusHelp())
	// A ring of one has nowhere to go, unless the host's chat follows it.
	ringed := !m.commenting && (len(m.ringStops()) > 1 || m.chatStop)
	k.Ring.Next.SetEnabled(ringed)
	k.Ring.Prev.SetEnabled(ringed)
	k.Tab.SetEnabled(ringed)
}

// stopOffered is whether S is offered now.
func (m Model) stopOffered() bool {
	return m.stopOwed() && !m.releasing && !m.commenting && !m.confirming && !m.askingReason
}

// resumeOffered is whether R is offered now.
func (m Model) resumeOffered() bool {
	return m.created && !m.commenting && !m.confirming && !m.askingReason &&
		!m.claiming && m.resumable().Kind == planstate.ResumeClaim
}

// requestKeys enables the request's keys: the left pane has an input to type in,
// and a new line to type, until the plan exists.
func (m Model) requestKeys(k *keyMap) {
	inRequest := m.focus == paneOverview && !m.created && !m.commenting
	for _, b := range []*key.Binding{&k.Send, &k.RequestPageUp, &k.RequestPageDown} {
		b.SetEnabled(inRequest)
	}
	switch m.field {
	case fieldRequest:
	case fieldCreate:
		k.Send.SetHelp("enter", "create plan")
	case fieldTitle, fieldFactory:
		k.Send.SetHelp("enter", "next")
	}
	k.Send.SetEnabled(inRequest && (!m.creating || m.field != fieldCreate))
	k.Newline.SetEnabled((inRequest && m.field == fieldRequest) || m.commenting)
}

// factoryKeys enables ↑/↓ while the new plan's keyboard is on a Factory box
// that has a choice to move.
func (m Model) factoryKeys(k *keyMap) {
	if m.focus != paneOverview || m.created || m.commenting || m.field != fieldFactory || len(m.factories) == 0 {
		return
	}
	k.Up.SetEnabled(true)
	k.Down.SetEnabled(true)
}

// endKeys enables the keys that end the plan: end, its reasons, and
// delete.
func (m Model) endKeys(k *keyMap) {
	// The plan and the Overview, the pane a plan opens on once it is being
	// built, both end and delete it; the request has an input to type in.
	idle := (m.focus == panePlan || m.created) && !m.commenting && !m.confirming && !m.askingReason && !m.ending && !m.deleting
	k.End.SetEnabled(idle && m.created && m.state != "" && !m.flow.Ended)
	k.DeletePlan.SetEnabled(idle && m.created && !m.flow.Claimed)
	for _, b := range []*key.Binding{&k.EndComplete, &k.EndCanceled, &k.EndWontDo, &k.EndDuplicate} {
		b.SetEnabled(m.askingReason)
	}
	k.Chat.SetEnabled(m.chatKey && !m.commenting)
	k.Zoom.SetEnabled(m.width > 0)
}

// focusHelp is where tab goes: the next stop in the ring, or the chat when
// the host's chat follows the last stop.
func (m Model) focusHelp() string {
	next, wrapped := focus.Step(m.ringStops(), m.current(), false)
	if wrapped && m.chatStop {
		return "chat"
	}
	return next.String()
}

// overviewKeys enables the Overview's keys, inOverview being whether it has
// the keyboard.
func (m Model) overviewKeys(k *keyMap, inOverview bool) {
	k.Open.SetEnabled(false)
	if !inOverview {
		return
	}
	// The move keys go over the rows, and the page keys scroll them.
	rows := m.overviewRows()
	k.Up.SetEnabled(len(rows) > 1)
	k.Down.SetEnabled(len(rows) > 1)
	for _, b := range []*key.Binding{&k.Top, &k.Bottom, &k.PageUp, &k.PageDown, &k.HalfUp, &k.HalfDown} {
		b.SetEnabled(true)
	}
	if m.overviewCursor >= len(rows) {
		return
	}
	r := rows[m.overviewCursor]
	switch r.kind {
	case rowOutcome:
		m.expandKey(k, "outcome", m.outcomeFolds || m.expanded["outcome"])
	case rowStage:
		m.expandKey(k, r.stage, m.stageHasLog(r.stage))
	case rowPR:
		k.Open.SetEnabled(true)
		k.Open.SetHelp("enter", "view diff")
	case rowSubFlow, rowRelated:
		// A relative opens only in a host that can open another plan.
		k.Open.SetEnabled(m.inbox)
		k.Open.SetHelp("enter", "open plan")
	}
}

// expandKey offers enter on a row that opens and closes, when it has
// something to show.
func (m Model) expandKey(k *keyMap, id string, can bool) {
	k.Open.SetEnabled(can)
	if m.expanded[id] {
		k.Open.SetHelp("enter", "collapse")
		return
	}
	k.Open.SetHelp("enter", "expand")
}

// commentKeys enables the keys that act on the plan's comments, inPlan being
// whether the plan has the keyboard.
func (m Model) commentKeys(k *keyMap, inPlan bool) {
	// While the queued comments are saved they stay as they are: the save
	// drops them as it saves them, so one changed meanwhile would be lost.
	k.Comment.SetEnabled(k.Comment.Enabled() && !m.onResolved(m.cursor) && !m.savingComments)
	k.Delete.SetEnabled(inPlan && !m.selecting() && !m.savingComments && m.commentAt(m.cursor) >= 0)
	hasID := func() bool {
		i := m.commentAt(m.cursor)
		return i >= 0 && m.comments[i].id != ""
	}
	k.Resolve.SetEnabled(inPlan && !m.selecting() && !m.savingComments && hasID())
	// n has nowhere to go with nothing commented below the cursor, so the
	// footer does not offer it there.
	hasNext := inPlan && m.nextComment() != m.cursor
	hasPrev := inPlan && m.prevComment() != m.cursor
	k.Next.SetEnabled(hasNext)
	k.Prev.SetEnabled(hasPrev)
	if hasNext && hasPrev {
		// One hint for both, as the paging keys have.
		k.Next.SetHelp("n/N", "next/prev comment")
		k.prevUnlisted = true
	}
}

// ShortHelp is the footer's hints, most useful first: the footer drops hints
// from the end until it fits.
func (k keyMap) ShortHelp() []key.Binding {
	prev := k.Prev
	if k.prevUnlisted {
		prev.SetEnabled(false)
	}
	// In the Overview the cursor's keys come first, move before open.
	moves := []key.Binding{k.Open, k.Comment, k.Edit, k.Next, k.SendComments, k.ClearSelection, k.Up}
	if k.Open.Enabled() {
		moves = []key.Binding{k.Up, k.Open, k.SendComments}
	}
	if k.showKeys {
		return []key.Binding{k.Help, k.Quit, k.Chat, k.Switch}
	}
	if k.diffOpen {
		return []key.Binding{k.DiffClose, k.SendPlan, k.Up}
	}
	hints := []key.Binding{
		k.SaveComment, k.CancelComment,
		k.Send, k.Newline,
	}
	hints = append(hints, moves...)
	// The tab hint follows the focused control's own keys: truncation from
	// the right drops the screen-wide accelerators first.
	return append(hints,
		k.Tab, k.Switch, k.SendPlan, k.Resume, k.StopBuild, k.Back, k.Quit, k.Chat, k.Zoom, k.End, k.DeletePlan,
		k.SectionBack, k.Delete, k.Resolve, prev, k.ExtendUp, k.PageUp, k.RequestPageUp, k.Help,
	)
}

// FullHelp is every key, grouped, for the key list.
func (k keyMap) FullHelp() [][]key.Binding {
	return [][]key.Binding{
		{k.Up, k.Top, k.PageUp, k.HalfUp, k.SectionBack, k.ExtendUp, k.ClearSelection},
		{k.Comment, k.Edit, k.Delete, k.Resolve, k.Next, k.SendComments},
		{k.Ring.Next, k.Ring.Prev, k.Open, k.SendPlan, k.Resume, k.StopBuild, k.End, k.DeletePlan, k.Switch, k.Chat},
		{k.Back, k.Quit, k.Help},
	}
}
