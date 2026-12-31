package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// PullRequest is a pull request as GitHub's pulls API gives it.
type PullRequest struct {
	Number int
	// URL is the PR's page on GitHub.
	URL   string
	Title string
	// State is open or closed; a merged PR is closed with Merged set.
	State  string
	Merged bool
	// MergedAt is when the PR was merged, zero when it is not or GitHub's merged_at is not RFC 3339.
	MergedAt time.Time
	// HeadSHA is the commit the PR's branch points at.
	HeadSHA string
	// HeadRef is the name of the PR's branch.
	HeadRef string
	// BaseSHA is the commit of the base branch GitHub compares the PR's head with.
	BaseSHA string
	Draft   bool
	// Mergeable is nil while GitHub has not worked it out yet.
	Mergeable *bool
	// MergeableState is GitHub's mergeable_state: clean, blocked, behind, dirty, unstable, unknown and the like.
	MergeableState string
	// ChangedFiles is how many files the PR changes, which can exceed what PullRequestFiles lists (at most 3,000).
	ChangedFiles int
	// Additions and Deletions are the PR's added and deleted lines, nil when GitHub's answer leaves them out, as its
	// pulls list does.
	Additions *int
	Deletions *int
	// Author is who opened the PR; its login is "" for a deleted account.
	Author User
	// RequestedReviewers are the users asked for a review who have not given it since; requested teams are left out.
	RequestedReviewers []User
}

// User is a GitHub account as the REST API gives it: an app's login is "<app>[bot]" and its IsBot is true.
type User struct {
	Login     string
	AvatarURL string
	IsBot     bool
}

type userWire struct {
	Login     string `json:"login"`
	AvatarURL string `json:"avatar_url"`
	Type      string `json:"type"`
}

// user is w as a User, the zero User for a deleted account (nil).
func (w *userWire) user() User {
	if w == nil {
		return User{}
	}
	return User{Login: w.Login, AvatarURL: w.AvatarURL, IsBot: w.Type == "Bot"}
}

type pullWire struct {
	Number   int     `json:"number"`
	HTMLURL  string  `json:"html_url"`
	State    string  `json:"state"`
	MergedAt *string `json:"merged_at"`
	Head     struct {
		SHA string `json:"sha"`
		Ref string `json:"ref"`
	} `json:"head"`
	Base struct {
		SHA string `json:"sha"`
	} `json:"base"`
	Draft          bool       `json:"draft"`
	Mergeable      *bool      `json:"mergeable"`
	MergeableState string     `json:"mergeable_state"`
	ChangedFiles   int        `json:"changed_files"`
	Title          string     `json:"title"`
	Additions      *int       `json:"additions"`
	Deletions      *int       `json:"deletions"`
	User           *userWire  `json:"user"`
	Requested      []userWire `json:"requested_reviewers"`
}

func (w pullWire) pullRequest() PullRequest {
	return PullRequest{
		Number: w.Number, URL: w.HTMLURL, State: w.State, Merged: w.MergedAt != nil,
		HeadSHA: w.Head.SHA, HeadRef: w.Head.Ref, BaseSHA: w.Base.SHA, Draft: w.Draft, Mergeable: w.Mergeable,
		MergeableState: w.MergeableState, ChangedFiles: w.ChangedFiles, Title: w.Title, Additions: w.Additions,
		Deletions: w.Deletions, Author: w.User.user(), RequestedReviewers: requested(w.Requested),
		MergedAt: mergedAt(w.MergedAt),
	}
}

func mergedAt(at *string) time.Time {
	if at == nil {
		return time.Time{}
	}
	parsed, err := time.Parse(time.RFC3339, *at)
	if err != nil {
		return time.Time{}
	}
	return parsed.UTC()
}

func requested(wire []userWire) []User {
	if len(wire) == 0 {
		return nil
	}
	users := make([]User, 0, len(wire))
	for i := range wire {
		users = append(users, wire[i].user())
	}
	return users
}

// ErrNoSuchPullRequest is what PullRequest's error wraps when GitHub answers that the pull request does not exist.
var ErrNoSuchPullRequest = errors.New("no such pull request")

