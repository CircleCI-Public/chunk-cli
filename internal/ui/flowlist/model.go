// Package flowlist is the read-only flow list component. Its host forwards
// messages to it, renders Content, and handles the messages it emits.
package flowlist

import (
	"cmp"
	"context"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/CircleCI-Public/chunk-cli/internal/circleci"
	"github.com/CircleCI-Public/chunk-cli/internal/planstate"
	"github.com/CircleCI-Public/chunk-cli/internal/ui"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/plan"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/theme"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/zoom"
)

// OpenMsg asks the host to open a flow's plan workspace. ID is the flow's,
// which is its plan's.
type OpenMsg struct{ ID, Title string }

// NewMsg asks the host to start a new plan workspace.
type NewMsg struct{}

// ResumeMsg asks the host to have the default worker claim the flow's plan.
type ResumeMsg struct{ ID, Title string }

// DeleteMsg asks the host to delete a flow's plan, once the list has had a yes.
type DeleteMsg struct{ ID, Title string }

// QuitMsg asks the host to quit after checking for unsent workspace input.
type QuitMsg struct{}

type refreshMsg struct{}
type pollMsg struct{ generation uint64 }
type listedMsg struct {
	flows      []circleci.Flow
	err        error
	parents    map[string]string
	parentsErr error
}
type previewedMsg struct {
	id         string
	generation uint64
	structure  plan.Structure
	comments   []circleci.PlanComment
	err        error
	// blockers are the flow's blockers, read with its preview.
	blockers    []planstate.Blocker
	blockersErr error
	// worker is the worker that claimed the flow, as workerFor says, read with
	// its preview; nil when none was read or the read failed.
	worker    *plan.Worker
	workerFor string
	// lines is structure rendered for key, when the fetch rendered it.
	lines []string
	key   renderKey
}

// renderedMsg is a flow's cached structure rendered for key, off the UI goroutine.
type renderedMsg struct {
	id    string
	key   renderKey
	lines []string
}

// Model is a Bubble Tea component, not a standalone tea.Model.
type Model struct {
	ctx     context.Context
	list    func(context.Context) ([]circleci.Flow, error)
	preview func(context.Context, string) (plan.Structure, []circleci.PlanComment, error)
	parents func(context.Context) (map[string]string, error)
	// blockers reads a flow's blockers along with its preview; nil when the
	// host has none to read, so every flow has none.
	blockers func(context.Context, string) ([]planstate.Blocker, error)
	// workers reads the worker that claims a flow, along with its preview; nil
	// when the host has none to read.
	workers func(ctx context.Context, flowID string) (*plan.Worker, error)
	flows   []circleci.Flow
	// parentOf is each sub-plan's parent plan ID, from the last list.
	parentOf   map[string]string
	parentsErr error
	// phases are the phases outside phaseOrder, in the order the list
	// first saw them. They are kept across refreshes, so a sub-group does
	// not move when its first flow leaves and comes back.
	phases []string
	id     string
	note   string
	// chatKey is whether the host offers ctrl+o, for the help bar.
	chatKey bool
	// chatStop is whether the host's chat follows the list, for the tab hint.
	chatStop bool
	// away is whether the keyboard is elsewhere (the chat has it).
	away   bool
	width  int
	height int
	dark   bool
	styles theme.Styles

	// zoomed is whether the selected flow's preview is shown alone, at the
	// full width. zoomView scrolls it.
	zoomed   bool
	zoomedID string // the flow zoom began on; zoom ends if another is selected
	zoomView viewport.Model

	// ask is the ID of the flow a delete question is open about, and
	// askTitle its title as asked. deleting is the flow the host is deleting.
	ask, askTitle, deleting string
	// showKeys is whether every key is listed in place of the panes.
	showKeys bool

	loaded, listing bool
	listErr         error
	pollGeneration  uint64

	previewID         string
	previewGeneration uint64
	previewing        bool
	previewLoaded     bool
	previewErr        error
	// cache is each flow's last preview and its render, by flow ID, so
	// selecting a flow again shows it while a fresh one loads. Only Update
	// writes it, on the Bubble Tea goroutine.
	cache map[string]cached
	// render is plan.Lines unless a test replaces it.
	render func(s plan.Structure, width int, dark bool) []string
}

