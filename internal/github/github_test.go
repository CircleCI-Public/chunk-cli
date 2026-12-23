package github_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/github"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakes"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fixtures"
)

// newTestClient creates a Client wired to the given fake server.
func newTestClient(t *testing.T, srv *httptest.Server) *github.Client {
	t.Helper()
	c, err := github.New(github.Config{Token: "test-token", BaseURL: srv.URL})
	if err != nil {
		t.Fatalf("github.New: %v", err)
	}
	return c
}

// --- New ---

func TestNew_MissingToken(t *testing.T) {
	_, err := github.New(github.Config{BaseURL: "http://localhost"})
	if err == nil {
		t.Fatal("expected error when token is empty")
	}
}

func TestNew_DefaultURL(t *testing.T) {
	c, err := github.New(github.Config{Token: "tok", BaseURL: "https://api.github.com"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c == nil {
		t.Fatal("expected non-nil client")
	}
}

// --- ValidateOrg ---

func TestValidateOrg(t *testing.T) {
	gh := fakes.NewFakeGitHub()
	srv := httptest.NewServer(gh)
	defer srv.Close()
	c := newTestClient(t, srv)

	t.Run("success", func(t *testing.T) {
		gh.SetOrgValidation(fixtures.OrgValidationResponse("my-org"))
		if err := c.ValidateOrg(context.Background(), "my-org"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("not found", func(t *testing.T) {
		gh.SetOrgValidation(`{
			"data": {"organization": null},
			"errors": [{"type": "NOT_FOUND", "message": "Could not resolve to an Organization with the login of 'no-org'."}]
		}`)
		err := c.ValidateOrg(context.Background(), "no-org")
		if err == nil {
			t.Fatal("expected error for missing org")
		}
	})
}

// --- CheckRateLimit ---

func TestCheckRateLimit(t *testing.T) {
	gh := fakes.NewFakeGitHub()
	srv := httptest.NewServer(gh)
	defer srv.Close()
	c := newTestClient(t, srv)

	if err := c.CheckRateLimit(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// --- FetchOrgRepos ---

func TestFetchOrgRepos(t *testing.T) {
	gh := fakes.NewFakeGitHub()
	srv := httptest.NewServer(gh)
	defer srv.Close()
	c := newTestClient(t, srv)

	t.Run("filter bypass", func(t *testing.T) {
		repos, err := c.FetchOrgRepos(context.Background(), "org", []string{"a", "b"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(repos) != 2 || repos[0] != "a" || repos[1] != "b" {
			t.Fatalf("expected [a b], got %v", repos)
		}
	})

	t.Run("fetches from API", func(t *testing.T) {
		gh.SetOrgRepos(fixtures.OrgReposResponse("repo-x", "repo-y", "repo-z"))
		repos, err := c.FetchOrgRepos(context.Background(), "org", nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(repos) != 3 {
			t.Fatalf("expected 3 repos, got %d", len(repos))
		}
		if repos[0] != "repo-x" || repos[1] != "repo-y" || repos[2] != "repo-z" {
			t.Fatalf("unexpected repos: %v", repos)
		}
	})

	t.Run("resolution error", func(t *testing.T) {
		gh.SetOrgRepos(`{
			"data": null,
			"errors": [{"type": "NOT_FOUND", "message": "Could not resolve to an Organization with the login of 'bad-org'."}]
		}`)
		_, err := c.FetchOrgRepos(context.Background(), "bad-org", nil)
		if err == nil {
			t.Fatal("expected error for unresolvable org")
		}
	})

	t.Run("nil data", func(t *testing.T) {
		gh.SetOrgRepos(`{"data": null}`)
		_, err := c.FetchOrgRepos(context.Background(), "org", nil)
		if err == nil {
			t.Fatal("expected error for nil data")
		}
	})
}

// --- Request recording ---

func TestAuthHeader(t *testing.T) {
	gh := fakes.NewFakeGitHub()
	srv := httptest.NewServer(gh)
	defer srv.Close()
	c := newTestClient(t, srv)

	_ = c.CheckRateLimit(context.Background())

	reqs := gh.Recorder.AllRequests()
	if len(reqs) == 0 {
		t.Fatal("expected at least one request")
	}
	auth := reqs[0].Header.Get("Authorization")
	if auth != "token test-token" {
		t.Errorf("auth header: got %q, want %q", auth, "token test-token")
	}
}

// --- FetchPRProgress ---

func TestFetchPRProgress(t *testing.T) {
	gh := fakes.NewFakeGitHub()
	srv := httptest.NewServer(gh)
	defer srv.Close()
	c := newTestClient(t, srv)

	// reviewer a asked for changes and then approved, so only b still blocks.
	gh.SetPullRequestProgress(3, `{
		"state": "OPEN", "isDraft": true,
		"reviewRequests": {"totalCount": 1},
		"reviews": {"totalCount": 4, "nodes": [
			{"state": "CHANGES_REQUESTED", "author": {"login": "a"}},
			{"state": "COMMENTED", "author": {"login": "b"}},
			{"state": "APPROVED", "author": {"login": "a"}},
			{"state": "CHANGES_REQUESTED", "author": {"login": "b"}}
		]},
		"reviewThreads": {"nodes": [{"isResolved": true}, {"isResolved": false}, {"isResolved": false}]},
		"commits": {"nodes": [{"commit": {"statusCheckRollup": {"state": "FAILURE"}}}]}
	}`)
	got, err := c.FetchPRProgress(context.Background(), "acme", "widgets", 3)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := github.PRProgress{
		State: "OPEN", Draft: true, ReviewRequested: true, Reviewed: true,
		ChangesRequested: true, OpenThreads: 2, CheckState: "FAILURE",
	}
	if got == nil || *got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	gh.SetPullRequestProgress(4, `{
		"state": "OPEN",
		"reviews": {"totalCount": 2, "nodes": [
			{"state": "CHANGES_REQUESTED", "author": {"login": "a"}},
			{"state": "APPROVED", "author": {"login": "a"}}
		]}
	}`)
	got, err = c.FetchPRProgress(context.Background(), "acme", "widgets", 4)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.ChangesRequested {
		t.Fatalf("a reviewer who went on to approve still blocks: %+v", got)
	}
}

func TestParsePullRequestURL(t *testing.T) {
	tests := []struct {
		name    string
		url     string
		owner   string
		repo    string
		number  int
		wantErr bool
	}{
		{
			name:   "plain",
			url:    "https://github.com/CircleCI-Public/chunk-cli/pull/991",
			owner:  "CircleCI-Public",
			repo:   "chunk-cli",
			number: 991,
		},
		{
			name:   "trailing slash",
			url:    "https://github.com/o/r/pull/7/",
			owner:  "o",
			repo:   "r",
			number: 7,
		},
		{
			name:   "fragment",
			url:    "https://github.com/o/r/pull/7#issuecomment-1",
			owner:  "o",
			repo:   "r",
			number: 7,
		},
		{
			name:   "enterprise host",
			url:    "https://ghe.example.com/o/r/pull/3",
			owner:  "o",
			repo:   "r",
			number: 3,
		},
		{
			name:    "http",
			url:     "http://github.com/o/r/pull/3",
			wantErr: true,
		},
		{
			name:    "issue not pull",
			url:     "https://github.com/o/r/issues/3",
			wantErr: true,
		},
		{
			name:    "no number",
			url:     "https://github.com/o/r/pull/",
			wantErr: true,
		},
		{
			name:    "not a number",
			url:     "https://github.com/o/r/pull/x",
			wantErr: true,
		},
		{
			name:    "extra path",
			url:     "https://github.com/o/r/pull/3/files",
			wantErr: true,
		},
		{
			name:    "empty",
			url:     "",
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			owner, repo, number, err := github.ParsePullRequestURL(tt.url)
			if tt.wantErr {
				assert.Check(t, cmp.ErrorIs(err, github.ErrBadPullRequestURL))
				return
			}
			assert.NilError(t, err)
			assert.Check(t, cmp.Equal(owner, tt.owner))
			assert.Check(t, cmp.Equal(repo, tt.repo))
			assert.Check(t, cmp.Equal(number, tt.number))
		})
	}
}

func TestPullRequestStatus(t *testing.T) {
	gh := fakes.NewFakeGitHub()
	srv := httptest.NewServer(gh)
	t.Cleanup(srv.Close)
	gh.SetPullRequestProgress(991, `{"number":991,"state":"OPEN","isDraft":false,"mergeable":"MERGEABLE",
		"mergeStateStatus":"CLEAN","viewerDefaultMergeMethod":"SQUASH","baseRefName":"main",
		"headRefName":"factory/add-retries","headRefOid":"a1b2c3d4e5f6"}`)
	c := newTestClient(t, srv)

	st, err := c.PullRequestStatus(t.Context(), "https://github.com/o/r/pull/991")
	assert.NilError(t, err)
	assert.Check(t, cmp.DeepEqual(st, github.PullRequestStatus{
		Number: 991, State: "OPEN", Mergeable: "MERGEABLE", MergeState: "CLEAN",
		Method: "SQUASH", Base: "main", Head: "factory/add-retries", HeadSHA: "a1b2c3d4e5f6",
	}))

	_, err = c.PullRequestStatus(t.Context(), "https://github.com/o/r/issues/1")
	assert.Check(t, cmp.ErrorIs(err, github.ErrBadPullRequestURL)) // no request is made
}

func TestPullRequestDiff(t *testing.T) {
	gh := fakes.NewFakeGitHub()
	srv := httptest.NewServer(gh)
	t.Cleanup(srv.Close)
	gh.SetPullRequestDiff(991, "diff --git a/x b/x\n+added\n")
	gh.RefuseDiff(992, http.StatusNotAcceptable)
	gh.RefuseDiff(993, http.StatusNotFound)
	c := newTestClient(t, srv)

	got, err := c.PullRequestDiff(t.Context(), "https://github.com/o/r/pull/991")
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(got, "diff --git a/x b/x\n+added\n"))

	_, err = c.PullRequestDiff(t.Context(), "https://github.com/o/r/pull/992")
	assert.Check(t, cmp.ErrorIs(err, github.ErrDiffTooLarge))

	_, err = c.PullRequestDiff(t.Context(), "https://github.com/o/r/pull/993")
	assert.Check(t, err != nil)
	assert.Check(t, !errors.Is(err, github.ErrDiffTooLarge))
}

func TestMergePullRequest(t *testing.T) {
	gh := fakes.NewFakeGitHub()
	srv := httptest.NewServer(gh)
	t.Cleanup(srv.Close)
	gh.SetPullRequestProgress(991, `{"number":991,"headRefOid":"a1b2c3d"}`)
	gh.SetPullRequestProgress(992, `{"number":992,"headRefOid":"zzz"}`)
	gh.SetPullRequestProgress(993, `{"number":993,"headRefOid":"a1"}`)
	gh.RefuseMerge(993, http.StatusMethodNotAllowed, "Pull Request is not mergeable")
	gh.SetPullRequestProgress(994, `{"number":994,"headRefOid":"a1"}`)
	gh.RefuseMerge(994, http.StatusForbidden, "Resource not accessible by integration")
	c := newTestClient(t, srv)

	t.Run("ok records method and sha", func(t *testing.T) {
		err := c.MergePullRequest(t.Context(), "https://github.com/o/r/pull/991", "SQUASH", "a1b2c3d")
		assert.NilError(t, err)
		merges := gh.Merges()
		assert.Check(t, cmp.DeepEqual(merges, []fakes.Merge{{Number: 991, Method: "squash", SHA: "a1b2c3d"}}))
	})
	t.Run("head moved is ErrHeadChanged", func(t *testing.T) {
		err := c.MergePullRequest(t.Context(), "https://github.com/o/r/pull/992", "MERGE", "a1b2c3d")
		assert.Check(t, cmp.ErrorIs(err, github.ErrHeadChanged))
	})
	t.Run("405 carries GitHub's message", func(t *testing.T) {
		err := c.MergePullRequest(t.Context(), "https://github.com/o/r/pull/993", "REBASE", "a1")
		assert.Check(t, err != nil)
		assert.Check(t, !errors.Is(err, github.ErrHeadChanged))
		assert.Check(t, cmp.ErrorContains(err, "Pull Request is not mergeable"))
	})
	t.Run("403 carries GitHub's message", func(t *testing.T) {
		err := c.MergePullRequest(t.Context(), "https://github.com/o/r/pull/994", "MERGE", "a1")
		assert.Check(t, cmp.ErrorContains(err, "Resource not accessible by integration"))
		assert.Assert(t, err != nil)
		assert.Check(t, !strings.Contains(err.Error(), "open a pull request"))
		assert.Check(t, cmp.ErrorContains(err, "merge a pull request"))
	})
}
