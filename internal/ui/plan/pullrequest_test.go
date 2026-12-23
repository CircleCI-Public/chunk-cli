package plan

import (
	"context"
	"errors"
	"sync"
	"testing"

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
	return f.diff, f.diffErr
}

func (f *fakePullRequests) Merge(_ context.Context, _ string, pr PullRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.merges = append(f.merges, pr)
	return f.mergeErr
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