// cached is a flow's last preview, and its structure as rendered for key.
type cached struct {
	structure plan.Structure
	// gen is the generation of the preview that first read structure, which
	// is what a render of it is keyed on.
	gen      uint64
	comments []circleci.PlanComment
	lines    []string
	key      renderKey
	// pending is the key of a render in flight, so one is not started twice.
	pending renderKey
	// blockers are the flow's blockers as the last preview read them;
	// blockersOK is whether that read succeeded.
	blockers   []planstate.Blocker
	blockersOK bool
	// worker is the worker the last preview read for the flow that workerFor
	// names, nil when that read failed or found none; workerFor is "" before
	// any read. A claim by another worker, or none, makes it stale.
	worker    *plan.Worker
	workerFor string
}

// renderKey is what a rendered preview depends on.
type renderKey struct {
	gen   uint64
	width int
	dark  bool
}

// New creates a list of the flows list returns, each previewed with
// preview. Both callbacks must honor ctx cancellation.
func New(ctx context.Context, list func(context.Context) ([]circleci.Flow, error), preview func(context.Context, string) (plan.Structure, []circleci.PlanComment, error)) Model {
	zoomView := viewport.New()
	zoomView.KeyMap = viewport.KeyMap{}
	return Model{
		ctx: ctx, list: list, preview: preview, width: 80, height: 24, dark: true, styles: theme.New(true),
		cache: map[string]cached{}, render: plan.Lines, zoomView: zoomView,
	}
}

// Zoomed is whether the selected flow's preview is shown fullscreen.
func (m Model) Zoomed() bool { return m.zoomed }

// SetZoom ends full screen when on is false; it cannot begin one.
func (m *Model) SetZoom(on bool) {
	if !on {
		m.zoomed = false
	}
}

// WithParents has the list read each flow's parent plan with parents, a
// map from plan ID to its parent's ID, after each successful list. A flow
// whose parent is listed is drawn as its sub-plan.
func (m Model) WithParents(parents func(context.Context) (map[string]string, error)) Model {
	m.parents = parents
	return m
}

// WithBlockers has the list read the selected flow's blockers with
// blockers, along with its preview, so it offers to resume a flow only once
// they have loaded and every one is done. Without it, no flow has blockers.
func (m Model) WithBlockers(blockers func(context.Context, string) ([]planstate.Blocker, error)) Model {
	m.blockers = blockers
	return m
}

// WithWorkers has the list read the worker that claims the selected flow with
// read, along with its preview, so the line for a claimed flow says what that
// worker is doing. Without it, a claimed flow's line only names its worker's
// ID. The read is made once for each preview of a flow that has a worker, and
// a worker read for one flow's claim is never shown for another's.
func (m Model) WithWorkers(read func(ctx context.Context, flowID string) (*plan.Worker, error)) Model {
	m.workers = read
	return m
}

// Init requests the first list. Polling starts when that request finishes.
func (m Model) Init() tea.Cmd { return m.Refresh() }

// WithNote sets the host's note, lines under the help bar, one per line of
// note. An empty note clears it.
func (m Model) WithNote(note string) Model {
	var lines []string
	for _, line := range strings.Split(note, "\n") {
		if line = oneLine(line); line != "" {
			lines = append(lines, line)
		}
	}
	m.note = strings.Join(lines, "\n")
	return m
}

// WithChatKey has the help bar name ctrl+o, for a host that opens
// its chat with it.
func (m Model) WithChatKey() Model {
	m.chatKey = true
	return m
}

// WithDeleting names the flow the host is deleting, which the list does not
// offer to delete again. An empty ID clears it.
func (m Model) WithDeleting(id string) Model {
	m.deleting = id
	return m
}

func (m Model) deletable() bool {
	f, ok := m.selected()
	return ok && !f.Claimed() && f.ID != m.deleting
}

// Flows is the open flows as the list last read them.
func (m Model) Flows() []circleci.Flow { return slices.Clone(m.flows) }

// Len is how many open flows the list shows.
func (m Model) Len() int { return len(m.flows) }

// Refresh requests fresh list and preview data. Concurrent refresh requests
// coalesce; only one list callback can be in flight at a time.
func (m Model) Refresh() tea.Cmd {
	return func() tea.Msg {
		if m.ctx.Err() != nil {
			return nil
		}
		return refreshMsg{}
	}
}

// Select selects a flow.
// The next Update starts its preview; hosts can issue Refresh after Select
// to start that update immediately when returning from a workspace.
func (m Model) Select(id string) Model {
	for _, f := range m.flows {
		if f.ID == id {
			m.id = id
			return m
		}
	}
	return m
}

