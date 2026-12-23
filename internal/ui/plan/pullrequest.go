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
	}
	m.renderLeft()
	return m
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
