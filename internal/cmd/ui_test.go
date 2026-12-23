package cmd

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	gokeyring "github.com/zalando/go-keyring"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/chunkd"
	"github.com/CircleCI-Public/chunk-cli/internal/circleci"
	"github.com/CircleCI-Public/chunk-cli/internal/config"
	"github.com/CircleCI-Public/chunk-cli/internal/github"
	"github.com/CircleCI-Public/chunk-cli/internal/planstate"
	"github.com/CircleCI-Public/chunk-cli/internal/sidecar"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakes"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/chat"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/plan"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/watch"
)

// watchProject is the git top level chunk ui was opened under, canonical
// and registered for the daemon to find, and nothing outside a repository.
func TestWatchProject(t *testing.T) {
	repo := gitRepo(t, "")
	sub := filepath.Join(repo, "sub")
	err := os.MkdirAll(sub, 0o755)
	assert.NilError(t, err)
	// Reached through a symlink, as every darwin temp dir is.
	link := filepath.Join(t.TempDir(), "link")
	err = os.Symlink(repo, link)
	assert.NilError(t, err)
	canonical := config.CanonicalProjectRoot(repo)

	tests := []struct {
		name     string
		cwd      string
		wantRoot string
		wantOK   bool
	}{
		{
			name:     "repo root",
			cwd:      repo,
			wantRoot: canonical,
			wantOK:   true,
		},
		{
			name:     "repo subdirectory",
			cwd:      sub,
			wantRoot: canonical,
			wantOK:   true,
		},
		{
			name:     "repo through a symlink",
			cwd:      link,
			wantRoot: canonical,
			wantOK:   true,
		},
		{
			name: "not a repo",
			cwd:  t.TempDir(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateConfig(t)
			t.Setenv(config.EnvXDGDataHome, t.TempDir())

			root, ok := watchProject(t.Context(), tt.cwd)
			assert.Check(t, cmp.Equal(ok, tt.wantOK))
			assert.Check(t, cmp.Equal(root, tt.wantRoot))

			known, err := sidecar.AllProjectRoots()
			assert.NilError(t, err)
			if !tt.wantOK {
				assert.Check(t, cmp.Len(known, 0), "registered %v outside a repository", known)
				return
			}
			dataDir, err := config.ProjectDataDir(root)
			assert.NilError(t, err)
			crumb, err := os.ReadFile(sidecar.ProjectRootPath(dataDir))
			assert.NilError(t, err, "no project-root breadcrumb")
			assert.Check(t, cmp.Equal(string(crumb), canonical))
			assert.Check(t, cmp.DeepEqual(known, []string{canonical}))
		})
	}
}

func TestWatchFlagsAreDeprecatedButAccepted(t *testing.T) {
	cmd := newUICmd()

	focus := cmd.Flags().Lookup("focus")
	assert.Assert(t, focus != nil, "--focus should still parse for existing invocations")
	assert.Equal(t, focus.DefValue, "false")
	assert.Assert(t, focus.Deprecated != "", "--focus should be marked deprecated")

	all := cmd.Flags().Lookup("all")
	assert.Assert(t, all != nil, "--all should still parse for existing invocations")
	assert.Assert(t, all.Deprecated != "", "--all should be marked deprecated")
}

func TestWatchTakesNoArgs(t *testing.T) {
	cmd := newUICmd()
	err := cmd.Args(cmd, nil)
	assert.NilError(t, err)

	err = cmd.Args(cmd, []string{"x"})
	ue, ok := errors.AsType[*userError](err)
	assert.Assert(t, ok, "not a user error: %v", err)
	assert.Check(t, cmp.Equal(ue.UserExitCode(), ExitBadArgs))
}

func TestOpenFlows(t *testing.T) {
	flows := []circleci.Flow{
		{ID: "a", Phase: circleci.PhaseStarted, SessionID: "s1", Task: &circleci.FlowTask{ID: "t", Category: "build-unit"}},
		{ID: "b", Phase: circleci.PhaseReceived},
		{ID: "ended", State: "ended", Phase: circleci.PhaseEnded},
		{ID: "old", State: "ended"}, // a conductor that serves no phase
	}

	got := openFlows(flows)

	assert.Check(t, cmp.DeepEqual(got, []circleci.Flow{flows[0], flows[1], flows[3]}))
}

