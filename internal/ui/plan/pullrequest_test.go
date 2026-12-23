package plan

import (
	"context"
	"errors"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

type fakePullRequests struct {
	mu          sync.Mutex
	pr          PullRequest
	err         error // returned by PullRequest
	unparseable bool  // PullRequest returns ErrBadURL
	diff        string
	diffErr     error
	mergeErr    error
	fetches     int           // PullRequest calls
	diffs       int           // Diff calls
	merges      []PullRequest // the pr argument of each Merge call
	block       chan struct{} // when set, Merge waits for it to close
	diffBlock   chan struct{} // when set, Diff waits for it to close
}

var _ PullRequests = (*fakePullRequests)(nil)

func (f *fakePullRequests) PullRequest(context.Context, string) (PullRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fetches++
	if f.unparseable {
		return PullRequest{}, ErrBadURL
	}
	if f.err != nil {
		return PullRequest{}, f.err
	}
	return f.pr, nil
}

func (f *fakePullRequests) Diff(context.Context, string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.diffs++
	block, text, err := f.diffBlock, f.diff, f.diffErr
	f.mu.Unlock()
	if block != nil {
		<-block
	}
	f.mu.Lock()
	return text, err
}

func (f *fakePullRequests) diffCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.diffs
}

func (f *fakePullRequests) Merge(_ context.Context, _ string, pr PullRequest) error {
	f.mu.Lock()
	f.merges = append(f.merges, pr)
	block, err := f.block, f.mergeErr
	f.mu.Unlock()
	if block != nil {
		<-block
	}
	return err
}

func (f *fakePullRequests) setMergeErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mergeErr = err
}

func (f *fakePullRequests) mergeCalls() []PullRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.merges)
}

func (f *fakePullRequests) setPR(pr PullRequest) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pr = pr
}

func (f *fakePullRequests) setErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

func (f *fakePullRequests) fetchCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fetches
}

func readyPR(sha string) PullRequest {
	return PullRequest{
		Number: 991, State: PROpen, Mergeable: "MERGEABLE", MergeState: "CLEAN",
		Method: "MERGE", Base: "main", Head: "factory/add-retries", HeadSHA: sha,
	}
}

// atMergeStep has factory's flow wait on the developer's merge-pr step.
func atMergeStep(st *fakeStore) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.StateV = "integrate"
	st.FlowV.WaitingOn = string(ActorHuman)
	st.FlowV.Next = []Step{{Actor: ActorHuman, Action: "merge-pr", Required: true}}
}

func polls(t *testing.T, m Model, n int) Model {
	t.Helper()
	for range n {
		m = drive(t, m, pollMsg{})
	}
	return m
}

const prURL = "https://github.com/o/r/pull/991"

