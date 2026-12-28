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

// FindPullRequest returns the first pull request of repo (owner/repo) from owner's branch in any state, or nil when
// the branch has none.
func (c *Client) FindPullRequest(ctx context.Context, repo, owner, branch string) (*github.PullRequest, error) {
	query := url.Values{"owner": {owner}, "branch": {branch}}
	var pr *github.PullRequest
	if err := c.call(ctx, http.MethodGet, repo, "/branch-pull?"+query.Encode(), nil, &pr); err != nil {
		return nil, fmt.Errorf("find PR of %s in %s: %w", branch, repo, err)
	}
	return pr, nil
}

// FileAt returns the content of the file at path in repo (owner/repo) at ref, and false when ref has no such file.
func (c *Client) FileAt(ctx context.Context, repo, path, ref string) (string, bool, error) {
	var wire fileWire
	query := url.Values{"path": {path}, "ref": {ref}}
	if err := c.call(ctx, http.MethodGet, repo, "/file?"+query.Encode(), nil, &wire); err != nil {
		return "", false, fmt.Errorf("read %s of %s at %s: %w", path, repo, ref, err)
	}
	return wire.Content, wire.Found, nil
}

// CompareDiff returns the diff of head against its merge base with base in repo (owner/repo).
func (c *Client) CompareDiff(ctx context.Context, repo, base, head string) (string, error) {
	var wire diffWire
	query := url.Values{"base": {base}, "head": {head}}
	if err := c.call(ctx, http.MethodGet, repo, "/compare?"+query.Encode(), nil, &wire); err != nil {
		return "", fmt.Errorf("read diff of %s...%s in %s: %w", base, head, repo, err)
	}
	return wire.Diff, nil
}

// CommitTree returns the SHA of the tree of commit sha in repo (owner/repo).
func (c *Client) CommitTree(ctx context.Context, repo, sha string) (string, error) {
	var wire treeWire
	if err := c.call(ctx, http.MethodGet, repo, "/commits/"+url.PathEscape(sha)+"/tree", nil, &wire); err != nil {
		return "", fmt.Errorf("read tree of %s at %s: %w", repo, sha, err)
	}
	return wire.Tree, nil
}

// ReviewThreads returns every review thread of pull request number in repo (owner/repo).
func (c *Client) ReviewThreads(ctx context.Context, repo string, number int) ([]github.ReviewThread, error) {
	var threads []github.ReviewThread
	if err := c.call(ctx, http.MethodGet, repo, pullPath(number, "/review-threads"), nil, &threads); err != nil {
		return nil, fmt.Errorf("read review threads of PR #%d in %s: %w", number, repo, err)
	}
	return threads, nil
}

// ReviewThreadComments returns every comment of the review thread whose node id is threadID, in order.
func (c *Client) ReviewThreadComments(ctx context.Context, threadID string) ([]github.ReviewComment, error) {
	var comments []github.ReviewComment
	if err := c.send(ctx, http.MethodGet, threadPath(threadID, "/comments"), nil, &comments); err != nil {
		return nil, fmt.Errorf("read comments of review thread %s: %w", threadID, err)
	}
	return comments, nil
}

// Reviews returns every review of pull request number in repo (owner/repo), oldest first.
func (c *Client) Reviews(ctx context.Context, repo string, number int) ([]github.Review, error) {
	var reviews []github.Review
	if err := c.call(ctx, http.MethodGet, repo, pullPath(number, "/reviews"), nil, &reviews); err != nil {
		return nil, fmt.Errorf("read reviews of PR #%d in %s: %w", number, repo, err)
	}
	return reviews, nil
}

// PullRequestFiles returns every file pull request number in repo (owner/repo) changes.
func (c *Client) PullRequestFiles(ctx context.Context, repo string, number int) ([]github.PullRequestFile, error) {
	var files []github.PullRequestFile
	if err := c.call(ctx, http.MethodGet, repo, pullPath(number, "/files"), nil, &files); err != nil {
		return nil, fmt.Errorf("read files of PR #%d in %s: %w", number, repo, err)
	}
	return files, nil
}

// MergePullRequest squash-merges pull request number of repo (owner/repo) only if its head is still sha. GitHub's
// refusal is an answer, not an error; a lost answer is an *OutcomeUnknownError and the merge is not asked again.
func (c *Client) MergePullRequest(ctx context.Context, repo string, number int, sha string) (github.MergeAnswer,
	error,
) {
	var answer github.MergeAnswer
	if err := c.call(ctx, http.MethodPut, repo, pullPath(number, "/merge"), mergeWire{SHA: sha}, &answer); err != nil {
		return github.MergeAnswer{}, fmt.Errorf("merge PR #%d in %s: %w", number, repo, err)
	}
	return answer, nil
}

