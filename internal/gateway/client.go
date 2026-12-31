package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gatewayjobs"
	"github.com/schematicx/schematicx/internal/github"
)

// Client calls a gateway's actions with the same methods as *github.Client, holding the key its Server made, by
// putting each call as a job on a board the Server takes jobs from.
type Client struct {
	jobs     http.RoundTripper
	key      string
	identity string
	// logins are the identities' logins, shared by every client made from the same one.
	logins *identityLogins
	// runID, when set, is the run c acts in the name of, sent in RunHeader.
	runID int64
	// regrant, when set, sends the run's grant again after the gateway answered that it holds none for the run.
	regrant func(context.Context) error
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

// FailedChecks returns the failed check runs and then the failed commit statuses of commit sha in repo (owner/repo),
// each with why it failed; GitHub's 403 on the list of runs is a *github.PermissionError naming Checks: read.
func (c *Client) FailedChecks(ctx context.Context, repo, sha string) (github.FailedCheckList, error) {
	var failures github.FailedCheckList
	err := c.call(ctx, http.MethodGet, repo, "/commits/"+url.PathEscape(sha)+"/failed-checks", nil, &failures)
	if err != nil {
		var status *github.StatusError
		if !errors.As(err, &status) || !strings.HasSuffix(status.Path, "/status") {
			err = github.NeedsPermission(err, github.PermissionChecks)
		}
		return github.FailedCheckList{}, fmt.Errorf("read failed checks of %s in %s: %w", sha, repo, err)
	}
	return failures, nil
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

// PullRequestComments returns every comment in the conversation of pull request number in repo (owner/repo), oldest
// first.
func (c *Client) PullRequestComments(ctx context.Context, repo string, number int) ([]github.IssueComment, error) {
	var comments []github.IssueComment
	if err := c.call(ctx, http.MethodGet, repo, pullPath(number, "/conversation"), nil, &comments); err != nil {
		return nil, fmt.Errorf("read conversation comments of PR #%d in %s: %w", number, repo, err)
	}
	return comments, nil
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
	if err := c.call(ctx, http.MethodPost, repo, issuePath(number, "/comments"), textWire{Body: body}, &doneWire{}); err != nil {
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

// ListOpenIssues returns every open issue and pull request in repo (owner/repo) carrying label.
func (c *Client) ListOpenIssues(ctx context.Context, repo, label string) ([]github.Issue, error) {
	var issues []github.Issue
	path := "/open-issues?" + url.Values{"label": {label}}.Encode()
	if err := c.call(ctx, http.MethodGet, repo, path, nil, &issues); err != nil {
		return nil, fmt.Errorf("list open issues of %s labelled %s: %w", repo, label, err)
	}
	return issues, nil
}

// ListIssues returns up to limit issues of repo (owner/repo) in state (open, closed or all; "" means open), newest
// first, carrying label when it is not "", leaving pull requests out.
func (c *Client) ListIssues(ctx context.Context, repo, state, label string, limit int) ([]github.Issue, error) {
	var issues []github.Issue
	path := "/issues?" + url.Values{"state": {state}, "label": {label}, "limit": {strconv.Itoa(limit)}}.Encode()
	if err := c.call(ctx, http.MethodGet, repo, path, nil, &issues); err != nil {
		return nil, fmt.Errorf("list %s issues of %s: %w", state, repo, err)
	}
	return issues, nil
}

// NewestEntries returns page (from 1) of the issues and pull requests of repo (owner/repo), open and closed, 100 to a
// page, newest first.
func (c *Client) NewestEntries(ctx context.Context, repo string, page int) (github.EntryPage, error) {
	var entries github.EntryPage
	path := "/newest-entries?" + url.Values{"page": {strconv.Itoa(page)}}.Encode()
	if err := c.call(ctx, http.MethodGet, repo, path, nil, &entries); err != nil {
		return github.EntryPage{}, fmt.Errorf("list page %d of the newest issues of %s: %w", page, repo, err)
	}
	return entries, nil
}

// Issue returns issue number of repo (owner/repo) as GitHub has it now.
func (c *Client) Issue(ctx context.Context, repo string, number int) (github.Issue, error) {
	var issue github.Issue
	if err := c.call(ctx, http.MethodGet, repo, issuePath(number, ""), nil, &issue); err != nil {
		return github.Issue{}, fmt.Errorf("read issue %s#%d: %w", repo, number, err)
	}
	return issue, nil
}

// LabelAdders returns, per label name, the login that last added it to issue number in repo (owner/repo).
func (c *Client) LabelAdders(ctx context.Context, repo string, number int) (map[string]string, error) {
	var adders map[string]string
	if err := c.call(ctx, http.MethodGet, repo, issuePath(number, "/label-adders"), nil, &adders); err != nil {
		return nil, fmt.Errorf("read who labelled %s#%d: %w", repo, number, err)
	}
	return adders, nil
}

// AddLabels adds labels to issue number of repo (owner/repo), keeping the labels it already carries; a lost answer
// is an *OutcomeUnknownError and the labels are not added again.
func (c *Client) AddLabels(ctx context.Context, repo string, number int, labels ...string) error {
	if err := c.call(ctx, http.MethodPost, repo, issuePath(number, "/labels"), labelsWire{Labels: labels},
		&doneWire{}); err != nil {
		return fmt.Errorf("add labels %q to %s#%d: %w", labels, repo, number, err)
	}
	return nil
}

// RemoveLabel removes label from issue number of repo (owner/repo); an issue that does not carry it is not an error.
func (c *Client) RemoveLabel(ctx context.Context, repo string, number int, label string) error {
	path := issuePath(number, "/labels/"+url.PathEscape(label))
	if err := c.call(ctx, http.MethodDelete, repo, path, nil, &doneWire{}); err != nil {
		return fmt.Errorf("remove label %q from %s#%d: %w", label, repo, number, err)
	}
	return nil
}

// CreateIssue opens an issue in repo (owner/repo) with title and body; a lost answer is an *OutcomeUnknownError and
// the issue is not opened again.
func (c *Client) CreateIssue(ctx context.Context, repo, title, body string) (github.CreatedIssue, error) {
	var created github.CreatedIssue
	if err := c.call(ctx, http.MethodPost, repo, "/issues", createIssueWire{Title: title, Body: body},
		&created); err != nil {
		return github.CreatedIssue{}, fmt.Errorf("create issue %q in %s: %w", title, repo, err)
	}
	return created, nil
}

// AddSubIssue makes the issue whose id is childID a sub-issue of issue parent of repo (owner/repo); a lost answer is
// an *OutcomeUnknownError and the sub-issue is not added again.
func (c *Client) AddSubIssue(ctx context.Context, repo string, parent int, childID int64) error {
	if err := c.call(ctx, http.MethodPost, repo, issuePath(parent, "/sub-issues"), issueIDWire{ID: childID},
		&doneWire{}); err != nil {
		return fmt.Errorf("add issue id %d as a sub-issue of %s#%d: %w", childID, repo, parent, err)
	}
	return nil
}

// AddBlockedBy marks issue number of repo (owner/repo) as blocked by the issue whose id is blockerID; a lost answer
// is an *OutcomeUnknownError and the mark is not asked again.
func (c *Client) AddBlockedBy(ctx context.Context, repo string, number int, blockerID int64) error {
	if err := c.call(ctx, http.MethodPost, repo, issuePath(number, "/blocked-by"), issueIDWire{ID: blockerID},
		&doneWire{}); err != nil {
		return fmt.Errorf("mark %s#%d blocked by issue id %d: %w", repo, number, blockerID, err)
	}
	return nil
}

// ListSubIssues returns the sub-issues of issue parent of repo (owner/repo) in GitHub's order. More than 100 answer
// an error wrapping github.ErrTooManySubIssues.
func (c *Client) ListSubIssues(ctx context.Context, repo string, parent int) ([]github.SubIssue, error) {
	var subs []github.SubIssue
	if err := c.call(ctx, http.MethodGet, repo, issuePath(parent, "/sub-issues"), nil, &subs); err != nil {
		return nil, fmt.Errorf("list sub-issues of %s#%d: %w", repo, parent, err)
	}
	return subs, nil
}

// ListBlockedBy returns the issues that issue number of repo (owner/repo) is marked blocked by, open and closed. More
// than 100 answer an error wrapping github.ErrTooManyBlockers.
func (c *Client) ListBlockedBy(ctx context.Context, repo string, number int) ([]github.SubIssue, error) {
	var blockers []github.SubIssue
	if err := c.call(ctx, http.MethodGet, repo, issuePath(number, "/blocked-by"), nil, &blockers); err != nil {
		return nil, fmt.Errorf("list the blockers of %s#%d: %w", repo, number, err)
	}
	return blockers, nil
}

// CloseIssue closes issue number of repo (owner/repo) with GitHub's state_reason reason (completed, not_planned, …).
func (c *Client) CloseIssue(ctx context.Context, repo string, number int, reason string) error {
	if err := c.call(ctx, http.MethodPost, repo, issuePath(number, "/close"), closeIssueWire{Reason: reason},
		&doneWire{}); err != nil {
		return fmt.Errorf("close %s#%d as %s: %w", repo, number, reason, err)
	}
	return nil
}

// ReopenIssue reopens issue number of repo (owner/repo).
func (c *Client) ReopenIssue(ctx context.Context, repo string, number int) error {
	if err := c.call(ctx, http.MethodPost, repo, issuePath(number, "/reopen"), doneWire{}, &doneWire{}); err != nil {
		return fmt.Errorf("reopen %s#%d: %w", repo, number, err)
	}
	return nil
}

// GrantRun lets run grant.RunID fetch grant.Repo from the gateway's copies and hand commits in to it until EndRun or
// grant.Until, replacing an earlier grant of the run, and answers the run's Authorization for git that does so.
func (c *Client) GrantRun(ctx context.Context, grant factory.RunGrant) (string, error) {
	authorization, err := c.putGrant(ctx, grant, false)
	if err != nil {
		return "", fmt.Errorf("grant run %d: %w", grant.RunID, err)
	}
	return authorization, nil
}

// RenewRun grants run grant.RunID as GrantRun does when the gateway holds no grant of it and knows of no end of it; it
// keeps a grant the gateway holds, and is refused for a run whose grant ended. It answers as GrantRun does.
func (c *Client) RenewRun(ctx context.Context, grant factory.RunGrant) (string, error) {
	authorization, err := c.putGrant(ctx, grant, true)
	if err != nil {
		return "", fmt.Errorf("renew run %d's grant: %w", grant.RunID, err)
	}
	return authorization, nil
}

func (c *Client) putGrant(ctx context.Context, grant factory.RunGrant, renew bool) (string, error) {
	body := runGrantWire{
		Repo: grant.Repo, ReadRepos: grant.ReadRepos, Branch: grant.Branch, PR: grant.PR, Issue: grant.Issue, Tools: grant.Tools,
		Identity: grant.Identity, Until: grant.Until, Renew: renew,
	}
	order := gatewayjobs.GrantOf(grant.RunID)
	if renew {
		order = gatewayjobs.RenewOf(grant.RunID)
	}
	var wire grantedWire
	err := c.engine().sendOrdered(ctx, ordering{run: grant.RunID, header: order}, http.MethodPut,
		runGrantPath(grant.RunID), body, &wire)
	return wire.Authorization, err
}

// EndRun ends run runID's grant at the gateway, so its key fetches and hands in nothing more and nothing more is done
// in its name.
func (c *Client) EndRun(ctx context.Context, runID int64) error {
	err := c.engine().sendOrdered(ctx, ordering{run: runID, header: gatewayjobs.EndOf(runID)}, http.MethodDelete,
		runGrantPath(runID), nil, &doneWire{})
	if err != nil {
		return fmt.Errorf("end run %d's grant: %w", runID, err)
	}
	return nil
}

// EndAllRuns ends every run's grant the gateway holds but those of the runs keep, as EndRun does for each.
func (c *Client) EndAllRuns(ctx context.Context, keep []int64) error {
	err := c.engine().sendOrdered(ctx, ordering{header: gatewayjobs.EndOfAll}, http.MethodDelete,
		"/gateway/v1/runs/grants", endAllWire{Keep: keep}, &doneWire{})
	if err != nil {
		return fmt.Errorf("end every run's grant: %w", err)
	}
	return nil
}

// GrantRead lets a key fetch repo from the gateway's copies, and nothing else, until EndRead with the answered id or
// until lifetime has passed on the gateway's clock, and answers the id and the Authorization for git of the key. The
// gateway holds the grant in memory only.
func (c *Client) GrantRead(ctx context.Context, repo string, lifetime time.Duration,
) (id, authorization string, err error) {
	var wire readGrantedWire
	if err := c.engine().send(ctx, http.MethodPut, "/gateway/v1/reads", readGrantWire{Repo: repo, Lifetime: lifetime},
		&wire); err != nil {
		return "", "", fmt.Errorf("grant a read of %s: %w", repo, err)
	}
	return wire.ID, wire.Authorization, nil
}

// EndRead ends the read grant id at the gateway, so its key fetches nothing more; ending one the gateway does not hold
// is no error.
func (c *Client) EndRead(ctx context.Context, id string) error {
	if err := c.engine().send(ctx, http.MethodDelete, "/gateway/v1/reads/"+url.PathEscape(id), nil,
		&doneWire{}); err != nil {
		return fmt.Errorf("end a read grant: %w", err)
	}
	return nil
}

// Push pushes commit, which run runID handed in, from repo's copy to GitHub as ref's branch, never forced, as
// Copies.Push does, in the run's name. A branch not ref's own is a *factory.NotWorkItemBranchError, a commit the run did
// not hand in a *factory.NotRunCommitError, a rejected push a *factory.PushError, GitHub not reached a
// *factory.UnreachableError and a key with no access to repo a *factory.NoAccessError.
func (c *Client) Push(ctx context.Context, repo string, runID int64, ref, branch, commit string) error {
	body := pushWire{Repo: repo, Ref: ref, Branch: branch, Commit: commit}
	err := c.engine().sendOrdered(ctx, ordering{run: runID, header: gatewayjobs.InRun(runID)}, http.MethodPost,
		runPath(runID, "/push"), body, &doneWire{})
	if err != nil {
		return fmt.Errorf("push %s of run %d to %s: %w", commit, runID, branch, err)
	}
	return nil
}

// OriginDefaultBranch is the name of the branch repo's (owner/repo) HEAD on GitHub points at, read through the
// gateway's copy.
func (c *Client) OriginDefaultBranch(ctx context.Context, repo string) (string, error) {
	var wire defaultBranchWire
	if err := c.engine().call(ctx, http.MethodGet, repo, "/origin-head", nil, &wire); err != nil {
		return "", fmt.Errorf("read origin's default branch of %s: %w", repo, err)
	}
	return wire.DefaultBranch, nil
}

// AllowsTool is nil when run runID's live grant names the tool of the MCP server, as <server>/<tool> or <server>/*,
// and otherwise the gateway's refusal, a *NotGrantedError naming the run, server and tool.
func (c *Client) AllowsTool(ctx context.Context, runID int64, server, tool string) error {
	query := url.Values{"server": {server}, "tool": {tool}}
	return c.engine().sendOrdered(ctx, ordering{run: runID, header: gatewayjobs.InRun(runID)}, http.MethodGet,
		runPath(runID, "/tool?"+query.Encode()), nil, &doneWire{})
}

// engine is c acting in no run's name, for the calls the gateway takes from the engine alone.
func (c *Client) engine() *Client {
	if c.runID == 0 {
		return c
	}
	own := *c
	own.runID = 0
	return &own
}

func runPath(runID int64, rest string) string {
	return "/gateway/v1/runs/" + strconv.FormatInt(runID, 10) + rest
}

func runGrantPath(runID int64) string { return runPath(runID, "/grant") }

func issuePath(number int, rest string) string { return "/issues/" + strconv.Itoa(number) + rest }

func pullPath(number int, rest string) string { return "/pulls/" + strconv.Itoa(number) + rest }

func threadPath(threadID, rest string) string {
	return "/gateway/v1/review-threads/" + url.PathEscape(threadID) + rest
}

// jobsURL is the root of a job's request; a board of gateway jobs keeps only its path.
const jobsURL = "http://gateway.jobs"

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
//
// A run's client with a regrant whose call the gateway answers with a *factory.UnknownRunError, which it does before
// anything reaches GitHub, grants the run again with it and sends the call once more; when regrant fails, the answer is
// the first one.
func (c *Client) send(ctx context.Context, method, action string, body, into any) error {
	var o ordering
	if c.runID != 0 {
		o = ordering{run: c.runID, header: gatewayjobs.InRun(c.runID)}
	}
	return c.sendOrdered(ctx, o, method, action, body, into)
}

// ordering is what a request tells a board of gateway jobs of the run it is about, in gatewayjobs.OrderHeader; its
// zero value is a call of the engine's own.
type ordering struct {
	run    int64
	header string
}

// sendOrdered is send with o's ordering.
func (c *Client) sendOrdered(ctx context.Context, o ordering, method, action string, body, into any) error {
	err := c.sendOnce(ctx, o, method, action, body, into)
	var unknown *factory.UnknownRunError
	if c.regrant == nil || !errors.As(err, &unknown) {
		return err
	}
	if c.regrant(ctx) != nil {
		return err
	}
	return c.sendOnce(ctx, o, method, action, body, into)
}

func (c *Client) sendOnce(ctx context.Context, o ordering, method, action string, body, into any) error {
	var reqBody io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode %s %s: %w", method, action, err)
		}
		reqBody = bytes.NewReader(encoded)
	}
	// A transport may have sent the whole request before it reports the write done, so any connection had counts.
	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	})
	req, err := http.NewRequestWithContext(ctx, method, jobsURL+action, reqBody)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	if c.runID != 0 {
		req.Header.Set(RunHeader, strconv.FormatInt(c.runID, 10))
	}
	if o.header != "" {
		req.Header.Set(gatewayjobs.OrderHeader, o.header)
	}
	req.Header.Set("Accept", "application/json")
	if c.identity != "" {
		req.Header.Set(identityHeader, c.identity)
		if login := c.logins.of(c.identity); login != "" {
			req.Header.Set(identityLoginHeader, login)
		}
	}
	if d, ok := github.ExchangeTimeout(ctx); ok && d > 0 {
		req.Header.Set(exchangeTimeoutHeader, strconv.FormatInt(max(d.Milliseconds(), 1), 10))
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.jobs == nil {
		return fmt.Errorf("%s %s: the client has no board of gateway jobs", method, action)
	}
	resp, err := c.jobs.RoundTrip(req)
	if errors.Is(err, gatewayjobs.ErrRunEnded) {
		return &NotGrantedError{Run: o.run, Method: method, Path: action, Missing: noLiveGrant}
	}
	if err != nil {
		if connected.Load() {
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
