package watch

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"

	"github.com/CircleCI-Public/chunk-cli/internal/gitutil"
	"github.com/CircleCI-Public/chunk-cli/internal/telemetry"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/chat"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/flowlist"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/plan"
)

// OpenedPlan is a plan workspace an opener made. Root is the project a new
// plan is made in, "" for an existing plan, which needs no checkout.
type OpenedPlan struct {
	Store plan.Store
	Root  string
}

// PlanOpener opens a workspace: the store its plan and comments are kept in.
// An empty id creates a plan once its title and request are sent; otherwise
// the store addresses the existing plan. root is the project the dashboard was
// opened in, where a new plan is made.
type PlanOpener func(ctx context.Context, root, id string) (OpenedPlan, error)

type planReadyMsg struct {
	// id is the plan's, or "" for a new plan.
	id, root, title string
	store           plan.Store
	err             error
	// brief is the plan brief a new plan opens with, nil for none.
	brief *chat.BriefMsg
}

type planWorkspace struct {
	screen plan.Model
	store  plan.Store
	root   string
}

// workspaceMsg routes every asynchronous result, including polls and comment
// saves, to the screen that issued it rather than whichever is visible now.
type workspaceMsg struct {
	key uint64
	msg tea.Msg
}

func workspaceCmd(key uint64, cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	return func() tea.Msg {
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			cmds := make([]tea.Cmd, len(batch))
			for i, c := range batch {
				cmds[i] = workspaceCmd(key, c)
			}
			return tea.BatchMsg(cmds)
		}
		return workspaceMsg{key: key, msg: msg}
	}
}

// WithPlans returns a copy of m that opens plans with open. root is the
// project the dashboard was opened in, or "" outside one, where new plans
// are made.
func (m Model) WithPlans(ctx context.Context, root string, open PlanOpener) Model {
	m.planCtx, m.root, m.planner = ctx, root, open
	m.planWorkspaces = make(map[uint64]*planWorkspace)
	return m
}

// WithPlanClaim returns a copy of m whose flow list's R has the default worker
// claim a plan with claim, which returns the worker's hostname.
func (m Model) WithPlanClaim(claim func(ctx context.Context, planID string) (string, error)) Model {
	m.claim = claim
	return m
}

// planResumedMsg is the end of a claim started from the flow list: host is the
// hostname of the worker that claimed the plan.
type planResumedMsg struct {
	title, host string
	err         error
}

// resumePlan has the default worker claim the plan the list asks for.
func (m Model) resumePlan(msg flowlist.ResumeMsg) (Model, tea.Cmd) {
	if m.claim == nil {
		return m, nil
	}
	m.note = "resuming " + msg.Title + "…"
	claim, ctx := m.claim, m.planCtx
	return m, func() tea.Msg {
		host, err := claim(ctx, msg.ID)
		return planResumedMsg{title: msg.Title, host: host, err: err}
	}
}

// planResumed notes how a claim ended, and refreshes the list so its claim
// shows.
func (m Model) planResumed(msg planResumedMsg) (Model, tea.Cmd) {
	if msg.err != nil {
		m.note = "could not resume " + msg.title + ": " + msg.err.Error()
	} else {
		m.note = "claimed by " + msg.host
	}
	if m.flows == nil {
		return m, nil
	}
	return m, m.flows.Refresh()
}

// Deleter deletes plan planID.
type Deleter interface {
	Delete(ctx context.Context, planID string) error
}

// WithPlanDelete returns a copy of m that deletes plans with d, from the flow
// list.
func (m Model) WithPlanDelete(d Deleter) Model {
	m.deleter = d
	return m
}

// planDeletedMsg is the end of a delete started from the flow list.
type planDeletedMsg struct {
	id, title string
	err       error
}

// deletePlan deletes the plan the list asks for. One delete runs at a time,
// and asking again for the one running is ignored.
func (m Model) deletePlan(msg flowlist.DeleteMsg) (Model, tea.Cmd) {
	if m.deleter == nil || m.deleting == msg.ID {
		return m, nil
	}
	if m.deleting != "" {
		m.note = "a delete is in progress"
		return m, nil
	}
	m.deleting = msg.ID
	m.note = "deleting " + msg.Title + "…"
	if m.flows != nil {
		*m.flows = m.flows.WithDeleting(msg.ID)
	}
	d, ctx := m.deleter, m.planCtx
	return m, func() tea.Msg {
		return planDeletedMsg{id: msg.ID, title: msg.Title, err: d.Delete(ctx, msg.ID)}
	}
}

