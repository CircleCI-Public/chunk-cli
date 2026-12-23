package plan

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
)

// PRState is a pull request's state on GitHub.
type PRState string

const (
	// PROpen is an open pull request's state.
	PROpen PRState = "OPEN"
	// PRMerged is a merged pull request's state.
	PRMerged PRState = "MERGED"
	// PRClosed is a closed, unmerged pull request's state.
	PRClosed PRState = "CLOSED"
)

// GitHub's mergeability and merge-state values the screen tests for.
const (
	prMergeable   = "MERGEABLE"
	prConflicting = "CONFLICTING"
	stateClean    = "CLEAN"
	stateHasHooks = "HAS_HOOKS"
	stateUnstable = "UNSTABLE"
	stateDraft    = "DRAFT"
	stateDirty    = "DIRTY"
	stateUnknown  = "UNKNOWN"
	stateBehind   = "BEHIND"
	stateBlocked  = "BLOCKED"

	checkingText = "checking mergeability…"
)

// PullRequest is a pull request as the screen shows it.
type PullRequest struct {
	Number     int
	State      PRState
	Draft      bool
	Mergeable  string // MERGEABLE, CONFLICTING, UNKNOWN
	MergeState string // CLEAN, HAS_HOOKS, UNSTABLE, BLOCKED, BEHIND, DIRTY, DRAFT, UNKNOWN
	Method     string // viewer default: MERGE, SQUASH, REBASE
	Base, Head string // branch names
	HeadSHA    string
}

// PullRequests reads and merges the flow's pull request.
type PullRequests interface {
	PullRequest(ctx context.Context, url string) (PullRequest, error)
	Diff(ctx context.Context, url string) (string, error)
	Merge(ctx context.Context, url string, pr PullRequest) error
}

var (
	// ErrHeadChanged is a PullRequests.Merge error: the PR's head is no longer the sha passed.
	ErrHeadChanged = errors.New("the PR changed since you looked; review the new diff")
	// ErrDiffTooLarge is a PullRequests.Diff error: GitHub will not send a diff this large.
	ErrDiffTooLarge = errors.New("diff too large")
	// ErrBadURL is a PullRequests error: the URL is not a pull request's.
	ErrBadURL = errors.New("cannot read the PR")
)

// WithPullRequests is m reading and merging pull requests through prs.
func (m Model) WithPullRequests(prs PullRequests) Model { m.prs = prs; return m }

// prEvery is how many store polls pass between status fetches.
const prEvery = 6

// prFetchTimeout bounds one read of the PR.
const prFetchTimeout = 15 * time.Second

// prMsg is the end of reading the PR.
type prMsg struct {
	pr  PullRequest
	err error
	// afterMerge is a read that follows a failed merge: it refreshes the
	// status but leaves the merge's error on screen.
	afterMerge bool
}

func (m Model) fetchPR(url string) tea.Cmd {
	prs, ctx := m.prs, m.ctx
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, prFetchTimeout)
		defer cancel()
		pr, err := prs.PullRequest(ctx, url)
		return prMsg{pr: pr, err: err}
	}
}

// prOnRefresh is the read of the PR a refresh calls for: one when the flow's
// PR is a URL not read yet.
func (m Model) prOnRefresh() (Model, tea.Cmd) {
	url := clean(m.flow.PR)
	if m.prs == nil || url == "" || url == m.prSeenURL {
		return m, nil
	}
	m.prSeenURL, m.prPolls = url, 0
	return m, m.fetchPR(url)
}

// prOnPoll counts a store poll, and calls for a read of the PR every prEvery
// polls while the PR is open and the flow has not ended.
func (m Model) prOnPoll() (Model, tea.Cmd) {
	url := clean(m.flow.PR)
	if m.prs == nil || url == "" || m.flow.Ended || m.pr.State == PRMerged || m.pr.State == PRClosed {
		return m, nil
	}
	m.prPolls++
	if m.prPolls%prEvery != 0 {
		return m, nil
	}
	m.prPolls = 0
	return m, m.fetchPR(url)
}

func (m Model) applyPR(msg prMsg) Model {
	m.prLoaded = true
	m.prErr = msg.err
	if msg.err == nil {
		m.pr = msg.pr
		// A later read replaces a merge's error, not its success.
		if !m.merged && !msg.afterMerge {
			m.mergeMsg = ""
		}
	}
	m.renderLeft()
	return m
}

// mergeTimeout bounds a merge: the re-read of the PR and the merge itself.
const mergeTimeout = 30 * time.Second

// mergedText is what the section says once GitHub took the merge.
const mergedText = "merged — waiting for factory to close the plan"