// previewPlan sends both requests at once, and fails when either does.
func TestPreviewPlan(t *testing.T) {
	for _, tc := range []struct {
		name          string
		contentStatus int
		commentsCode  int
		wantErr       string
	}{
		{
			name:          "both in parallel",
			contentStatus: http.StatusOK,
			commentsCode:  http.StatusOK,
		},
		{
			name:          "content fails",
			contentStatus: http.StatusNotFound,
			commentsCode:  http.StatusOK,
			wantErr:       "plan structured content",
		},
		{
			name:          "comments fail",
			contentStatus: http.StatusOK,
			commentsCode:  http.StatusNotFound,
			wantErr:       "list comments",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Each handler waits for the other to start, so sequential calls
			// time out instead of passing.
			var started sync.WaitGroup
			started.Add(2)
			wait := func() {
				started.Done()
				done := make(chan struct{})
				go func() { started.Wait(); close(done) }()
				select {
				case <-done:
				case <-time.After(5 * time.Second):
					t.Error("the other request never started: calls are sequential")
				}
			}
			reply := func(w http.ResponseWriter, status int, body string) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				if status == http.StatusOK {
					_, _ = w.Write([]byte(body))
					return
				}
				_, _ = w.Write([]byte(`{"message":"not found"}`))
			}
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/v3/factory/plans/{id}/structured-content", func(w http.ResponseWriter, _ *http.Request) {
				wait()
				reply(w, tc.contentStatus, `{"data":{"attributes":{"items":{"outcome":{"text":"\nIt works.\n","blocks":[{"type":"paragraph","text":"It works."}]},"design":null,"open_questions":null,"worked_example":null,"units":null}}}}`)
			})
			mux.HandleFunc("GET /api/v3/factory/comments", func(w http.ResponseWriter, _ *http.Request) {
				wait()
				reply(w, tc.commentsCode, `{"data":[{"id":"c1","attributes":{"quoted_text":"","body":"look","created_at":"2026-01-01T00:00:00Z","resolved_at":null},"references":{"factory_plan":{"id":"p1"}}}],"page":{"next":null}}`)
			})
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)
			client, err := circleci.NewClient(circleci.Config{Token: "test-token", BaseURL: srv.URL})
			assert.NilError(t, err)

			structure, comments, err := previewPlan(t.Context(), client, "p1")
			if tc.wantErr != "" {
				assert.Check(t, cmp.ErrorContains(err, tc.wantErr))
				return
			}
			assert.NilError(t, err)
			assert.Check(t, cmp.DeepEqual(structure, plan.Structure{Sections: []plan.Section{
				{Heading: "1. Outcome", Blocks: []plan.Block{{Type: "paragraph", Text: "It works."}}},
			}}))
			assert.Check(t, cmp.Len(comments, 1))
		})
	}
}

func TestPlanParents(t *testing.T) {
	flows := []circleci.Flow{{ID: "p1"}, {ID: "c1", Parent: "p1"}, {ID: "c2", Parent: "p1"}}

	got := planParents(flows)

	assert.Check(t, cmp.DeepEqual(got, map[string]string{"c1": "p1", "c2": "p1"}))
}

// A chat session's log reaches the chat as it is, each event by its kind, and
// an event of a kind the chat has no place for is left out.
func TestChatUpdate(t *testing.T) {
	u := chatUpdate(chunkd.SessionLog{
		LogID: "log-1", Next: 5, Busy: true, Activity: "Reading plan",
		Events: []chunkd.SessionLogEvent{
			{Seq: 0, Kind: chunkd.SessionLogMessage, Text: "hi"},
			{Seq: 1, Kind: chunkd.SessionLogActivity, Text: "Read plan"},
			{Seq: 2, Kind: "later", Text: "unknown"},
			{Seq: 3, Kind: chunkd.SessionLogReply, Text: "hello"},
			{Seq: 4, Kind: chunkd.SessionLogProblem, Text: "claude exited"},
		},
	})
	assert.Check(t, cmp.DeepEqual(u, chat.Update{
		LogID: "log-1", Next: 5, Busy: true, Activity: "Reading plan",
		Entries: []chat.Entry{{Message: "hi"}, {Activity: "Read plan"}, {Reply: "hello"}, {Problem: "claude exited"}},
	}))
}

// An existing plan opens with only the API: no checkout of its repo is looked
// for, whatever the directory the dashboard runs in, and the project check is
// not made.
func TestWatchPlansOpensWithoutACheckout(t *testing.T) {
	fake := fakes.NewFakeCircleCI()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	client, err := circleci.NewClient(circleci.Config{Token: "test-token", BaseURL: srv.URL})
	assert.NilError(t, err)
	p, err := client.CreatePlan(t.Context(), "a plan", "", "", "circleci/factory")
	assert.NilError(t, err)

	saved := checkWatchProject
	t.Cleanup(func() { checkWatchProject = saved })
	checked := false
	checkWatchProject = func(context.Context, string) error {
		checked = true
		return errors.New("no project")
	}
	// Not a git checkout, nor one of chunk's projects.
	t.Chdir(t.TempDir())

	plans := newWatchPlans(t.Context())
	t.Cleanup(plans.stop)
	plans.client = func() (*circleci.Client, error) { return client, nil }
	opened, err := plans.plan(t.Context(), "", p.ID)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(opened.Root, ""))
	assert.Assert(t, opened.Store != nil)
	assert.Check(t, cmp.Equal(opened.Store.ID(), p.ID))
	assert.Check(t, !checked, "the project was checked for an existing plan")
}

