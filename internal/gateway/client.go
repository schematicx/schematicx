package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/schematicx/schematicx/internal/github"
)

// Client calls a gateway's actions with the same methods as *github.Client, holding the key its Server made.
type Client struct {
	// BaseURL is the gateway's root, such as http://127.0.0.1:4000.
	BaseURL string
	// HTTP sends the requests; nil means http.DefaultClient.
	HTTP *http.Client
	key  string
}

// PullRequest returns pull request number of repo (owner/repo); one GitHub does not have is an error wrapping
// github.ErrNoSuchPullRequest.
func (c *Client) PullRequest(ctx context.Context, repo string, number int) (github.PullRequest, error) {
	var pr github.PullRequest
	if err := c.call(ctx, http.MethodGet, repo, "/pulls/"+strconv.Itoa(number), nil, &pr); err != nil {
		return github.PullRequest{}, fmt.Errorf("read PR #%d in %s: %w", number, repo, err)
	}
	return pr, nil
}

// ListOpenPullRequests returns every open pull request of repo (owner/repo).
func (c *Client) ListOpenPullRequests(ctx context.Context, repo string) ([]github.PullRequest, error) {
	var pulls []github.PullRequest
	if err := c.call(ctx, http.MethodGet, repo, "/pulls", nil, &pulls); err != nil {
		return nil, fmt.Errorf("list open PRs of %s: %w", repo, err)
	}
	return pulls, nil
}

// OpenPullRequest opens a pull request in repo (owner/repo) from the branch head into base and returns it.
func (c *Client) OpenPullRequest(ctx context.Context, repo, title, head, base, body string) (github.PullRequest,
	error,
) {
	request := openPullRequestWire{Title: title, Head: head, Base: base, Body: body}
	var pr github.PullRequest
	if err := c.call(ctx, http.MethodPost, repo, "/pulls", request, &pr); err != nil {
		return github.PullRequest{}, fmt.Errorf("open PR of %s into %s in %s: %w", head, base, repo, err)
	}
	return pr, nil
}

// Checks returns the check runs and then the commit statuses of commit sha in repo (owner/repo).
func (c *Client) Checks(ctx context.Context, repo, sha string) ([]github.Check, error) {
	var checks []github.Check
	if err := c.call(ctx, http.MethodGet, repo, "/commits/"+url.PathEscape(sha)+"/checks", nil, &checks); err != nil {
		return nil, fmt.Errorf("read checks of %s in %s: %w", sha, repo, err)
	}
	return checks, nil
}

// DefaultBranch returns the name of repo's (owner/repo) default branch.
func (c *Client) DefaultBranch(ctx context.Context, repo string) (string, error) {
	var wire defaultBranchWire
	if err := c.call(ctx, http.MethodGet, repo, "/default-branch", nil, &wire); err != nil {
		return "", fmt.Errorf("read default branch of %s: %w", repo, err)
	}
	return wire.DefaultBranch, nil
}

// call sends one method request for the action at path under repo's root, with body as JSON when it is not nil, and
// decodes the answer into into. An error answer is the Go error it stands for; an answer lost after the request went
// out is an *OutcomeUnknownError.
func (c *Client) call(ctx context.Context, method, repo, path string, body, into any) error {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return fmt.Errorf("repository %q is not owner/repo", repo)
	}
	action := "/gateway/v1/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name) + path
	var reqBody io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode %s %s: %w", method, action, err)
		}
		reqBody = bytes.NewReader(encoded)
	}
	var wrote atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteRequest: func(httptrace.WroteRequestInfo) { wrote.Store(true) },
	})
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+action, reqBody)
	if err != nil {
		return err
	}
	// net/http sends a GET again on its own when a reused connection breaks before the answer; a fresh connection
	// each time keeps every action sent once.
	req.Close = true
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		if wrote.Load() {
			return &OutcomeUnknownError{Method: method, Path: action, Err: err}
		}
		return fmt.Errorf("reach the gateway: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		return &OutcomeUnknownError{Method: method, Path: action, Err: err}
	}
	if resp.StatusCode != http.StatusOK {
		var wire errorWire
		if err := json.Unmarshal(answer, &wire); err != nil || wire.Kind == "" {
			return fmt.Errorf("%s %s: the gateway answered %s without an error kind", method, action, resp.Status)
		}
		return wire.err()
	}
	if err := json.Unmarshal(answer, into); err != nil {
		return &OutcomeUnknownError{Method: method, Path: action, Err: err}
	}
	return nil
}