func TestPRStatusText(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		pr      PullRequest
		atMerge bool
		want    string
	}{
		{
			name:    "merged",
			pr:      PullRequest{Number: 991, State: PRMerged},
			atMerge: true,
			want:    "#991 · merged",
		},
		{
			name:    "closed",
			pr:      PullRequest{Number: 991, State: PRClosed},
			atMerge: true,
			want:    "#991 · closed",
		},
		{
			name:    "draft flag",
			pr:      PullRequest{Number: 991, State: PROpen, Draft: true},
			atMerge: true,
			want:    "#991 · draft",
		},
		{
			name:    "draft state",
			pr:      PullRequest{Number: 991, State: PROpen, MergeState: "DRAFT"},
			atMerge: true,
			want:    "#991 · draft",
		},
		{
			name:    "conflicting",
			pr:      PullRequest{Number: 991, State: PROpen, Mergeable: "CONFLICTING"},
			atMerge: true,
			want:    "#991 · has conflicts",
		},
		{
			name:    "dirty",
			pr:      PullRequest{Number: 991, State: PROpen, Mergeable: "MERGEABLE", MergeState: "DIRTY"},
			atMerge: true,
			want:    "#991 · has conflicts",
		},
		{
			name:    "unknown mergeable",
			pr:      PullRequest{Number: 991, State: PROpen, Mergeable: "UNKNOWN", MergeState: "CLEAN"},
			atMerge: true,
			want:    "#991 · checking mergeability…",
		},
		{
			name:    "unknown state",
			pr:      PullRequest{Number: 991, State: PROpen, Mergeable: "MERGEABLE", MergeState: "UNKNOWN"},
			atMerge: true,
			want:    "#991 · checking mergeability…",
		},
		{
			name:    "unrecognised state",
			pr:      PullRequest{Number: 991, State: PROpen, Mergeable: "MERGEABLE", MergeState: "FOO"},
			atMerge: true,
			want:    "#991 · checking mergeability…",
		},
		{
			name:    "behind",
			pr:      PullRequest{Number: 991, State: PROpen, Mergeable: "MERGEABLE", MergeState: "BEHIND", Base: "main"},
			atMerge: true,
			want:    "#991 · behind main",
		},
		{
			name:    "blocked",
			pr:      PullRequest{Number: 991, State: PROpen, Mergeable: "MERGEABLE", MergeState: "BLOCKED"},
			atMerge: true,
			want:    "#991 · blocked by required reviews or checks",
		},
		{
			name: "clean, factory integrating",
			pr:   PullRequest{Number: 991, State: PROpen, Mergeable: "MERGEABLE", MergeState: "CLEAN"},
			want: "#991 · factory still integrating",
		},
		{
			name: "hooks, factory integrating",
			pr:   PullRequest{Number: 991, State: PROpen, Mergeable: "MERGEABLE", MergeState: "HAS_HOOKS"},
			want: "#991 · factory still integrating",
		},
		{
			name: "unstable, factory integrating",
			pr:   PullRequest{Number: 991, State: PROpen, Mergeable: "MERGEABLE", MergeState: "UNSTABLE"},
			want: "#991 · factory still integrating",
		},
		{
			name:    "clean merge",
			pr:      PullRequest{Number: 991, State: PROpen, Mergeable: "MERGEABLE", MergeState: "CLEAN", Method: "MERGE"},
			atMerge: true,
			want:    "#991 · ready to merge (merge commit)",
		},
		{
			name:    "hooks squash",
			pr:      PullRequest{Number: 991, State: PROpen, Mergeable: "MERGEABLE", MergeState: "HAS_HOOKS", Method: "SQUASH"},
			atMerge: true,
			want:    "#991 · ready to merge (squash)",
		},
		{
			name:    "unstable rebase",
			pr:      PullRequest{Number: 991, State: PROpen, Mergeable: "MERGEABLE", MergeState: "UNSTABLE", Method: "REBASE"},
			atMerge: true,
			want:    "#991 · ready to merge (rebase) · some checks failing",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := prStatusText(tt.pr, tt.atMerge)
			assert.Check(t, cmp.Equal(got, tt.want))
		})
	}
}

func TestPullRequestStatusLineShown(t *testing.T) {
	t.Parallel()
	m, st := planModel(t)
	st.FlowV.PR = prURL
	atMergeStep(st)
	prs := &fakePullRequests{pr: readyPR("a1b2c3d")}
	m = refreshed(t, m.WithPullRequests(prs))
	assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), prURL))
	assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), "#991 · ready to merge (merge commit)"))
}

func TestPullRequestNoGitHub(t *testing.T) {
	t.Parallel()
	m, st := planModel(t)
	st.FlowV.PR = prURL
	atMergeStep(st)
	m = refreshed(t, m)
	assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), "set GITHUB_TOKEN to merge from here"))
	assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), prURL))
}

func TestPullRequestUnreadableURL(t *testing.T) {
	t.Parallel()
	m, st := planModel(t)
	st.FlowV.PR = "https://example.com/not-a-pr"
	atMergeStep(st)
	prs := &fakePullRequests{unparseable: true}
	m = refreshed(t, m.WithPullRequests(prs))
	assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), "cannot read the PR"))
	assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), "https://example.com/not-a-pr"))
}