// FindPullRequest returns the first pull request of repo (owner/repo) from owner's branch in any state, or nil when
// the branch has none.
func (c *Client) FindPullRequest(ctx context.Context, repo, owner, branch string) (*PullRequest, error) {
	query := url.Values{"head": {owner + ":" + branch}, "state": {"all"}}
	var wire []pullWire
	if _, err := c.get(ctx, c.base()+"/repos/"+repo+"/pulls?"+query.Encode(), &wire); err != nil {
		return nil, fmt.Errorf("find PR of %s in %s: %w", branch, repo, err)
	}
	if len(wire) == 0 {
		return nil, nil
	}
	pr := wire[0].pullRequest()
	return &pr, nil
}

// ListOpenPullRequests returns every open pull request of repo (owner/repo), following GitHub's pages.
func (c *Client) ListOpenPullRequests(ctx context.Context, repo string) ([]PullRequest, error) {
	next := c.base() + "/repos/" + repo + "/pulls?" + url.Values{"state": {"open"}, "per_page": {"100"}}.Encode()
	var pulls []PullRequest
	for next != "" {
		var page []pullWire
		link, err := c.get(ctx, next, &page)
		if err != nil {
			return nil, fmt.Errorf("list open PRs of %s: %w", repo, err)
		}
		for _, w := range page {
			pulls = append(pulls, w.pullRequest())
		}
		next = nextLink(link)
	}
	return pulls, nil
}

// PullRequest returns pull request number of repo (owner/repo); a 404 is an error wrapping ErrNoSuchPullRequest.
func (c *Client) PullRequest(ctx context.Context, repo string, number int) (PullRequest, error) {
	var wire pullWire
	_, err := c.get(ctx, c.base()+"/repos/"+repo+"/pulls/"+strconv.Itoa(number), &wire)
	if status := (*StatusError)(nil); errors.As(err, &status) && status.Code == http.StatusNotFound {
		return PullRequest{}, fmt.Errorf("read PR #%d in %s: %w: %w", number, repo, ErrNoSuchPullRequest, err)
	}
	if err != nil {
		return PullRequest{}, fmt.Errorf("read PR #%d in %s: %w", number, repo, err)
	}
	return wire.pullRequest(), nil
}

// OpenPullRequest opens a pull request in repo (owner/repo) from the branch head into base and returns it.
func (c *Client) OpenPullRequest(ctx context.Context, repo, title, head, base, body string) (PullRequest, error) {
	request := struct {
		Title string `json:"title"`
		Head  string `json:"head"`
		Base  string `json:"base"`
		Body  string `json:"body"`
	}{Title: title, Head: head, Base: base, Body: body}
	var wire pullWire
	if _, err := c.send(ctx, http.MethodPost, c.base()+"/repos/"+repo+"/pulls", request, &wire); err != nil {
		return PullRequest{}, fmt.Errorf("open PR of %s into %s in %s: %w", head, base, repo, err)
	}
	return wire.pullRequest(), nil
}

// CompareDiff returns the diff of head against its merge base with base in repo (owner/repo), as GitHub renders a pull
// request's diff. Unlike the pull request's own diff, it cannot change while it is read when both are commit SHAs.
func (c *Client) CompareDiff(ctx context.Context, repo, base, head string) (string, error) {
	compareURL := c.base() + "/repos/" + repo + "/compare/" + url.PathEscape(base) + "..." + url.PathEscape(head)
	diff, err := c.getRaw(ctx, compareURL, "application/vnd.github.diff")
	if err != nil {
		return "", fmt.Errorf("read diff of %s...%s in %s: %w", base, head, repo, err)
	}
	return diff, nil
}

// ReviewThread is one review thread on a pull request: where it sits, whether it is resolved, and its comments.
// ID is GitHub's node id of the thread (PRRT_…), the same on every read.
type ReviewThread struct {
	ID   string
	Path string
	// Line is the line of the diff's new side the thread is on, 0 when GitHub gives none.
	Line     int
	Resolved bool
	// Comments are the thread's comments in order; of a thread of more than 101, its first and its last 100, with
	// the Skipped ones between them left out.
	Comments []ReviewComment
	Skipped  int
}