// planDeleted notes how a delete ended. A deleted plan's open screen is
// dropped, and the list refreshes to select a neighbour.
func (m Model) planDeleted(msg planDeletedMsg) (Model, tea.Cmd) {
	m.deleting = ""
	if m.flows != nil {
		*m.flows = m.flows.WithDeleting("")
	}
	if msg.err != nil {
		m.note = "could not delete " + msg.title + ": " + msg.err.Error()
	} else {
		m.note = "deleted " + msg.title
		for key, ws := range m.planWorkspaces {
			if ws.store.ID() != msg.id {
				continue
			}
			delete(m.planWorkspaces, key)
			if key == m.planKey {
				m.planScreen = nil
				m.planOpen, m.flowsOpen = false, true
				m.frame.Clear()
			}
		}
	}
	if m.flows == nil {
		return m, nil
	}
	return m, m.flows.Refresh()
}

// WithFlowList adds the flow list, the dashboard's first screen.
func (m Model) WithFlowList(flows flowlist.Model) Model {
	if m.newChat != nil {
		flows = flows.WithChatKey()
	}
	m.flows, m.flowsOpen = &flows, true
	return m
}

func (m Model) HasPlan() bool { return len(m.planWorkspaces) > 0 }

func (m Model) openPlanID(id, title string) (tea.Model, tea.Cmd) {
	if m.planOpening {
		return m, nil
	}
	for key, ws := range m.planWorkspaces {
		if ws.store.ID() == id {
			m.planKey, m.planScreen = key, &ws.screen
			m.planOpen, m.flowsOpen = true, false
			m.frame.Clear()
			return m.syncChat()
		}
	}
	if m.planner == nil {
		return m, nil
	}
	// A new plan is made in the project the dashboard was opened in.
	root, planner, ctx := m.root, m.planner, m.planCtx
	m.planOpening, m.note = true, "opening the plan…"
	return m, func() tea.Msg {
		opened, err := planner(ctx, root, id)
		return planReadyMsg{
			id: id, root: opened.Root, title: title, store: opened.Store, err: err,
		}
	}
}

// briefKeptNote is what a new plan that already has text says of a brief
// that was not put in it.
const briefKeptNote = "Your new plan already has text; the brief is in the chat to copy"

// draftWorkspace is the key of the new plan not yet created, if there is one.
// A plan that exists is never one.
func (m Model) draftWorkspace() (uint64, bool) {
	for key, ws := range m.planWorkspaces {
		if ws.store.ID() == "" && !ws.screen.Created() {
			return key, true
		}
	}
	return 0, false
}

// openBrief opens the New plan screen with a brief the chat drafted: the
// uncreated draft there is, or a new one.
func (m Model) openBrief(b chat.BriefMsg) (Model, tea.Cmd) {
	if m.planner == nil {
		return m, nil
	}
	if key, ok := m.draftWorkspace(); ok {
		return m.showBrief(key, b)
	}
	if m.planOpening {
		m.note = "a plan is opening; the brief is in the chat to copy"
		return m, nil
	}
	root, planner, ctx := m.root, m.planner, m.planCtx
	m.planOpening, m.note = true, "opening the plan…"
	return m, func() tea.Msg {
		opened, err := planner(ctx, root, "")
		return planReadyMsg{root: opened.Root, title: "New plan", store: opened.Store, err: err, brief: &b}
	}
}

// showBrief shows the draft workspace key with the brief in it, and gives it
// the keyboard on Title. A draft that already has text is shown as it is, with
// a note.
func (m Model) showBrief(key uint64, b chat.BriefMsg) (Model, tea.Cmd) {
	ws := m.planWorkspaces[key]
	var fill tea.Cmd
	if ws.screen.Drafting() {
		ws.screen, fill = ws.screen.WithDraft(b.Title, b.Request)
	} else {
		ws.screen = ws.screen.WithNote(briefKeptNote)
	}
	m.planKey, m.planScreen = key, &ws.screen
	m.planOpen, m.flowsOpen = true, false
	m.frame.Clear()
	m, shown := m.takeKeyboard()
	return m, tea.Batch(workspaceCmd(key, fill), shown)
}

// takeKeyboard gives the keyboard from the chat to the screen beside it, which
// stays shown, and shows the screen at the full width when the chat covered it.
func (m Model) takeKeyboard() (Model, tea.Cmd) {
	var cmds []tea.Cmd
	if m.chatView != nil && m.chatView.Zoomed() {
		*m.chatView = m.chatView.SetZoom(false)
		var size tea.Cmd
		m, size = m.resize()
		cmds = append(cmds, size)
	}
	var cmd tea.Cmd
	if m.chatFocused {
		m, cmd = m.focusMain()
	} else {
		m, cmd = m.syncChat()
	}
	return m, tea.Batch(append(cmds, cmd)...)
}

