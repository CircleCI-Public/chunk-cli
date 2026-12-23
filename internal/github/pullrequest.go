package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	hc "github.com/CircleCI-Public/chunk-cli/internal/httpcl"
)

// NewPullRequest is a pull request to open.
type NewPullRequest struct {
	// Base is the branch the change is for and Head the branch that has it.
	// Both must exist on the repository.
	Base, Head string
	Title      string
	Body       string
	Draft      bool
}

// PullRequest is a pull request that was opened.
type PullRequest struct {
	Number int
	URL    string
}

// CreatePullRequest opens a pull request on owner/repo. A refusal carries the
// reason GitHub gave, such as a pull request for the branch already existing,
// and one for a token that cannot open pull requests says what it lacks.
func (c *Client) CreatePullRequest(ctx context.Context, owner, repo string, in NewPullRequest) (*PullRequest, error) {
	body := map[string]any{
		"title": in.Title,
		"head":  in.Head,
		"base":  in.Base,
		"body":  in.Body,
		"draft": in.Draft,
	}
	var out struct {
		Number  int    `json:"number"`
		HTMLURL string `json:"html_url"`
	}
	req := hc.NewRequest(http.MethodPost, "/repos/"+owner+"/"+repo+"/pulls",
		hc.Body(body), hc.JSONDecoder(&out))
	if _, err := c.http.Call(ctx, req); err != nil {
		return nil, pullRequestErr("open pull request", owner+"/"+repo, needOpenPR, err)
	}
	if out.HTMLURL == "" {
		return nil, fmt.Errorf("open pull request: GitHub answered without the pull request's address")
	}
	return &PullRequest{Number: out.Number, URL: out.HTMLURL}, nil
}

// OpenPullRequestForBranch is the open pull request whose head is branch on
// owner/repo, or nil when there is none. It answers the question a refused
// CreatePullRequest leaves: whether the branch already has one, which a branch
// pushed a second time does.
func (c *Client) OpenPullRequestForBranch(ctx context.Context, owner, repo, branch string) (*PullRequest, error) {
	var out []struct {
		Number  int    `json:"number"`
		HTMLURL string `json:"html_url"`
	}
	req := hc.NewRequest(http.MethodGet, "/repos/"+owner+"/"+repo+"/pulls",
		hc.QueryParam("head", owner+":"+branch), hc.QueryParam("state", "open"), hc.QueryParam("per_page", "1"),
		hc.JSONDecoder(&out))
	if _, err := c.http.Call(ctx, req); err != nil {
		return nil, pullRequestErr("look for an open pull request", owner+"/"+repo, needOpenPR, err)
	}
	if len(out) == 0 || out[0].HTMLURL == "" {
		return nil, nil
	}
	return &PullRequest{Number: out[0].Number, URL: out[0].HTMLURL}, nil
}

// DefaultBranch is the branch owner/repo's pull requests target by default.
func (c *Client) DefaultBranch(ctx context.Context, owner, repo string) (string, error) {
	var out struct {
		DefaultBranch string `json:"default_branch"`
	}
	req := hc.NewRequest(http.MethodGet, "/repos/"+owner+"/"+repo, hc.JSONDecoder(&out))
	if _, err := c.http.Call(ctx, req); err != nil {
		return "", pullRequestErr("look up the default branch", owner+"/"+repo, needOpenPR, err)
	}
	if out.DefaultBranch == "" {
		return "", fmt.Errorf("look up the default branch: GitHub did not name one for %s/%s", owner, repo)
	}
	return out.DefaultBranch, nil
}

const (
	needOpenPR  = "open a pull request there (it needs write access to pull requests: the repo scope, or a fine-grained token's Pull requests: write)"
	needReadPR  = "read its pull requests (it needs the repo scope, or a fine-grained token's Pull requests: read)"
	needMergePR = "merge a pull request there (it needs the repo scope, or a fine-grained token's Contents: write and Pull requests: write)"
)