func TestPullRequestFetchError(t *testing.T) {
	t.Parallel()
	m, st := planModel(t)
	st.FlowV.PR = prURL
	atMergeStep(st)
	prs := &fakePullRequests{pr: readyPR("a1b2c3d"), err: errors.New("HTTP 502")}
	m = refreshed(t, m.WithPullRequests(prs))
	assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), "HTTP 502"))
	assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), prURL))

	prs.setErr(nil)
	m = polls(t, m, 6)
	assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), "#991 · ready to merge (merge commit)"))
	assert.Check(t, !contains(ansi.Strip(m.Content()), "HTTP 502"))
}

func contains(s, sub string) bool { return cmp.Contains(s, sub)().Success() }

func TestPullRequestPollCadence(t *testing.T) {
	t.Parallel()
	m, st := planModel(t)
	st.FlowV.PR = prURL
	atMergeStep(st)
	prs := &fakePullRequests{pr: readyPR("a1b2c3d")}
	m = refreshed(t, m.WithPullRequests(prs))
	assert.Check(t, cmp.Equal(prs.fetchCount(), 1))
	m = polls(t, m, 5)
	assert.Check(t, cmp.Equal(prs.fetchCount(), 1))
	polls(t, m, 1)
	assert.Check(t, cmp.Equal(prs.fetchCount(), 2))
}

func TestPullRequestAppearingFetchesOnThatPoll(t *testing.T) {
	t.Parallel()
	m, st := planModel(t)
	atMergeStep(st)
	prs := &fakePullRequests{pr: readyPR("a1b2c3d")}
	m = refreshed(t, m.WithPullRequests(prs))
	assert.Check(t, cmp.Equal(prs.fetchCount(), 0))
	assert.Check(t, !contains(ansi.Strip(m.Content()), "#991"))

	st.mu.Lock()
	st.FlowV.PR = prURL
	st.mu.Unlock()
	m = polls(t, m, 1)
	assert.Check(t, cmp.Equal(prs.fetchCount(), 1))
	assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), "#991 · ready to merge (merge commit)"))
}

func TestPullRequestEndedFlowStopsFetching(t *testing.T) {
	t.Parallel()
	m, st := planModel(t)
	st.FlowV.PR = prURL
	atMergeStep(st)
	prs := &fakePullRequests{pr: readyPR("a1b2c3d")}
	m = refreshed(t, m.WithPullRequests(prs))
	assert.Check(t, cmp.Equal(prs.fetchCount(), 1))

	st.mu.Lock()
	st.FlowV.Ended, st.FlowV.Outcome = true, "merged"
	st.mu.Unlock()
	polls(t, m, 12)
	assert.Check(t, cmp.Equal(prs.fetchCount(), 1))
}

func TestPullRequestMergedStopsFetching(t *testing.T) {
	t.Parallel()
	m, st := planModel(t)
	st.FlowV.PR = prURL
	atMergeStep(st)
	pr := readyPR("a1b2c3d")
	pr.State = PRMerged
	prs := &fakePullRequests{pr: pr}
	m = refreshed(t, m.WithPullRequests(prs))
	assert.Check(t, cmp.Equal(prs.fetchCount(), 1))
	polls(t, m, 12)
	assert.Check(t, cmp.Equal(prs.fetchCount(), 1))
}

func atMergeFlow() Flow {
	return Flow{PR: prURL, Next: []Step{{Actor: ActorHuman, Action: "merge-pr", Required: true}}}
}

func withPR(f Flow, pr string) Flow { f.PR = pr; return f }

func endedFlow(f Flow) Flow { f.Ended, f.Outcome = true, "merged"; return f }

func integratingFlow() Flow {
	return Flow{PR: prURL, Next: []Step{{Actor: ActorDaemon, Task: "integrate"}}}
}