func (m Model) withPlanReady(msg planReadyMsg) (tea.Model, tea.Cmd) {
	m.planOpening = false
	if msg.err != nil {
		m.note = "could not open the plan: " + msg.err.Error()
		return m, nil
	}
	if msg.brief != nil {
		// A draft made while this opened is the one to use.
		if key, ok := m.draftWorkspace(); ok {
			m.note = ""
			return m.showBrief(key, *msg.brief)
		}
	}
	props := map[string]any{"is_new": msg.id == ""}
	if msg.id != "" {
		props["plan_id"] = msg.id
	}
	telemetry.Track(m.planCtx, "plan_opened", props)
	m.note = ""
	// An existing plan has no checkout, so no branch: git would answer for the
	// directory the dashboard runs in, which is another repo's.
	var branch string
	if msg.root != "" {
		branch, _ = gitutil.CurrentBranchIn(msg.root)
	}
	var request string
	if msg.brief != nil {
		request = msg.brief.Request
	}
	screen := plan.New(m.planCtx, msg.store, request).
		WithTerminal(m.hasDarkBG, m.superEnter).WithBranch(branch).WithInbox(msg.title)
	if m.newChat != nil {
		screen = screen.WithChatKey()
	}
	col := m.layout().column() // planOpen is not yet set, and the column does not depend on it
	screen, cmd := screen.Update(tea.WindowSizeMsg{Width: col.Dx(), Height: col.Dy()})
	screen, keys := screen.WithChatStop(m.chatInRing()).SetKeyboard(!m.chatFocused)
	if msg.brief != nil {
		screen = screen.WithTitleDraft(msg.brief.Title)
	}
	cmd = tea.Batch(cmd, keys)
	m.planSeq++
	ws := &planWorkspace{screen: screen, store: msg.store, root: msg.root}
	m.planWorkspaces[m.planSeq] = ws
	m.planKey, m.planScreen = m.planSeq, &ws.screen
	m.planOpen, m.flowsOpen = true, false
	m.frame.Clear()
	open := workspaceCmd(m.planKey, tea.Batch(screen.Init(), cmd))
	if msg.brief != nil {
		var shown tea.Cmd
		m, shown = m.takeKeyboard()
		return m, tea.Batch(open, shown)
	}
	return m, open
}

// showFlows shows the flow list, with the last plan shown selected.
func (m Model) showFlows() (Model, tea.Cmd) {
	if m.planScreen != nil && m.planScreen.Zoomed() {
		m.planScreen.SetZoom(false)
	}
	m.planOpen, m.flowsOpen = false, true
	m.frame.Clear()
	m.note = ""
	if m.flows == nil {
		return m, nil
	}
	if ws := m.planWorkspaces[m.planKey]; ws != nil {
		ws.screen = ws.screen.HideKeys()
		*m.flows = m.flows.Select(ws.store.ID())
	}
	m, sync := m.syncChat()
	return m, tea.Batch(m.flows.Refresh(), sync)
}

// answerQuitConfirm answers the pending second-press quit confirmation with
// msg: quit is true for a second ForceQuit, and any other key drops it.
func (m Model) answerQuitConfirm(msg tea.KeyPressMsg) (_ Model, quit bool) {
	if key.Matches(msg, m.keys().ForceQuit) {
		return m, true
	}
	m.confirmPlanQuit, m.note = false, ""
	return m, false
}