// pullRequestErr turns a refused request into a StatusError that says what
// GitHub said, and for the refusals a token causes, what to do about it;
// need says what the operation requires of the token.
func pullRequestErr(op, repo, need string, err error) error {
	var he *hc.HTTPError
	if !errors.As(err, &he) {
		return fmt.Errorf("%s: %w", op, err)
	}
	msg := serverMessage(he.Body)
	switch he.StatusCode {
	case http.StatusUnauthorized:
		msg = "the GitHub token was not accepted"
	case http.StatusForbidden, http.StatusNotFound:
		// An organization with single sign-on refuses a token until it is authorized
		// there, which no scope fixes.
		if strings.Contains(strings.ToLower(msg), "saml") {
			msg = "the GitHub token must be authorized for this organization's single sign-on: open " +
				"https://github.com/settings/tokens, choose the token, then Configure SSO and Authorize; GitHub said: " + msg
			break
		}
		// GitHub answers 404 for a repository a token cannot see, and 403 or 404
		// for one it can read but not write.
		msg = fmt.Sprintf("the GitHub token has no access to %s, or not enough to %s; GitHub said: %s",
			repo, need, orNothing(msg))
	}
	return &StatusError{Op: op, StatusCode: he.StatusCode, ServerMessage: msg}
}

func orNothing(s string) string {
	if s == "" {
		return "nothing"
	}
	return s
}