// Update advances the component. Navigation and quit requests are commands;
// the host decides whether it is safe to leave a workspace or end the program.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	if m.ctx.Err() != nil {
		return m, nil
	}
	var cmds []tea.Cmd
	refreshPreview := false
	switch msg := msg.(type) {
	case tea.MouseMsg:
		// The key list has nothing to click.
		if m.showKeys {
			return m, nil
		}
	case tea.WindowSizeMsg:
		m.width, m.height = max(msg.Width, 0), max(msg.Height, 0)
	case tea.BackgroundColorMsg:
		m.dark = msg.IsDark()
		m.styles = theme.New(m.dark)
	case refreshMsg:
		cmds = append(cmds, m.startList())
	case pollMsg:
		if msg.generation == m.pollGeneration {
			cmds = append(cmds, m.startList())
		}
	case listedMsg:
		m.listing = false
		m.listErr = msg.err
		if msg.err == nil {
			m.flows = stableFlows(m.flows, msg.flows)
			m.phases = seenPhases(m.phases, m.flows)
			m.parentOf, m.parentsErr = msg.parents, msg.parentsErr
			if msg.parentsErr != nil {
				m.parentOf = nil
			}
			m.loaded = true
			maps.DeleteFunc(m.cache, func(id string, _ cached) bool {
				return !slices.ContainsFunc(m.flows, func(f circleci.Flow) bool { return f.ID == id })
			})
			m.keepSelection()
			m.dropGoneQuestions()
			refreshPreview = true
		}
		cmds = append(cmds, m.poll())
	case previewedMsg:
		if msg.id == m.id && msg.generation == m.previewGeneration {
			m.previewing = false
			m.previewErr = msg.err
			if msg.err == nil {
				// Lines and key stay unless the fetch rendered the structure
				// for the pane as it is now, so an equal structure does not
				// render again and a render for an old size or style is
				// dropped.
				entry := m.cache[msg.id]
				entry.structure, entry.gen = nextStructure(entry, msg.structure, msg.generation)
				entry.comments = msg.comments
				entry.blockers, entry.blockersOK = msg.blockers, msg.blockersErr == nil
				entry.worker, entry.workerFor = msg.worker, msg.workerFor
				if msg.lines != nil && msg.key == m.renderKey(entry) {
					entry.lines, entry.key = msg.lines, msg.key
				}
				m.cache[msg.id] = entry
				m.previewLoaded = true
			}
		}
	case renderedMsg:
		if entry, ok := m.cache[msg.id]; ok {
			if entry.pending == msg.key {
				entry.pending = renderKey{}
			}
			if msg.key == m.renderKey(entry) {
				entry.lines, entry.key = msg.lines, msg.key
			}
			m.cache[msg.id] = entry
		}
	case tea.KeyPressMsg:
		cmds = append(cmds, m.key(msg))
	}
	if m.previewID != m.id {
		m.previewID = m.id
		m.previewGeneration++
		m.previewing, m.previewErr = false, nil
		// A flow previewed before shows that preview while a fresh one loads.
		_, m.previewLoaded = m.cache[m.id]
		refreshPreview = true
	}
	m.syncZoom()
	// Before startPreview, so the fetch knows a render is already in flight.
	cmds = append(cmds, m.renderPreview())
	if m.id != "" && !m.previewing && (refreshPreview || !m.previewLoaded && m.previewErr == nil) {
		cmds = append(cmds, m.startPreview())
	}
	return m, tea.Batch(cmds...)
}

// nextStructure is the structure and generation entry has after a preview of
// generation read structure: the same generation when the structure is the one
// it had, so an unchanged plan is not rendered again.
func nextStructure(entry cached, structure plan.Structure, generation uint64) (plan.Structure, uint64) {
	if reflect.DeepEqual(entry.structure, structure) {
		return entry.structure, entry.gen
	}
	return structure, generation
}

func noBlocks(s plan.Structure) bool { return len(s.Sections) == 0 && s.Units == nil }

// renderKey is the key entry's structure rendered for the preview pane as it
// is now would have: the zero key when the pane is not drawn or there is
// nothing to draw.
func (m Model) renderKey(entry cached) renderKey {
	w := m.textWidth()
	if w == 0 || noBlocks(entry.structure) {
		return renderKey{}
	}
	return renderKey{gen: entry.gen, width: w, dark: m.dark}
}