// mergeOffered is whether ctrl+s merges the PR now.
func mergeOffered(f Flow, pr PullRequest, loaded, merging bool) bool {
	return loaded && !merging && f.PR != "" && !f.Ended && atMerge(f) &&
		pr.State == PROpen && !pr.Draft && pr.Mergeable == prMergeable &&
		(pr.MergeState == stateClean || pr.MergeState == stateHasHooks || pr.MergeState == stateUnstable)
}

// mergeDoneMsg is the end of a merge: merged whether GitHub took it, err why
// not, pr the PR as last read.
type mergeDoneMsg struct {
	merged bool
	pr     PullRequest
	err    error
}

// startMerge merges the PR at once, with the head commit shown on screen. It
// reads the PR again first, and sends nothing when that is no longer
// mergeable or its head is not shown.
func (m Model) startMerge(shown string) (Model, tea.Cmd) {
	if m.merging {
		return m, nil
	}
	m.merging = true
	prs, flow, url := m.prs, m.flow, clean(m.flow.PR)
	parent := m.ctx
	cmd := func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, mergeTimeout)
		defer cancel()
		pr, err := prs.PullRequest(ctx, url)
		if err != nil {
			return mergeDoneMsg{err: err}
		}
		if !mergeOffered(flow, pr, true, false) {
			return mergeDoneMsg{pr: pr}
		}
		if pr.HeadSHA != shown {
			return mergeDoneMsg{pr: pr, err: ErrHeadChanged}
		}
		if err := prs.Merge(ctx, url, pr); err != nil {
			return mergeDoneMsg{pr: pr, err: err}
		}
		return mergeDoneMsg{merged: true, pr: pr}
	}
	return m, tea.Batch(cmd, m.spin.Tick)
}

func (m Model) applyMerge(msg mergeDoneMsg) (Model, tea.Cmd) {
	m.merging = false
	if msg.pr.Number != 0 {
		m.pr = msg.pr
	}
	var cmd tea.Cmd
	switch {
	case msg.merged:
		m.merged, m.mergeMsg = true, mergedText
		m.diff = nil
	default:
		m.mergeMsg = ""
		if msg.err != nil {
			m.mergeMsg = msg.err.Error()
		}
		fetch := m.fetchPR(clean(m.flow.PR))
		cmd = func() tea.Msg {
			read := fetch().(prMsg)
			read.afterMerge = true
			return read
		}
		if m.diff != nil {
			cmd = tea.Batch(cmd, m.diffAfterMerge(msg))
		}
	}
	m.renderLeft()
	return m, cmd
}

// atMerge is whether factory waits on the developer's merge-pr step.
func atMerge(f Flow) bool {
	return slices.ContainsFunc(f.Next, func(s Step) bool {
		return Actor(clean(string(s.Actor))) == ActorHuman && clean(s.Action) == "merge-pr"
	})
}

// prStatusText is pr's status line; atMerge is whether factory's Next holds
// the developer's merge-pr step.
func prStatusText(pr PullRequest, atMerge bool) string {
	return fmt.Sprintf("#%d · %s", pr.Number, prStatus(pr, atMerge))
}

func prStatus(pr PullRequest, atMerge bool) string {
	switch {
	case pr.State == PRMerged:
		return "merged"
	case pr.State == PRClosed:
		return "closed"
	case pr.Draft || pr.MergeState == stateDraft:
		return "draft"
	case pr.Mergeable == prConflicting || pr.MergeState == stateDirty:
		return "has conflicts"
	case pr.Mergeable == stateUnknown || pr.MergeState == stateUnknown:
		return checkingText
	case pr.MergeState == stateBehind:
		return "behind " + pr.Base
	case pr.MergeState == stateBlocked:
		return "blocked by required reviews or checks"
	case pr.MergeState != stateClean && pr.MergeState != stateHasHooks && pr.MergeState != stateUnstable:
		return checkingText
	case !atMerge:
		return "factory still integrating"
	}
	text := "ready to merge (" + methodText(pr.Method) + ")"
	if pr.MergeState == stateUnstable {
		text += " · some checks failing"
	}
	return text
}

func methodText(method string) string {
	switch method {
	case "SQUASH":
		return "squash"
	case "REBASE":
		return "rebase"
	}
	return "merge commit"
}

// prLine is the status line drawn under the PR's URL.
func prLine(m Model) string {
	switch {
	case m.merging:
		return m.spin.View() + "merging…"
	case m.mergeMsg != "":
		return m.mergeMsg
	case m.prs == nil:
		return "set GITHUB_TOKEN to merge from here"
	case errors.Is(m.prErr, ErrBadURL):
		return "cannot read the PR"
	case m.prErr != nil:
		return m.prErr.Error()
	case !m.prLoaded:
		return checkingText
	}
	return prStatusText(m.pr, atMerge(m.flow))
}