// UpdatePullRequestBranch asks GitHub to merge the base of pull request number of repo (owner/repo) into its branch,
// only if its head is still expectedHeadSHA. GitHub's refusal, and its 202, are answers; a lost answer is an
// *OutcomeUnknownError and the update is not asked again.
func (c *Client) UpdatePullRequestBranch(ctx context.Context, repo string, number int, expectedHeadSHA string,
) (github.UpdateAnswer, error) {
	var answer github.UpdateAnswer
	request := updateBranchWire{ExpectedHeadSHA: expectedHeadSHA}
	if err := c.call(ctx, http.MethodPut, repo, pullPath(number, "/update-branch"), request, &answer); err != nil {
		return github.UpdateAnswer{}, fmt.Errorf("update the branch of PR #%d in %s: %w", number, repo, err)
	}
	return answer, nil
}

// CreateComment posts body as a comment on issue or pull request number of repo (owner/repo); a lost answer is an
// *OutcomeUnknownError and the comment is not posted again.
func (c *Client) CreateComment(ctx context.Context, repo string, number int, body string) error {
	path := "/issues/" + strconv.Itoa(number) + "/comments"
	if err := c.call(ctx, http.MethodPost, repo, path, textWire{Body: body}, &doneWire{}); err != nil {
		return fmt.Errorf("comment on %s#%d: %w", repo, number, err)
	}
	return nil
}

// ReplyToReviewThread posts body as a reply inside the review thread whose node id is threadID; a lost answer is an
// *OutcomeUnknownError and the reply is not posted again.
func (c *Client) ReplyToReviewThread(ctx context.Context, threadID, body string) error {
	if err := c.send(ctx, http.MethodPost, threadPath(threadID, "/replies"), textWire{Body: body}, &doneWire{}); err != nil {
		return fmt.Errorf("reply to review thread %s: %w", threadID, err)
	}
	return nil
}

// ResolveReviewThread marks the review thread whose node id is threadID as resolved.
func (c *Client) ResolveReviewThread(ctx context.Context, threadID string) error {
	if err := c.send(ctx, http.MethodPost, threadPath(threadID, "/resolve"), doneWire{}, &doneWire{}); err != nil {
		return fmt.Errorf("resolve review thread %s: %w", threadID, err)
	}
	return nil
}

// CreateReview posts a review with event APPROVE, REQUEST_CHANGES or COMMENT, body and comments on pull request number
// of repo (owner/repo), given on commit commitID; a lost answer is an *OutcomeUnknownError and the review is not
// posted again.
func (c *Client) CreateReview(ctx context.Context, repo string, number int, commitID, event, body string,
	comments []github.ReviewLineComment,
) (github.CreatedReview, error) {
	request := createReviewWire{CommitID: commitID, Event: event, Body: body, Comments: comments}
	var created github.CreatedReview
	if err := c.call(ctx, http.MethodPost, repo, pullPath(number, "/reviews"), request, &created); err != nil {
		return github.CreatedReview{}, fmt.Errorf("review PR #%d in %s on %s: %w", number, repo, commitID, err)
	}
	return created, nil
}

func pullPath(number int, rest string) string { return "/pulls/" + strconv.Itoa(number) + rest }

func threadPath(threadID, rest string) string {
	return "/gateway/v1/review-threads/" + url.PathEscape(threadID) + rest
}

// call is send for the action at path under repo's root.
func (c *Client) call(ctx context.Context, method, repo, path string, body, into any) error {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return fmt.Errorf("repository %q is not owner/repo", repo)
	}
	return c.send(ctx, method, "/gateway/v1/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name)+path, body, into)
}

// send sends one method request for the action, with body as JSON when it is not nil, and decodes the answer into
// into. An error answer is the Go error it stands for; an answer lost after the request went out is an
// *OutcomeUnknownError.
func (c *Client) send(ctx context.Context, method, action string, body, into any) error {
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
	if d, ok := github.ExchangeTimeout(ctx); ok && d > 0 {
		req.Header.Set(exchangeTimeoutHeader, strconv.FormatInt(max(d.Milliseconds(), 1), 10))
	}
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