// textWidth is the width the preview's text is rendered at: the whole
// screen when zoomed, else the pane's inside its padding; 0 when the pane is
// not drawn.
func (m Model) textWidth() int {
	if m.zoomed {
		return m.width
	}
	if w := m.previewWidth(); w > 0 {
		return w - 4
	}
	return 0
}

// renderPreview starts a render of the selected flow's cached plan structure,
// unless it was rendered, or is being rendered, for the same preview, width and
// style. One render of a large plan takes longer than a frame, so it runs
// off the UI goroutine; the cached lines show until it returns.
func (m *Model) renderPreview() tea.Cmd {
	entry, ok := m.cache[m.id]
	if m.id == "" || !ok {
		return nil
	}
	key := m.renderKey(entry)
	if key == (renderKey{}) || entry.key == key || entry.pending == key {
		return nil
	}
	entry.pending = key
	m.cache[m.id] = entry
	ctx, render, id, structure := m.ctx, m.render, m.id, entry.structure
	return func() tea.Msg {
		if ctx.Err() != nil {
			return nil
		}
		return renderedMsg{id: id, key: key, lines: render(structure, key.width, key.dark)}
	}
}

func (m *Model) startList() tea.Cmd {
	if m.listing {
		return nil
	}
	m.listing = true
	m.pollGeneration++ // Invalidates an earlier timer after a host refresh.
	ctx, list, parents := m.ctx, m.list, m.parents
	return func() tea.Msg {
		if ctx.Err() != nil {
			return nil
		}
		flows, err := list(ctx)
		msg := listedMsg{flows: flows, err: err}
		if err == nil && parents != nil {
			msg.parents, msg.parentsErr = parents(ctx)
		}
		return msg
	}
}

func (m Model) poll() tea.Cmd {
	return func() tea.Msg {
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		select {
		case <-m.ctx.Done():
			return nil
		case <-timer.C:
			return pollMsg{generation: m.pollGeneration}
		}
	}
}

func (m *Model) startPreview() tea.Cmd {
	m.previewing = true
	m.previewGeneration++
	ctx, preview, blockers, render, id, generation := m.ctx, m.preview, m.blockers, m.render, m.id, m.previewGeneration
	// The worker is read for the claim the flow has now.
	workers, workerID := m.workers, ""
	if f, ok := m.selected(); ok {
		workerID = f.WorkerID
	}
	// The fetch renders its text for the pane as it is now, off the UI
	// goroutine, unless that render is cached or in flight already.
	entry := m.cache[id]
	have := entry.key
	if entry.pending != (renderKey{}) {
		have = entry.pending
	}
	width, dark := m.textWidth(), m.dark
	drawn := width > 0
	return func() tea.Msg {
		if ctx.Err() != nil {
			return nil
		}
		structure, comments, err := preview(ctx, id)
		msg := previewedMsg{id: id, generation: generation, structure: structure, comments: comments, err: err}
		if err == nil && blockers != nil {
			msg.blockers, msg.blockersErr = blockers(ctx, id)
		}
		if err == nil && workers != nil && workerID != "" {
			// A failed read leaves the worker nil: it is then said to be unreadable.
			msg.workerFor = workerID
			if w, werr := workers(ctx, id); werr == nil {
				msg.worker = w
			}
		}
		_, gen := nextStructure(entry, structure, generation)
		key := renderKey{gen: gen, width: width, dark: dark}
		if err == nil && drawn && !noBlocks(structure) && key != have {
			msg.lines, msg.key = render(structure, width, dark), key
		}
		return msg
	}
}

// dropGoneQuestions closes the delete question about a flow the list no
// longer has.
func (m *Model) dropGoneQuestions() {
	has := func(id string) bool {
		return slices.ContainsFunc(m.flows, func(f circleci.Flow) bool { return f.ID == id })
	}
	if m.ask != "" && !has(m.ask) {
		m.ask, m.askTitle = "", ""
	}
}

// syncZoom ends full screen when its flow is gone, and else sizes and fills
// the zoomed preview.
func (m *Model) syncZoom() {
	if !m.zoomed {
		return
	}
	if f, ok := m.selected(); !ok || f.ID != m.zoomedID {
		m.zoomed = false // the flow went away
		return
	}
	m.zoomView.SetWidth(m.width)
	m.zoomView.SetHeight(max(0, m.height-zoom.Rows(m.height)))
	m.zoomView.SetContentLines(m.previewLines(m.width, m.height))
}