// ReviewComment is one comment of a review thread; Author is the login REST gives, so an app's is "<app>[bot]", and
// "" for a deleted account. ID is GitHub's node id. AuthorIsBot is true when GitHub types the author as a Bot rather
// than a User.
type ReviewComment struct {
	ID          string
	Author      string
	AuthorIsBot bool
	Body        string
}

const reviewThreadsQuery = `query($owner: String!, $name: String!, $number: Int!, $after: String) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $number) {
      reviewThreads(first: 100, after: $after) {
        pageInfo { hasNextPage endCursor }
        nodes {
          id path line isResolved
          firstComment: comments(first: 1) { nodes { id author { __typename login } body } }
          comments(last: 100) {
            totalCount pageInfo { hasPreviousPage } nodes { id author { __typename login } body }
          }
        }
      }
    }
  }
}`

type reviewCommentWire struct {
	ID     string `json:"id"`
	Author *struct {
		Typename string `json:"__typename"`
		Login    string `json:"login"`
	} `json:"author"`
	Body string `json:"body"`
}

func (cm reviewCommentWire) comment() ReviewComment {
	comment := ReviewComment{ID: cm.ID, Body: cm.Body}
	if cm.Author != nil {
		comment.Author = cm.Author.Login
		comment.AuthorIsBot = cm.Author.Typename == "Bot"
		// GraphQL names an app "<app>" where REST and viewer name it "<app>[bot]"; the REST form is the one compared.
		if comment.AuthorIsBot && !strings.HasSuffix(strings.ToLower(comment.Author), "[bot]") {
			comment.Author += "[bot]"
		}
	}
	return comment
}