// updatePlanKey routes a key press while plans are in use.
func (m Model) updatePlanKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	m.frame.Clear()
	k := m.keys()
	if m.confirmPlanQuit {
		var quit bool
		if m, quit = m.answerQuitConfirm(msg); quit {
			return m, tea.Quit
		}
	}
	if next, cmd, ok := m.updateChat(msg); ok {
		return next, cmd
	}
	if key.Matches(msg, k.ForceQuit) {
		return m.forceQuit()
	}
	if !m.screenZoomed() && key.Matches(msg, k.Flows) {
		return m.showFlows()
	}
	if m.planOpen {
		return m.forwardPlan(msg)
	}
	if m.flowsOpen && m.flows != nil {
		var cmd tea.Cmd
		*m.flows, cmd = m.flows.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m Model) updateWithPlan(msg tea.Msg) (tea.Model, tea.Cmd) {
	if chat.IsMsg(msg) && m.chatView != nil {
		var cmd tea.Cmd
		*m.chatView, cmd = m.chatView.Update(msg)
		return m, cmd
	}
	switch msg := msg.(type) {
	case workspaceMsg:
		return m.updateWorkspace(msg.key, msg.msg)
	case planReadyMsg:
		return m.withPlanReady(msg)
	case chat.BriefMsg:
		return m.openBrief(msg)
	case flowlist.OpenMsg:
		return m.openPlanID(msg.ID, msg.Title)
	case flowlist.ResumeMsg:
		return m.resumePlan(msg)
	case planResumedMsg:
		return m.planResumed(msg)
	case flowlist.DeleteMsg:
		return m.deletePlan(msg)
	case planDeletedMsg:
		return m.planDeleted(msg)
	case flowlist.NewMsg:
		return m.openPlanID("", "New plan")
	case flowlist.QuitMsg:
		return m.quitWithPlans()
	case tea.KeyPressMsg:
		return m.updatePlanKey(msg)
	case tea.PasteMsg, tea.MouseMsg:
		return m.updateMouse(msg)
	case tea.WindowSizeMsg, tea.BackgroundColorMsg, tea.KeyboardEnhancementsMsg:
		next, cmd := m.update(msg)
		m = next.(Model)
		if _, ok := msg.(tea.WindowSizeMsg); ok {
			next, size := m.resize()
			return next, tea.Batch(cmd, size)
		}
		cmds := []tea.Cmd{cmd}
		if bg, ok := msg.(tea.BackgroundColorMsg); ok && m.chatView != nil {
			*m.chatView, _ = m.chatView.Update(bg)
		}
		for key := range m.planWorkspaces {
			m, cmd = m.updateWorkspace(key, msg)
			cmds = append(cmds, cmd)
		}
		if m.flows != nil {
			*m.flows, cmd = m.flows.Update(msg)
			cmds = append(cmds, cmd)
		}
		return m, tea.Batch(cmds...)
	}
	next, cmd := m.update(msg)
	m = next.(Model)
	if m.flows != nil {
		var flowsCmd tea.Cmd
		*m.flows, flowsCmd = m.flows.Update(msg)
		cmd = tea.Batch(cmd, flowsCmd)
	}
	return m, cmd
}

func (m Model) forwardPlan(msg tea.Msg) (Model, tea.Cmd) {
	return m.updateWorkspace(m.planKey, msg)
}

func (m Model) updateWorkspace(key uint64, msg tea.Msg) (Model, tea.Cmd) {
	ws := m.planWorkspaces[key]
	if ws == nil {
		return m, nil
	}
	switch msg := msg.(type) {
	case plan.ClosedMsg:
		// Left, or approved: an approved plan's build is followed in its
		// Overview, from the flow list.
		return m.showFlows()
	case plan.BuildingMsg:
		// The screen stays open on its Overview, which follows the build.
		return m, nil
	case plan.OpenMsg:
		next, cmd := m.openPlanID(msg.ID, msg.Title)
		return next.(Model), cmd
	}
	var cmd tea.Cmd
	ws.screen, cmd = ws.screen.Update(msg)
	return m, workspaceCmd(key, cmd)
}

// forceQuit is ctrl+c: it quits, or asks for a second press where plans have
// unsent input. The question is asked on Flows, the only screen that shows
// the note, with the plan kept behind it.
func (m Model) forceQuit() (Model, tea.Cmd) {
	if m.planScreen != nil {
		m.planScreen.SetZoom(false) // the question and the screen it leaves show
	}
	if m.flows != nil {
		m.flows.SetZoom(false)
	}
	next, cmd := m.quitWithPlans()
	if !next.confirmPlanQuit || !next.planOpen {
		return next, cmd
	}
	note := next.note
	next, cmd = next.showFlows()
	next.note = note
	return next, cmd
}

func (m Model) quitWithPlans() (Model, tea.Cmd) {
	var lines []string
	for _, key := range slices.Sorted(maps.Keys(m.planWorkspaces)) {
		ws := m.planWorkspaces[key]
		what := ws.screen.Unsent()
		if what == "" {
			continue
		}
		name := strings.Join(strings.Fields(ws.screen.Title()), " ")
		if name == "" {
			name = "Untitled plan"
		}
		if ws.store.ID() == "" {
			name += " (n opens it)"
		}
		lines = append(lines, "• "+name+": "+what)
	}
	if len(lines) > 0 && !m.confirmPlanQuit {
		m.confirmPlanQuit = true
		head := fmt.Sprintf("Unsent input in %d plan%s (enter on one opens it). Press ctrl+c again to discard it and quit; any other key keeps it.",
			len(lines), plural(len(lines)))
		m.note = strings.Join(append([]string{head}, lines...), "\n")
		return m, nil
	}
	return m, tea.Quit
}