// beginZoom starts full screen on the zoom key, and is whether the key was
// the zoom key's: an open question is answered by its own keys alone, so it
// swallows the key without zooming.
func (m *Model) beginZoom(msg tea.KeyPressMsg, k keyMap) bool {
	if m.showKeys || !key.Matches(msg, zoom.NewKeys().Toggle) {
		return false
	}
	if m.ask != "" || !k.Zoom.Enabled() {
		return m.ask != ""
	}
	m.zoomed, m.zoomedID = true, m.id
	m.zoomView.GotoTop()
	return true
}

// zoomKey handles a key in full screen: only leaving, quitting and scrolling.
func (m *Model) zoomKey(msg tea.KeyPressMsg, k keyMap) tea.Cmd {
	zk := zoom.NewKeys()
	switch {
	case key.Matches(msg, zk.Toggle, zk.Leave):
		m.zoomed = false
	case key.Matches(msg, k.ForceQuit):
		return func() tea.Msg { return QuitMsg{} }
	default:
		zoom.Scroll(zk, msg, &m.zoomView) // scroll keys move the preview, not the selection
	}
	return nil
}

func (m *Model) key(msg tea.KeyPressMsg) tea.Cmd {
	k := m.keys()
	if m.zoomed {
		return m.zoomKey(msg, k)
	}
	if handled := m.beginZoom(msg, k); handled {
		return nil
	}
	// An open question takes the key first; it deletes only on a yes, its default being no.
	if m.ask != "" {
		id, title := m.ask, m.askTitle
		m.ask, m.askTitle = "", ""
		if ui.ConfirmYes(msg.String(), false) && slices.ContainsFunc(m.flows, func(f circleci.Flow) bool { return f.ID == id }) {
			return func() tea.Msg { return DeleteMsg{ID: id, Title: title} }
		}
		return nil
	}
	if m.showKeys {
		switch {
		case key.Matches(msg, k.Help) || msg.String() == "esc":
			m.showKeys = false
		case key.Matches(msg, k.Quit):
			return func() tea.Msg { return QuitMsg{} }
		}
		return nil
	}
	switch {
	case key.Matches(msg, k.Help):
		m.showKeys = true
		return nil
	case key.Matches(msg, k.Delete):
		if f, ok := m.selected(); ok && m.deletable() {
			m.ask, m.askTitle = f.ID, f.Title
		}
		return nil
	case key.Matches(msg, k.Quit):
		return func() tea.Msg { return QuitMsg{} }
	case key.Matches(msg, k.Open):
		if f, ok := m.selected(); ok {
			return func() tea.Msg { return OpenMsg{ID: f.ID, Title: f.Title} }
		}
		return nil
	case key.Matches(msg, k.Resume):
		f, _ := m.selected()
		if m.resume().Kind == planstate.ResumeClaim {
			return func() tea.Msg { return ResumeMsg{ID: f.ID, Title: f.Title} }
		}
		return nil
	case key.Matches(msg, k.Down):
		m.move(1)
	case key.Matches(msg, k.Up):
		m.move(-1)
	case key.Matches(msg, k.PageDown):
		m.move(m.pageFlows())
	case key.Matches(msg, k.PageUp):
		m.move(-m.pageFlows())
	case key.Matches(msg, k.HalfDown):
		m.move(max(1, m.pageFlows()/2))
	case key.Matches(msg, k.HalfUp):
		m.move(-max(1, m.pageFlows()/2))
	case key.Matches(msg, k.Bottom):
		flows, _ := m.visible()
		m.move(len(flows))
	case key.Matches(msg, k.Top):
		flows, _ := m.visible()
		m.move(-len(flows))
	case key.Matches(msg, k.New):
		return func() tea.Msg { return NewMsg{} }
	}
	return nil
}

// pageFlows is how many flows a page moves: half the rows the list shows,
// since a flow takes two lines.
func (m Model) pageFlows() int {
	return max(1, (m.height-len(m.footerLines())-2)/2)
}

// selected is the selected flow, if the list shows it.
func (m Model) selected() (circleci.Flow, bool) {
	flows, _ := m.visible()
	for _, f := range flows {
		if f.ID == m.id {
			return f, true
		}
	}
	return circleci.Flow{}, false
}