func TestMergeOffered(t *testing.T) {
	t.Parallel()
	ready := readyPR("a1b2c3d")
	with := func(f func(*PullRequest)) PullRequest { pr := ready; f(&pr); return pr }
	tests := []struct {
		name    string
		flow    Flow
		pr      PullRequest
		loaded  bool
		merging bool
		want    bool
	}{
		{
			name:   "ready",
			flow:   atMergeFlow(),
			pr:     ready,
			loaded: true,
			want:   true,
		},
		{
			name:   "has hooks",
			flow:   atMergeFlow(),
			pr:     with(func(pr *PullRequest) { pr.MergeState = "HAS_HOOKS" }),
			loaded: true,
			want:   true,
		},
		{
			name:   "unstable",
			flow:   atMergeFlow(),
			pr:     with(func(pr *PullRequest) { pr.MergeState = "UNSTABLE" }),
			loaded: true,
			want:   true,
		},
		{
			name:   "no pr url",
			flow:   withPR(atMergeFlow(), ""),
			pr:     ready,
			loaded: true,
		},
		{
			name:   "flow ended",
			flow:   endedFlow(atMergeFlow()),
			pr:     ready,
			loaded: true,
		},
		{
			name:   "factory integrating",
			flow:   integratingFlow(),
			pr:     ready,
			loaded: true,
		},
		{
			name: "not loaded",
			flow: atMergeFlow(),
			pr:   ready,
		},
		{
			name:   "merged",
			flow:   atMergeFlow(),
			pr:     with(func(pr *PullRequest) { pr.State = PRMerged }),
			loaded: true,
		},
		{
			name:   "draft",
			flow:   atMergeFlow(),
			pr:     with(func(pr *PullRequest) { pr.Draft = true }),
			loaded: true,
		},
		{
			name:   "conflicting",
			flow:   atMergeFlow(),
			pr:     with(func(pr *PullRequest) { pr.Mergeable = "CONFLICTING" }),
			loaded: true,
		},
		{
			name:   "unknown mergeable",
			flow:   atMergeFlow(),
			pr:     with(func(pr *PullRequest) { pr.Mergeable = "UNKNOWN" }),
			loaded: true,
		},
		{
			name:   "blocked",
			flow:   atMergeFlow(),
			pr:     with(func(pr *PullRequest) { pr.MergeState = "BLOCKED" }),
			loaded: true,
		},
		{
			name:   "behind",
			flow:   atMergeFlow(),
			pr:     with(func(pr *PullRequest) { pr.MergeState = "BEHIND" }),
			loaded: true,
		},
		{
			name:    "merge in flight",
			flow:    atMergeFlow(),
			pr:      ready,
			loaded:  true,
			merging: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Check(t, cmp.Equal(mergeOffered(tt.flow, tt.pr, tt.loaded, tt.merging), tt.want))
		})
	}
}

// mergeModel is a screen at the merge step with a ready PR, read once.
func mergeModel(t *testing.T) (Model, *fakeStore, *fakePullRequests) {
	t.Helper()
	m, st := planModel(t)
	// Wide enough for the Overview to show a merge's text on one line.
	m = drive(t, m, tea.WindowSizeMsg{Width: 240, Height: 40})
	atMergeStep(st)
	st.FlowV.PR = prURL
	prs := &fakePullRequests{pr: readyPR("a1b2c3d")}
	m = refreshed(t, m.WithPullRequests(prs))
	return m, st, prs
}

const changedText = "the PR changed since you looked; review the new diff"

func TestMergeHappyPath(t *testing.T) {
	t.Parallel()
	m, st, prs := mergeModel(t)
	assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), "merge PR"))
	m = drive(t, m, press("ctrl+s"))
	merges := prs.mergeCalls()
	assert.Assert(t, cmp.Len(merges, 1))
	assert.Check(t, cmp.Equal(merges[0].HeadSHA, "a1b2c3d"))
	assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), "merged — waiting for factory to close the plan"))

	st.mu.Lock()
	st.FlowV.Ended, st.FlowV.Outcome = true, "merged"
	st.mu.Unlock()
	m = drive(t, m, pollMsg{})
	assert.Check(t, !contains(ansi.Strip(m.Content()), "merged —"))
}

func TestMergeHeadChangedBeforeMerge(t *testing.T) {
	t.Parallel()
	m, _, prs := mergeModel(t)
	prs.setPR(readyPR("d4e5f6a"))
	m = drive(t, m, press("ctrl+s"))
	assert.Check(t, cmp.Len(prs.mergeCalls(), 0))
	assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), changedText))
	assert.Check(t, cmp.Equal(prs.fetchCount(), 3))
}

