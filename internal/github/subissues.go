package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// maxSubIssues is the most sub-issues ListSubIssues reads: one page.
const maxSubIssues = 100

// ErrTooManySubIssues is ListSubIssues' answer for an issue with more sub-issues than one page holds.
var ErrTooManySubIssues = errors.New("more than 100 sub-issues")

// ErrTooManyBlockers is ListBlockedBy's answer for an issue with more blockers than one page holds.
var ErrTooManyBlockers = errors.New("more than 100 blockers")

// CreatedIssue is an issue just created: its number in the repo and its id, which sub-issue and dependency calls take.
type CreatedIssue struct {
	Number int
	ID     int64
}

// SubIssue is a sub-issue of an issue as GitHub lists it.
type SubIssue struct {
	Number int
	ID     int64
	// Repo is the owner/repo the sub-issue lives in, which may differ from its parent's.
	Repo  string
	Title string
	Body  string
	State string
	// StateReason is why a closed sub-issue closed (completed, not_planned, …), "" when open.
	StateReason string
	Labels      []string
}

type subIssueWire struct {
	Number        int    `json:"number"`
	RepositoryURL string `json:"repository_url"`
	ID            int64  `json:"id"`
	Title         string `json:"title"`
	Body          string `json:"body"`
	State         string `json:"state"`
	StateReason   string `json:"state_reason"`
	Labels        []struct {
		Name string `json:"name"`
	} `json:"labels"`
}

func (c *Client) issueURL(repo string, number int) string {
	return c.base() + "/repos/" + repo + "/issues/" + strconv.Itoa(number)
}

// CreateIssue opens an issue in repo (owner/repo) with title and body.
func (c *Client) CreateIssue(ctx context.Context, repo, title, body string) (CreatedIssue, error) {
	in := struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}{Title: title, Body: body}
	var out struct {
		Number int   `json:"number"`
		ID     int64 `json:"id"`
	}
	if _, err := c.send(ctx, http.MethodPost, c.base()+"/repos/"+repo+"/issues", in, &out); err != nil {
		return CreatedIssue{}, fmt.Errorf("create issue %q in %s: %w", title, repo, err)
	}
	return CreatedIssue(out), nil
}

// AddBlockedBy marks issue number of repo (owner/repo) as blocked by the issue whose id is blockerID.
func (c *Client) AddBlockedBy(ctx context.Context, repo string, number int, blockerID int64) error {
	in := struct {
		IssueID int64 `json:"issue_id"`
	}{IssueID: blockerID}
	if _, err := c.send(ctx, http.MethodPost, c.issueURL(repo, number)+"/dependencies/blocked_by", in, nil); err != nil {
		return fmt.Errorf("mark %s#%d blocked by issue id %d: %w", repo, number, blockerID, err)
	}
	return nil
}

// AddSubIssue makes the issue whose id is childID a sub-issue of issue parent of repo (owner/repo).
func (c *Client) AddSubIssue(ctx context.Context, repo string, parent int, childID int64) error {
	in := struct {
		SubIssueID int64 `json:"sub_issue_id"`
	}{SubIssueID: childID}
	if _, err := c.send(ctx, http.MethodPost, c.issueURL(repo, parent)+"/sub_issues", in, nil); err != nil {
		return fmt.Errorf("add issue id %d as a sub-issue of %s#%d: %w", childID, repo, parent, err)
	}
	return nil
}

// ListSubIssues returns the sub-issues of issue parent of repo (owner/repo) in GitHub's order. An issue with more
// than 100 answers an error wrapping ErrTooManySubIssues rather than a cut list.
func (c *Client) ListSubIssues(ctx context.Context, repo string, parent int) ([]SubIssue, error) {
	var wire []subIssueWire
	link, err := c.get(ctx, c.issueURL(repo, parent)+"/sub_issues?per_page="+strconv.Itoa(maxSubIssues), &wire)
	if err != nil {
		return nil, fmt.Errorf("list sub-issues of %s#%d: %w", repo, parent, err)
	}
	if nextLink(link) != "" {
		return nil, fmt.Errorf("list sub-issues of %s#%d: %w", repo, parent, ErrTooManySubIssues)
	}
	return subIssues(wire, repo), nil
}

// ListBlockedBy returns the issues that issue number of repo (owner/repo) is marked blocked by, open and closed. More
// than 100 answers an error wrapping ErrTooManyBlockers rather than a cut list.
func (c *Client) ListBlockedBy(ctx context.Context, repo string, number int) ([]SubIssue, error) {
	var wire []subIssueWire
	url := c.issueURL(repo, number) + "/dependencies/blocked_by?per_page=" + strconv.Itoa(maxSubIssues)
	link, err := c.get(ctx, url, &wire)
	if err != nil {
		return nil, fmt.Errorf("list the blockers of %s#%d: %w", repo, number, err)
	}
	if nextLink(link) != "" {
		return nil, fmt.Errorf("list the blockers of %s#%d: %w", repo, number, ErrTooManyBlockers)
	}
	return subIssues(wire, repo), nil
}

// subIssues is wire as SubIssues, each in the repo of its repository_url or else in repo.
func subIssues(wire []subIssueWire, repo string) []SubIssue {
	subs := make([]SubIssue, 0, len(wire))
	for _, w := range wire {
		labels := make([]string, 0, len(w.Labels))
		for _, l := range w.Labels {
			labels = append(labels, l.Name)
		}
		subs = append(subs, SubIssue{
			Number: w.Number, ID: w.ID, Repo: repoOf(w.RepositoryURL, repo), Title: w.Title, Body: w.Body, State: w.State, StateReason: w.StateReason,
			Labels: labels,
		})
	}
	return subs
}

// repoOf is the owner/repo at the end of GitHub's repository_url, or fallback when there is none.
func repoOf(repositoryURL, fallback string) string {
	_, repo, ok := strings.Cut(repositoryURL, "/repos/")
	if !ok || repo == "" {
		return fallback
	}
	return repo
}

// CreateComment posts body as a comment on issue number of repo (owner/repo).
func (c *Client) CreateComment(ctx context.Context, repo string, number int, body string) error {
	in := struct {
		Body string `json:"body"`
	}{Body: body}
	if _, err := c.send(ctx, http.MethodPost, c.issueURL(repo, number)+"/comments", in, nil); err != nil {
		return fmt.Errorf("comment on %s#%d: %w", repo, number, err)
	}
	return nil
}

// CloseIssue closes issue number of repo (owner/repo) with GitHub's state_reason reason (completed, not_planned, …).
func (c *Client) CloseIssue(ctx context.Context, repo string, number int, reason string) error {
	in := struct {
		State       string `json:"state"`
		StateReason string `json:"state_reason"`
	}{State: "closed", StateReason: reason}
	if _, err := c.send(ctx, http.MethodPatch, c.issueURL(repo, number), in, nil); err != nil {
		return fmt.Errorf("close %s#%d as %s: %w", repo, number, reason, err)
	}
	return nil
}

// ReopenIssue reopens issue number of repo (owner/repo).
func (c *Client) ReopenIssue(ctx context.Context, repo string, number int) error {
	in := struct {
		State string `json:"state"`
	}{State: "open"}
	if _, err := c.send(ctx, http.MethodPatch, c.issueURL(repo, number), in, nil); err != nil {
		return fmt.Errorf("reopen %s#%d: %w", repo, number, err)
	}
	return nil
}