// A new plan checks the project the dashboard was opened in when it opens: a
// failure opens no plan, and a pass makes a store for the project.
func TestWatchPlansNewPlanChecksTheProject(t *testing.T) {
	fake := fakes.NewFakeCircleCI()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	client, err := circleci.NewClient(circleci.Config{Token: "test-token", BaseURL: srv.URL})
	assert.NilError(t, err)
	saved := checkWatchProject
	t.Cleanup(func() { checkWatchProject = saved })
	open := func(root string) (watch.OpenedPlan, error) {
		plans := newWatchPlans(t.Context())
		t.Cleanup(plans.stop)
		plans.client = func() (*circleci.Client, error) { return client, nil }
		return plans.plan(t.Context(), root, "")
	}

	t.Run("the check fails", func(t *testing.T) {
		var checked []string
		checkWatchProject = func(_ context.Context, root string) error {
			checked = append(checked, root)
			return errors.New("this project has no git remote named origin")
		}
		opened, err := open("/src/chunk-cli")
		assert.Check(t, cmp.Error(err, "this project has no git remote named origin"))
		assert.Check(t, opened.Store == nil)
		assert.Check(t, cmp.DeepEqual(checked, []string{"/src/chunk-cli"}))
	})

	t.Run("the check passes", func(t *testing.T) {
		checkWatchProject = func(context.Context, string) error { return nil }
		opened, err := open("/src/chunk-cli")
		assert.NilError(t, err)
		assert.Assert(t, opened.Store != nil)
		assert.Check(t, cmp.Equal(opened.Store.ID(), ""))
		assert.Check(t, cmp.Equal(opened.Root, "/src/chunk-cli"))
	})

	t.Run("outside a repository", func(t *testing.T) {
		checkWatchProject = watchPlanProject
		opened, err := open("")
		assert.Check(t, cmp.Error(err, "open chunk ui in a local repository to make a plan"))
		assert.Check(t, opened.Store == nil)
	})
}

// The flow list reads the worker that claims a flow with what it reports of
// the flow, and none for a flow no worker claims.
func TestReadWorker(t *testing.T) {
	fake := fakes.NewFakeCircleCI()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	client, err := circleci.NewClient(circleci.Config{Token: "test-token", BaseURL: srv.URL})
	assert.NilError(t, err)
	p, err := client.CreatePlan(t.Context(), "a plan", "", "", "circleci/factory")
	assert.NilError(t, err)

	w, err := readWorker(t.Context(), client, p.ID)
	assert.NilError(t, err)
	assert.Check(t, w == nil, "a worker is read for an unclaimed plan")

	fake.PutFactoryWorker(fakes.FactoryWorker{
		ID: "w1", Hostname: "scotts-mbp", Phase: "started", Health: "ok",
		Headless: []fakes.FactoryHeadless{{FlowID: p.ID, Role: "architect", State: "running", Health: "ok"}},
	})
	fake.ClaimFactoryPlanForWorker(p.ID, "w1")
	w, err = readWorker(t.Context(), client, p.ID)
	assert.NilError(t, err)
	assert.Check(t, cmp.DeepEqual(w, &plan.Worker{
		ID: "w1", Hostname: "scotts-mbp", Live: true,
		Headless: []plan.Headless{{Role: "architect", State: "running", Health: "ok"}},
	}))
	assert.Check(t, cmp.Equal(plan.WorkerLine(w, ""), "Worker scotts-mbp · architect running"))

	// A flow factory does not have is an error, not an unread worker.
	_, err = readWorker(t.Context(), client, "no-such-plan")
	assert.Check(t, cmp.ErrorContains(err, "get the plan's flow"))
}

// factoryDelete deletes the plan in factory and gives factory's refusal as it
// gives it; a client that cannot be made fails before any request.
func TestFactoryDelete(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		wantErr string
		noReq   bool
	}{
		{
			name:   "no content",
			status: http.StatusNoContent,
		},
		{
			name:   "ok",
			status: http.StatusOK,
			body:   `{}`,
		},
		{
			name:    "refused",
			status:  http.StatusConflict,
			body:    `{"message":"plan has sub-plans"}`,
			wantErr: "plan has sub-plans",
		},
		{
			name:    "no client",
			noReq:   true,
			wantErr: "no saved token",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var seen []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				seen = append(seen, r.Method+" "+r.URL.Path)
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			client := func() (*circleci.Client, error) {
				if tc.noReq {
					return nil, errors.New("no saved token")
				}
				return circleci.NewClient(circleci.Config{Token: "test-token", BaseURL: srv.URL})
			}

			err := factoryDelete{client: client}.Delete(t.Context(), "p1")
			if tc.wantErr == "" {
				assert.NilError(t, err)
			} else {
				assert.Check(t, cmp.ErrorContains(err, tc.wantErr))
			}
			mu.Lock()
			defer mu.Unlock()
			if tc.noReq {
				assert.Check(t, cmp.Len(seen, 0))
				return
			}
			assert.Check(t, cmp.DeepEqual(seen, []string{"DELETE /api/v3/factory/plans/p1"}))
		})
	}
}