func TestMergeRefetchNoLongerMergeable(t *testing.T) {
	t.Parallel()
	m, _, prs := mergeModel(t)
	conflicting := readyPR("a1b2c3d")
	conflicting.Mergeable = "CONFLICTING"
	prs.setPR(conflicting)
	m = drive(t, m, press("ctrl+s"))
	assert.Check(t, cmp.Len(prs.mergeCalls(), 0))
	assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), "has conflicts"))

	m, _, prs = mergeModel(t)
	prs.setErr(errors.New("HTTP 502"))
	m = drive(t, m, press("ctrl+s"))
	assert.Check(t, cmp.Len(prs.mergeCalls(), 0))
	assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), "HTTP 502"))
}

func TestMergeHeadMovedAfterRefetch(t *testing.T) {
	t.Parallel()
	m, _, prs := mergeModel(t)
	prs.setMergeErr(ErrHeadChanged)
	m = drive(t, m, press("ctrl+s"))
	assert.Check(t, cmp.Len(prs.mergeCalls(), 1))
	assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), changedText))
	assert.Check(t, !contains(ansi.Strip(m.Content()), "merged —"))
}

func TestMergeError(t *testing.T) {
	t.Parallel()
	for name, err := range map[string]error{
		"api":     errors.New("Pull Request is not mergeable"),
		"network": &net.OpError{Op: "dial", Err: errors.New("timeout")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, _, prs := mergeModel(t)
			prs.setMergeErr(err)
			m = drive(t, m, press("ctrl+s"))
			assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), err.Error()))
			assert.Check(t, !contains(ansi.Strip(m.Content()), "merged —"))
			assert.Check(t, cmp.Equal(prs.fetchCount(), 3))

			m = polls(t, m, 6)
			assert.Check(t, !contains(ansi.Strip(m.Content()), err.Error()))
			assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), "#991 · ready to merge (merge commit)"))
		})
	}
}

func TestMergeDoublePress(t *testing.T) {
	t.Parallel()
	m, _, prs := mergeModel(t)
	m = quiet(m)
	prs.mu.Lock()
	prs.block = make(chan struct{})
	prs.mu.Unlock()

	m, cmd := m.Update(press("ctrl+s"))
	var second tea.Cmd
	m, second = m.Update(press("ctrl+s"))
	assert.Check(t, second == nil, "the second ctrl+s started something")

	done := make(chan []tea.Msg, 1)
	go func() { done <- run(t, cmd) }()
	close(prs.block)
	var msgs []tea.Msg
	select {
	case msgs = <-done:
	case <-time.After(cmdWait):
		t.Fatal("the merge did not finish")
	}
	for _, msg := range msgs {
		m = drive(t, m, msg)
	}
	assert.Check(t, cmp.Len(prs.mergeCalls(), 1))
	assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), "merged —"))
}

func TestMergeFactoryStillIntegrating(t *testing.T) {
	t.Parallel()
	m, st := planModel(t)
	st.mu.Lock()
	st.StateV = "integrate"
	st.FlowV.WaitingOn = string(ActorDaemon)
	st.FlowV.Next = []Step{{Actor: ActorDaemon, Task: "integrate"}}
	st.FlowV.PR = prURL
	st.mu.Unlock()
	prs := &fakePullRequests{pr: readyPR("a1b2c3d")}
	m = refreshed(t, m.WithPullRequests(prs))
	m = drive(t, m, press("ctrl+s"))
	assert.Check(t, cmp.Len(prs.mergeCalls(), 0))
	assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), "factory still integrating"))
	assert.Check(t, !contains(ansi.Strip(m.Content()), "merge PR"))
}

func TestApproveStillWorks(t *testing.T) {
	t.Parallel()
	m, _ := planModel(t)
	m = refreshed(t, m)
	assert.Assert(t, ReadyToApprove(m.flow), "the plan should be ready to approve")
	k := m.keys()
	assert.Check(t, cmp.Equal(k.SendPlan.Help().Desc, "approve plan"))
	assert.Check(t, k.SendPlan.Enabled())
}