// serverMessage reads the explanation out of a GitHub error body, joining the
// reasons it lists for a validation failure: {"message": "Validation Failed",
// "errors": [{"message": "A pull request already exists for ..."}]}.
func serverMessage(body []byte) string {
	var parsed struct {
		Message string `json:"message"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &parsed) != nil {
		return ""
	}
	parts := []string{parsed.Message}
	for _, e := range parsed.Errors {
		if e.Message != "" {
			parts = append(parts, e.Message)
		}
	}
	return strings.Join(parts, ": ")
}

var (
	// ErrBadPullRequestURL is returned when the URL is not https://HOST/OWNER/REPO/pull/N.
	ErrBadPullRequestURL = errors.New("not a pull request URL")
	// ErrDiffTooLarge is returned when GitHub answers 406: the diff exceeds its limits.
	ErrDiffTooLarge = errors.New("diff too large")
	// ErrHeadChanged is returned when GitHub answers 409: the head is not the sha sent.
	ErrHeadChanged = errors.New("pull request head changed")
)

// PullRequestStatus is a pull request's state and mergeability, as GitHub
// reports it; field values are GitHub's enum strings.
type PullRequestStatus struct {
	Number     int
	State      string // OPEN, MERGED, CLOSED
	Draft      bool
	Mergeable  string // MERGEABLE, CONFLICTING, UNKNOWN
	MergeState string // CLEAN, HAS_HOOKS, UNSTABLE, BLOCKED, BEHIND, DIRTY, DRAFT, UNKNOWN
	Method     string // viewerDefaultMergeMethod: MERGE, SQUASH, REBASE
	Base, Head string
	HeadSHA    string
}

// ParsePullRequestURL accepts https://HOST/OWNER/REPO/pull/N, with an optional
// trailing slash or fragment.
func ParsePullRequestURL(raw string) (owner, repo string, number int, err error) {
	bad := fmt.Errorf("%w: %q", ErrBadPullRequestURL, raw)
	u, perr := url.Parse(raw)
	if perr != nil || u.Scheme != "https" || u.Host == "" {
		return "", "", 0, bad
	}
	parts := strings.Split(strings.TrimSuffix(u.Path, "/"), "/")
	if len(parts) != 5 || parts[0] != "" || parts[1] == "" || parts[2] == "" || parts[3] != "pull" {
		return "", "", 0, bad
	}
	n, aerr := strconv.Atoi(parts[4])
	if aerr != nil || n <= 0 {
		return "", "", 0, bad
	}
	return parts[1], parts[2], n, nil
}

const pullRequestStatusQuery = `
  query($owner: String!, $repo: String!, $number: Int!) {
    repository(owner: $owner, name: $repo) {
      pullRequest(number: $number) {
        number state isDraft mergeable mergeStateStatus
        viewerDefaultMergeMethod baseRefName headRefName headRefOid
      }
    }
  }
`

type pullRequestStatusData struct {
	Repository *struct {
		PullRequest *struct {
			Number                   int    `json:"number"`
			State                    string `json:"state"`
			IsDraft                  bool   `json:"isDraft"`
			Mergeable                string `json:"mergeable"`
			MergeStateStatus         string `json:"mergeStateStatus"`
			ViewerDefaultMergeMethod string `json:"viewerDefaultMergeMethod"`
			BaseRefName              string `json:"baseRefName"`
			HeadRefName              string `json:"headRefName"`
			HeadRefOid               string `json:"headRefOid"`
		} `json:"pullRequest"`
	} `json:"repository"`
}

// PullRequestStatus reports the state and mergeability of the pull request at url.
func (c *Client) PullRequestStatus(ctx context.Context, url string) (PullRequestStatus, error) {
	owner, repo, number, err := ParsePullRequestURL(url)
	if err != nil {
		return PullRequestStatus{}, err
	}
	var resp graphQLResponse[pullRequestStatusData]
	vars := map[string]any{"owner": owner, "repo": repo, "number": number}
	if err := c.doWithRetry(ctx, pullRequestStatusQuery, vars, &resp); err != nil {
		return PullRequestStatus{}, fmt.Errorf("pull request status: %w", err)
	}
	if resp.Data == nil || resp.Data.Repository == nil || resp.Data.Repository.PullRequest == nil {
		return PullRequestStatus{}, fmt.Errorf("pull request status: %s/%s#%d not found or not visible to the GitHub token", owner, repo, number)
	}
	pr := resp.Data.Repository.PullRequest
	return PullRequestStatus{
		Number:     pr.Number,
		State:      pr.State,
		Draft:      pr.IsDraft,
		Mergeable:  pr.Mergeable,
		MergeState: pr.MergeStateStatus,
		Method:     pr.ViewerDefaultMergeMethod,
		Base:       pr.BaseRefName,
		Head:       pr.HeadRefName,
		HeadSHA:    pr.HeadRefOid,
	}, nil
}

// PullRequestDiff returns GitHub's diff of the pull request at url.
func (c *Client) PullRequestDiff(ctx context.Context, url string) (string, error) {
	owner, repo, number, err := ParsePullRequestURL(url)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	req := hc.NewRequest(http.MethodGet, "/repos/"+owner+"/"+repo+"/pulls/"+strconv.Itoa(number),
		hc.Header("Accept", "application/vnd.github.diff"),
		hc.Decoder(func(r io.Reader) error {
			_, err := io.Copy(&sb, r)
			return err
		}))
	if _, err := c.http.Call(ctx, req); err != nil {
		var he *hc.HTTPError
		if !errors.As(err, &he) {
			return "", fmt.Errorf("fetch diff: %w", err)
		}
		switch he.StatusCode {
		case http.StatusNotAcceptable:
			return "", ErrDiffTooLarge
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
			return "", pullRequestErr("fetch diff", owner+"/"+repo, needReadPR, err)
		}
		return "", fmt.Errorf("fetch diff: %s", orStatus(serverMessage(he.Body), he.StatusCode))
	}
	return sb.String(), nil
}

// MergePullRequest merges the pull request at url with method (MERGE, SQUASH or
// REBASE). GitHub refuses with ErrHeadChanged when the head is no longer sha.
func (c *Client) MergePullRequest(ctx context.Context, url, method, sha string) error {
	owner, repo, number, err := ParsePullRequestURL(url)
	if err != nil {
		return err
	}
	req := hc.NewRequest(http.MethodPut, "/repos/"+owner+"/"+repo+"/pulls/"+strconv.Itoa(number)+"/merge",
		hc.Body(map[string]string{"merge_method": strings.ToLower(method), "sha": sha}))
	if _, err := c.http.Call(ctx, req); err != nil {
		var he *hc.HTTPError
		if !errors.As(err, &he) {
			return fmt.Errorf("merge pull request: %w", err)
		}
		switch he.StatusCode {
		case http.StatusConflict:
			return ErrHeadChanged
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
			return pullRequestErr("merge pull request", owner+"/"+repo, needMergePR, err)
		}
		return fmt.Errorf("merge pull request: %s", orStatus(serverMessage(he.Body), he.StatusCode))
	}
	return nil
}

func orStatus(msg string, status int) string {
	if msg != "" {
		return msg
	}
	return fmt.Sprintf("%d %s", status, http.StatusText(status))
}