// A blocker is read as the blockers endpoint serves it.
func TestBlockerStates(t *testing.T) {
	for _, tc := range []struct {
		name     string
		blockers []circleci.Blocker
		want     []planstate.Blocker
	}{
		{
			name:     "an active blocker",
			blockers: []circleci.Blocker{{ID: "p-41", Title: "Add retry config", State: "integrate", Active: true}},
			want:     []planstate.Blocker{{Title: "Add retry config", State: "integrate", Active: true}},
		},
		{
			name:     "a merged blocker, as the endpoint serves it",
			blockers: []circleci.Blocker{{ID: "p-41", Title: "Add retry config", State: "ended", Outcome: "merged"}},
			want:     []planstate.Blocker{{Title: "Add retry config", State: "ended", Outcome: "merged", Active: false}},
		},
		{
			name: "none",
			want: []planstate.Blocker{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Check(t, cmp.DeepEqual(blockerStates(tc.blockers), tc.want))
		})
	}
}

func newTestPRs(t *testing.T) (*githubPRs, *fakes.FakeGitHub) {
	t.Helper()
	gh := fakes.NewFakeGitHub()
	srv := httptest.NewServer(gh)
	t.Cleanup(srv.Close)
	c, err := github.New(github.Config{Token: "tok", BaseURL: srv.URL})
	assert.NilError(t, err)
	return &githubPRs{c: c}, gh
}

func TestGitHubPRsStatusMapsFields(t *testing.T) {
	prs, gh := newTestPRs(t)
	gh.SetPullRequestProgress(991, `{"number":991,"state":"OPEN","isDraft":true,"mergeable":"MERGEABLE",
		"mergeStateStatus":"DRAFT","viewerDefaultMergeMethod":"REBASE","baseRefName":"main",
		"headRefName":"factory/add-retries","headRefOid":"a1b2c3d"}`)
	got, err := prs.PullRequest(t.Context(), "https://github.com/o/r/pull/991")
	assert.NilError(t, err)
	assert.Check(t, cmp.DeepEqual(got, plan.PullRequest{
		Number: 991, State: plan.PROpen, Draft: true, Mergeable: "MERGEABLE", MergeState: "DRAFT",
		Method: "REBASE", Base: "main", Head: "factory/add-retries", HeadSHA: "a1b2c3d",
	}))
}

func TestGitHubPRsMergeSendsMethodAndSHA(t *testing.T) {
	prs, gh := newTestPRs(t)
	gh.SetPullRequestProgress(991, `{"number":991,"headRefOid":"a1b2c3d"}`)
	err := prs.Merge(t.Context(), "https://github.com/o/r/pull/991", plan.PullRequest{Method: "SQUASH", HeadSHA: "a1b2c3d"})
	assert.NilError(t, err)
	merges := gh.Merges()
	assert.Check(t, cmp.DeepEqual(merges, []fakes.Merge{{Number: 991, Method: "squash", SHA: "a1b2c3d"}}))
}

func TestGitHubPRsMergeHeadChanged(t *testing.T) {
	prs, gh := newTestPRs(t)
	gh.SetPullRequestProgress(991, `{"number":991,"headRefOid":"new"}`)
	err := prs.Merge(t.Context(), "https://github.com/o/r/pull/991", plan.PullRequest{Method: "MERGE", HeadSHA: "old"})
	assert.Check(t, cmp.ErrorIs(err, plan.ErrHeadChanged))
}

func TestGitHubPRsDiffTooLargeAndBadURL(t *testing.T) {
	prs, gh := newTestPRs(t)
	gh.RefuseDiff(992, http.StatusNotAcceptable)
	_, err := prs.Diff(t.Context(), "https://github.com/o/r/pull/992")
	assert.Check(t, cmp.ErrorIs(err, plan.ErrDiffTooLarge))
	_, err = prs.PullRequest(t.Context(), "https://example.com/nope")
	assert.Check(t, cmp.ErrorIs(err, plan.ErrBadURL))
}

func TestNewPullRequestsNilWithoutToken(t *testing.T) {
	gokeyring.MockInit()
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	prs := newPullRequests()
	assert.Check(t, prs == nil)
}