type reviewThreadsWire struct {
	Data struct {
		Repository *struct {
			PullRequest *struct {
				ReviewThreads *struct {
					PageInfo struct {
						HasNextPage *bool  `json:"hasNextPage"`
						EndCursor   string `json:"endCursor"`
					} `json:"pageInfo"`
					Nodes []struct {
						ID           string `json:"id"`
						Path         string `json:"path"`
						Line         *int   `json:"line"`
						IsResolved   bool   `json:"isResolved"`
						FirstComment struct {
							Nodes []reviewCommentWire `json:"nodes"`
						} `json:"firstComment"`
						Comments struct {
							TotalCount int `json:"totalCount"`
							PageInfo   struct {
								HasPreviousPage bool `json:"hasPreviousPage"`
							} `json:"pageInfo"`
							Nodes []reviewCommentWire `json:"nodes"`
						} `json:"comments"`
					} `json:"nodes"`
				} `json:"reviewThreads"`
			} `json:"pullRequest"`
		} `json:"repository"`
	} `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

// ReviewThreads returns the review threads of pull request number in repo (owner/repo) through GitHub's GraphQL API,
// reading every page of them. A page that cannot be read, or answers GraphQL errors, fails the whole read rather than
// cutting the list.
func (c *Client) ReviewThreads(ctx context.Context, repo string, number int) ([]ReviewThread, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return nil, fmt.Errorf("read review threads of PR #%d: repo %q is not owner/repo", number, repo)
	}
	var out []ReviewThread
	var after *string
	for page := 1; ; page++ {
		threads, next, err := c.reviewThreadsPage(ctx, owner, name, number, after)
		if err != nil {
			return nil, fmt.Errorf("read review threads of PR #%d in %s, page %d: %w", number, repo, page, err)
		}
		out = append(out, threads...)
		if next == nil {
			if out == nil {
				out = []ReviewThread{}
			}
			return out, nil
		}
		after = next
	}
}

// reviewThreadsPage reads the page of review threads after the cursor after (nil for the first page) and returns its
// threads and the cursor of the next page, nil when it is the last.
func (c *Client) reviewThreadsPage(
	ctx context.Context, owner, name string, number int, after *string,
) ([]ReviewThread, *string, error) {
	request := map[string]any{
		"query":     reviewThreadsQuery,
		"variables": map[string]any{"owner": owner, "name": name, "number": number, "after": after},
	}
	var wire reviewThreadsWire
	if _, err := c.send(ctx, http.MethodPost, c.base()+"/graphql", request, &wire); err != nil {
		return nil, nil, err
	}
	if len(wire.Errors) > 0 {
		messages := make([]string, 0, len(wire.Errors))
		for _, e := range wire.Errors {
			messages = append(messages, e.Message)
		}
		return nil, nil, fmt.Errorf("GraphQL: %s", strings.Join(messages, "; "))
	}
	if wire.Data.Repository == nil || wire.Data.Repository.PullRequest == nil {
		return nil, nil, errNoPullRequest
	}
	threads := wire.Data.Repository.PullRequest.ReviewThreads
	if threads == nil {
		return nil, nil, errors.New("GitHub answered no review threads for the pull request")
	}
	if threads.Nodes == nil {
		return nil, nil, errors.New("GitHub answered review threads with no nodes")
	}
	if threads.PageInfo.HasNextPage == nil {
		return nil, nil, errors.New("GitHub did not say whether more review threads follow")
	}
	out := make([]ReviewThread, 0, len(threads.Nodes))
	for _, n := range threads.Nodes {
		thread := ReviewThread{ID: n.ID, Path: n.Path, Resolved: n.IsResolved}
		if n.Line != nil {
			thread.Line = *n.Line
		}
		// A thread is read from its end, as its last comment tells whether it needs an answer, and from its start,
		// as its first tells who started it.
		if n.Comments.PageInfo.HasPreviousPage && len(n.FirstComment.Nodes) > 0 {
			thread.Comments = append(thread.Comments, n.FirstComment.Nodes[0].comment())
			thread.Skipped = n.Comments.TotalCount - len(n.Comments.Nodes) - 1
		}
		for _, cm := range n.Comments.Nodes {
			thread.Comments = append(thread.Comments, cm.comment())
		}
		out = append(out, thread)
	}
	if !*threads.PageInfo.HasNextPage {
		return out, nil, nil
	}
	if threads.PageInfo.EndCursor == "" {
		return nil, nil, errors.New("GitHub says more review threads follow but gives no cursor to them")
	}
	return out, &threads.PageInfo.EndCursor, nil
}

const reviewThreadCommentsQuery = `query($thread: ID!, $after: String) {
  node(id: $thread) {
    ... on PullRequestReviewThread {
      comments(first: 100, after: $after) {
        pageInfo { hasNextPage endCursor } nodes { id author { __typename login } body }
      }
    }
  }
}`

type reviewThreadCommentsWire struct {
	Data struct {
		Node *struct {
			Comments *struct {
				PageInfo struct {
					HasNextPage *bool  `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
				Nodes []reviewCommentWire `json:"nodes"`
			} `json:"comments"`
		} `json:"node"`
	} `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

// ReviewThreadComments returns every comment of the review thread whose node id is threadID, in order, reading every
// page of them. A page that cannot be read, or answers GraphQL errors, fails the whole read rather than cutting it.
func (c *Client) ReviewThreadComments(ctx context.Context, threadID string) ([]ReviewComment, error) {
	out := []ReviewComment{}
	var after *string
	for page := 1; ; page++ {
		comments, next, err := c.reviewThreadCommentsPage(ctx, threadID, after)
		if err != nil {
			return nil, fmt.Errorf("read comments of review thread %s, page %d: %w", threadID, page, err)
		}
		out = append(out, comments...)
		if next == nil {
			return out, nil
		}
		after = next
	}
}

func (c *Client) reviewThreadCommentsPage(
	ctx context.Context, threadID string, after *string,
) ([]ReviewComment, *string, error) {
	request := map[string]any{
		"query":     reviewThreadCommentsQuery,
		"variables": map[string]any{"thread": threadID, "after": after},
	}
	var wire reviewThreadCommentsWire
	if _, err := c.send(ctx, http.MethodPost, c.base()+"/graphql", request, &wire); err != nil {
		return nil, nil, err
	}
	if len(wire.Errors) > 0 {
		messages := make([]string, 0, len(wire.Errors))
		for _, e := range wire.Errors {
			messages = append(messages, e.Message)
		}
		return nil, nil, fmt.Errorf("GraphQL: %s", strings.Join(messages, "; "))
	}
	if wire.Data.Node == nil || wire.Data.Node.Comments == nil {
		return nil, nil, errors.New("GitHub answered no such review thread")
	}
	comments := wire.Data.Node.Comments
	if comments.Nodes == nil {
		return nil, nil, errors.New("GitHub answered the thread's comments with no nodes")
	}
	if comments.PageInfo.HasNextPage == nil {
		return nil, nil, errors.New("GitHub did not say whether more comments follow")
	}
	out := make([]ReviewComment, 0, len(comments.Nodes))
	for _, cm := range comments.Nodes {
		out = append(out, cm.comment())
	}
	if !*comments.PageInfo.HasNextPage {
		return out, nil, nil
	}
	if comments.PageInfo.EndCursor == "" {
		return nil, nil, errors.New("GitHub says more comments follow but gives no cursor to them")
	}
	return out, &comments.PageInfo.EndCursor, nil
}

const replyToReviewThreadMutation = `mutation($thread: ID!, $body: String!) {
  addPullRequestReviewThreadReply(input: {pullRequestReviewThreadId: $thread, body: $body}) { comment { id } }
}`

// ReplyToReviewThread posts body as a reply inside the review thread whose node id is threadID, through GitHub's
// GraphQL API; GraphQL errors are an error.
func (c *Client) ReplyToReviewThread(ctx context.Context, threadID, body string) error {
	err := c.mutate(ctx, replyToReviewThreadMutation, map[string]any{"thread": threadID, "body": body})
	if err != nil {
		return fmt.Errorf("reply to review thread %s: %w", threadID, err)
	}
	return nil
}

const resolveReviewThreadMutation = `mutation($thread: ID!) {
  resolveReviewThread(input: {threadId: $thread}) { thread { id isResolved } }
}`

// ResolveReviewThread marks the review thread whose node id is threadID as resolved, through GitHub's GraphQL API;
// GraphQL errors are an error.
func (c *Client) ResolveReviewThread(ctx context.Context, threadID string) error {
	if err := c.mutate(ctx, resolveReviewThreadMutation, map[string]any{"thread": threadID}); err != nil {
		return fmt.Errorf("resolve review thread %s: %w", threadID, err)
	}
	return nil
}

// mutate posts the GraphQL mutation with variables, failing on a transport error or on any GraphQL error.
func (c *Client) mutate(ctx context.Context, mutation string, variables map[string]any) error {
	request := map[string]any{"query": mutation, "variables": variables}
	var wire struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if _, err := c.send(ctx, http.MethodPost, c.base()+"/graphql", request, &wire); err != nil {
		return err
	}
	if len(wire.Errors) > 0 {
		messages := make([]string, 0, len(wire.Errors))
		for _, e := range wire.Errors {
			messages = append(messages, e.Message)
		}
		return fmt.Errorf("GraphQL: %s", strings.Join(messages, "; "))
	}
	return nil
}

var errNoPullRequest = errors.New("GitHub answered no such pull request")

// Review is one review of a pull request; Author is "" for a deleted account. AuthorAvatarURL and AuthorIsBot are the
// author's avatar and whether GitHub types the author as a Bot.
type Review struct {
	ID              int64
	Author          string
	AuthorAvatarURL string
	AuthorIsBot     bool
	Body            string
	URL             string
	// State is APPROVED, CHANGES_REQUESTED, COMMENTED, DISMISSED or PENDING.
	State string
	// CommitID is the commit the review was given on.
	CommitID    string
	SubmittedAt string
}

type reviewWire struct {
	User        *userWire `json:"user"`
	ID          int64     `json:"id"`
	Body        string    `json:"body"`
	HTMLURL     string    `json:"html_url"`
	State       string    `json:"state"`
	CommitID    string    `json:"commit_id"`
	SubmittedAt string    `json:"submitted_at"`
}

// Reviews returns every review of pull request number in repo (owner/repo), oldest first, following GitHub's pages.
func (c *Client) Reviews(ctx context.Context, repo string, number int) ([]Review, error) {
	next := c.base() + "/repos/" + repo + "/pulls/" + strconv.Itoa(number) + "/reviews?per_page=100"
	var reviews []Review
	for next != "" {
		var page []reviewWire
		link, err := c.get(ctx, next, &page)
		if err != nil {
			return nil, fmt.Errorf("read reviews of PR #%d in %s: %w", number, repo, err)
		}
		for _, w := range page {
			review := Review{
				ID: w.ID, Body: w.Body, URL: w.HTMLURL, State: w.State, CommitID: w.CommitID, SubmittedAt: w.SubmittedAt,
			}
			author := w.User.user()
			review.Author, review.AuthorAvatarURL, review.AuthorIsBot = author.Login, author.AvatarURL, author.IsBot
			reviews = append(reviews, review)
		}
		next = nextLink(link)
	}
	return reviews, nil
}

// IssueComment is one comment in a pull request's conversation; Author is "" for a deleted account and AuthorIsBot
// whether GitHub types the author as a Bot.
type IssueComment struct {
	ID          int64
	Author      string
	AuthorIsBot bool
	Body        string
	URL         string
	CreatedAt   string
}

type issueCommentWire struct {
	User      *userWire `json:"user"`
	ID        int64     `json:"id"`
	Body      string    `json:"body"`
	HTMLURL   string    `json:"html_url"`
	CreatedAt string    `json:"created_at"`
}

// PullRequestComments returns every comment in the conversation of pull request number in repo (owner/repo), oldest
// first, following GitHub's pages; a page that cannot be read fails the whole call.
func (c *Client) PullRequestComments(ctx context.Context, repo string, number int) ([]IssueComment, error) {
	next := c.base() + "/repos/" + repo + "/issues/" + strconv.Itoa(number) + "/comments?per_page=100"
	var comments []IssueComment
	for next != "" {
		var page []issueCommentWire
		link, err := c.get(ctx, next, &page)
		if err != nil {
			return nil, fmt.Errorf("read conversation comments of PR #%d in %s: %w", number, repo, err)
		}
		for _, w := range page {
			author := w.User.user()
			comments = append(comments, IssueComment{
				ID: w.ID, Author: author.Login, AuthorIsBot: author.IsBot, Body: w.Body, URL: w.HTMLURL,
				CreatedAt: w.CreatedAt,
			})
		}
		next = nextLink(link)
	}
	return comments, nil
}

// ReviewLineComment is one comment of a review being posted, on line Line of the diff's new side of the file Path.
type ReviewLineComment struct {
	Path string
	Line int
	Body string
}

// CreatedReview is a review GitHub took: its id and the URL of its page.
type CreatedReview struct {
	ID  int64
	URL string
}

type reviewLineCommentWire struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Side string `json:"side"`
	Body string `json:"body"`
}

// CreateReview posts a review with event APPROVE, REQUEST_CHANGES or COMMENT, body and comments on pull request number
// of repo (owner/repo), given on commit commitID, and returns GitHub's id and URL of it.
func (c *Client) CreateReview(ctx context.Context, repo string, number int, commitID, event, body string,
	comments []ReviewLineComment,
) (CreatedReview, error) {
	request := struct {
		CommitID string                  `json:"commit_id"`
		Event    string                  `json:"event"`
		Body     string                  `json:"body"`
		Comments []reviewLineCommentWire `json:"comments"`
	}{CommitID: commitID, Event: event, Body: body, Comments: []reviewLineCommentWire{}}
	for _, cm := range comments {
		request.Comments = append(request.Comments, reviewLineCommentWire{
			Path: cm.Path, Line: cm.Line, Side: "RIGHT", Body: cm.Body,
		})
	}
	var wire struct {
		ID      int64  `json:"id"`
		HTMLURL string `json:"html_url"`
	}
	_, err := c.send(ctx, http.MethodPost, c.base()+"/repos/"+repo+"/pulls/"+strconv.Itoa(number)+"/reviews", request,
		&wire)
	if err != nil {
		return CreatedReview{}, fmt.Errorf("review PR #%d in %s on %s: %w", number, repo, commitID, err)
	}
	return CreatedReview{ID: wire.ID, URL: wire.HTMLURL}, nil
}

// PullRequestFile is one file a pull request changes; PreviousFilename is the old name of a renamed file, else "".
type PullRequestFile struct {
	Filename         string
	PreviousFilename string
}

type pullFileWire struct {
	Filename         string `json:"filename"`
	PreviousFilename string `json:"previous_filename"`
}

// PullRequestFiles returns every file pull request number in repo (owner/repo) changes, following GitHub's pages.
func (c *Client) PullRequestFiles(ctx context.Context, repo string, number int) ([]PullRequestFile, error) {
	next := c.base() + "/repos/" + repo + "/pulls/" + strconv.Itoa(number) + "/files?per_page=100"
	var files []PullRequestFile
	for next != "" {
		var page []pullFileWire
		link, err := c.get(ctx, next, &page)
		if err != nil {
			return nil, fmt.Errorf("read files of PR #%d in %s: %w", number, repo, err)
		}
		for _, w := range page {
			files = append(files, PullRequestFile(w))
		}
		next = nextLink(link)
	}
	return files, nil
}

// MergeAnswer is how GitHub answered a merge: Merged, or the HTTP status and GitHub's message of its refusal.
type MergeAnswer struct {
	Merged  bool
	Status  int
	Message string
}

// MergePullRequest squash-merges pull request number of repo (owner/repo) only if its head is still sha. GitHub's
// refusal, such as 405 not mergeable or base branch modified and 409 head moved, is an answer, not an error; the
// error is a request that got no answer, or GitHub's rate limit as a *RateLimitError.
func (c *Client) MergePullRequest(ctx context.Context, repo string, number int, sha string) (MergeAnswer, error) {
	request := struct {
		MergeMethod string `json:"merge_method"`
		SHA         string `json:"sha"`
	}{MergeMethod: "squash", SHA: sha}
	var wire struct {
		Merged  bool   `json:"merged"`
		Message string `json:"message"`
	}
	_, err := c.send(ctx, http.MethodPut, c.base()+"/repos/"+repo+"/pulls/"+strconv.Itoa(number)+"/merge", request,
		&wire)
	if limited := (*RateLimitError)(nil); errors.As(err, &limited) {
		return MergeAnswer{}, fmt.Errorf("merge PR #%d in %s: %w", number, repo, err)
	}
	if status := (*StatusError)(nil); errors.As(err, &status) {
		return MergeAnswer{Status: status.Code, Message: refusalMessage(status)}, nil
	}
	if err != nil {
		return MergeAnswer{}, fmt.Errorf("merge PR #%d in %s: %w", number, repo, err)
	}
	return MergeAnswer{Merged: wire.Merged, Status: http.StatusOK, Message: wire.Message}, nil
}

// UpdateAnswer is how GitHub answered an update of a PR's branch: 202 Accepted when it took it on, else the HTTP status
// and GitHub's message of its refusal.
type UpdateAnswer struct {
	Status  int
	Message string
}

// UpdatePullRequestBranch asks GitHub to merge the base of pull request number of repo (owner/repo) into its head
// branch, only if its head is still expectedHeadSHA. GitHub does the update in the background after answering 202.
// GitHub's refusal, such as 422 for a head that moved, is an answer, not an error; the error is a request that got no
// answer, or GitHub's rate limit as a *RateLimitError.
func (c *Client) UpdatePullRequestBranch(ctx context.Context, repo string, number int, expectedHeadSHA string,
) (UpdateAnswer, error) {
	request := struct {
		ExpectedHeadSHA string `json:"expected_head_sha"`
	}{ExpectedHeadSHA: expectedHeadSHA}
	_, err := c.send(ctx, http.MethodPut,
		c.base()+"/repos/"+repo+"/pulls/"+strconv.Itoa(number)+"/update-branch", request, nil)
	if limited := (*RateLimitError)(nil); errors.As(err, &limited) {
		return UpdateAnswer{}, fmt.Errorf("update the branch of PR #%d in %s: %w", number, repo, err)
	}
	// send counts only 200, 201 and 204 as success, so GitHub's 202 arrives as a StatusError.
	if status := (*StatusError)(nil); errors.As(err, &status) {
		return UpdateAnswer{Status: status.Code, Message: refusalMessage(status)}, nil
	}
	if err != nil {
		return UpdateAnswer{}, fmt.Errorf("update the branch of PR #%d in %s: %w", number, repo, err)
	}
	return UpdateAnswer{Status: http.StatusOK}, nil
}