// ResumeLine is what resuming the selected flow does or why it can't, on one
// line and free of escapes, for the host to show; "" when there is nothing to
// say, as before the selected flow's blockers have loaded.
func (m Model) ResumeLine() string { return oneLine(m.resume().Line()) }

// resume is whether chunk resumes the selected flow, and how: nothing until
// its blockers have loaded, so a blocked flow is never offered on a guess.
func (m Model) resume() planstate.Resume {
	f, ok := m.selected()
	entry := m.cache[m.id]
	if !ok || !entry.blockersOK {
		return planstate.Resume{}
	}
	blockers := make([]planstate.Blocker, len(entry.blockers))
	for i, b := range entry.blockers {
		blockers[i] = planstate.Blocker{Title: oneLine(b.Title), State: oneLine(b.State), Outcome: oneLine(b.Outcome), Active: b.Active}
	}
	return planstate.ResumeOf(planstate.ResumeFacts{
		PlanID:        oneLine(f.ID),
		State:         oneLine(f.State),
		Ended:         f.Phase == circleci.PhaseEnded,
		Holder:        oneLine(f.SessionID),
		Worker:        oneLine(f.WorkerID),
		WorkerLine:    workerLine(f, entry),
		WaitingOn:     oneLine(f.WaitingOn),
		Blockers:      blockers,
		BlockersKnown: true,
	})
}

// workerLine is the line for the worker that claims f, as the last preview
// read it: what the worker is doing, or that it can't be read. It is "" for a
// flow no worker claims, and before the worker has been read for the claim f has
// now, so a worker read for another claim is never shown.
func workerLine(f circleci.Flow, entry cached) string {
	id := oneLine(f.WorkerID)
	if id == "" || entry.workerFor != f.WorkerID {
		return ""
	}
	if entry.worker == nil || entry.worker.Unread != "" {
		return "Worker " + id + " can't be read"
	}
	return plan.WorkerLine(entry.worker, f.SessionID)
}

func (m *Model) move(step int) {
	flows, _ := m.visible()
	for i, f := range flows {
		if f.ID == m.id {
			m.id = flows[max(0, min(i+step, len(flows)-1))].ID
			return
		}
	}
}

func (m *Model) keepSelection() {
	flows, _ := m.visible()
	for _, f := range flows {
		if f.ID == m.id {
			return
		}
	}
	m.id = ""
	if len(flows) > 0 {
		m.id = flows[0].ID
	}
}

// group is where flow f goes in the list: flows are grouped by who factory
// waits on, so whatever waits on the developer, even a plan not yet
// started, is found in one place.
func group(f circleci.Flow) int {
	waitingOn := oneLine(f.WaitingOn)
	switch {
	case waitingOn == planstate.Human:
		return 0
	case oneLine(f.State) == planstate.Init:
		return 2
	case waitingOn == planstate.Session, waitingOn == planstate.Daemon:
		return 1
	}
	return 3
}

// phaseOrder is how the steps chunk knows sort within a group;
// others follow in the order they first appear.
var phaseOrder = []string{"Planning", "Building"}

// phase is the sub-group flow f goes in within the first two groups: the
// label of its state, or "" in the others.
func phase(f circleci.Flow) string {
	if g := group(f); g != 0 && g != 1 {
		return ""
	}
	return planstate.Step(oneLine(f.State))
}

// samePhase is whether a and b are one sub-group.
func samePhase(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// seenPhases is known with the phases of flows that are in neither
// phaseOrder nor known appended, in the order flows has them.
func seenPhases(known []string, flows []circleci.Flow) []string {
	for _, f := range flows {
		p := phase(f)
		match := func(o string) bool { return samePhase(o, p) }
		if p == "" || slices.ContainsFunc(phaseOrder, match) || slices.ContainsFunc(known, match) {
			continue
		}
		known = append(known, p)
	}
	return known
}

// phaseRank is where phase p sorts within an actor group.
func (m Model) phaseRank(p string) int {
	match := func(o string) bool { return samePhase(o, p) }
	if i := slices.IndexFunc(phaseOrder, match); i >= 0 {
		return i
	}
	if i := slices.IndexFunc(m.phases, match); i >= 0 {
		return len(phaseOrder) + i
	}
	return len(phaseOrder) + len(m.phases)
}

// visible is the flows in the order the list shows them, and how deep each
// is drawn under its parent: by actor group, then by phase, then with each
// sub-plan after a parent in its sub-group, then in the order the list
// keeps them.
func (m Model) visible() ([]circleci.Flow, map[string]int) {
	sorted := slices.Clone(m.flows)
	slices.SortStableFunc(sorted, func(a, b circleci.Flow) int {
		if c := cmp.Compare(group(a), group(b)); c != 0 {
			return c
		}
		return cmp.Compare(m.phaseRank(phase(a)), m.phaseRank(phase(b)))
	})
	out := make([]circleci.Flow, 0, len(sorted))
	depth := make(map[string]int)
	for len(sorted) > 0 {
		n := 1
		for n < len(sorted) && m.sameSubGroup(sorted[0], sorted[n]) {
			n++
		}
		out = m.nest(out, sorted[:n], depth)
		sorted = sorted[n:]
	}
	return out, depth
}

// sameSubGroup is whether a and b are listed under one heading.
func (m Model) sameSubGroup(a, b circleci.Flow) bool {
	return group(a) == group(b) && m.phaseRank(phase(a)) == m.phaseRank(phase(b))
}

// nest appends run, the flows of one sub-group, to out depth-first: each
// flow whose parent is not in run, in order, then its sub-plans in run,
// recursively. It records the depth of each one below the first level.
func (m Model) nest(out, run []circleci.Flow, depth map[string]int) []circleci.Flow {
	in := make(map[string]bool, len(run))
	for _, f := range run {
		in[f.ID] = true
	}
	children := make(map[string][]circleci.Flow)
	var roots []circleci.Flow
	for _, f := range run {
		if p := m.parentOf[f.ID]; p != f.ID && in[p] {
			children[p] = append(children[p], f)
			continue
		}
		roots = append(roots, f)
	}
	visited := make(map[string]bool, len(run))
	var walk func(f circleci.Flow, d int)
	walk = func(f circleci.Flow, d int) {
		if visited[f.ID] {
			return
		}
		visited[f.ID] = true
		out = append(out, f)
		if d > 0 {
			depth[f.ID] = d
		}
		for _, c := range children[f.ID] {
			walk(c, d+1)
		}
	}
	for _, f := range roots {
		walk(f, 0)
	}
	// Flows whose parents form a cycle have no root; they follow in order.
	for _, f := range run {
		walk(f, 0)
	}
	return out
}

// parentTitle is the title of id's parent when the parent is listed, else "".
func (m Model) parentTitle(id string) string {
	p, ok := m.parentOf[id]
	if !ok || p == id {
		return ""
	}
	for _, f := range m.flows {
		if f.ID != p {
			continue
		}
		if t := oneLine(f.Title); t != "" {
			return t
		}
		return "Untitled plan"
	}
	return ""
}

// Keep surviving rows in their original order, updating their fields in place.
// New rows append within their group; timestamps never move the cursor.
func stableFlows(old, fresh []circleci.Flow) []circleci.Flow {
	byID := make(map[string]circleci.Flow, len(fresh))
	for _, f := range fresh {
		byID[f.ID] = f
	}
	out := make([]circleci.Flow, 0, len(fresh))
	for _, f := range old {
		if next, ok := byID[f.ID]; ok {
			out = append(out, next)
			delete(byID, f.ID)
		}
	}
	for _, f := range fresh {
		if next, ok := byID[f.ID]; ok {
			out = append(out, next)
			delete(byID, f.ID)
		}
	}
	return out
}

// Strip terminal escapes and controls from server text and pasted input.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		if r == '\t' || r == '\r' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, ansi.Strip(s))
}

// FocusEdge is whether tab (shift+tab when back) would leave the list: always,
// it being the only control, with no modal interaction open.
func (m Model) FocusEdge(_ bool) bool {
	return !m.showKeys && !m.zoomed && m.ask == ""
}

// FocusEnd puts the keyboard on the list's only control, and so moves nothing.
func (m Model) FocusEnd(_ bool) (Model, tea.Cmd) { return m, nil }

// WithChatStop is whether the host's chat follows the list, for the footer's
// tab hint.
func (m Model) WithChatStop(on bool) Model {
	m.chatStop = on
	return m
}

// SetKeyboard is whether the list has the keyboard: off, it draws no focused pane.
func (m Model) SetKeyboard(on bool) (Model, tea.Cmd) {
	m.away = !on
	return m, nil
}
