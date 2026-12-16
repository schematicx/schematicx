package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

// PullRequest is a pull request as GitHub's pulls API gives it.
type PullRequest struct {
	Number int
	// URL is the PR's page on GitHub.
	URL string
	// State is open or closed; a merged PR is closed with Merged set.
	State  string
	Merged bool
}

type pullWire struct {
	Number   int     `json:"number"`
	HTMLURL  string  `json:"html_url"`
	State    string  `json:"state"`
	MergedAt *string `json:"merged_at"`
}

func (w pullWire) pullRequest() PullRequest {
	return PullRequest{Number: w.Number, URL: w.HTMLURL, State: w.State, Merged: w.MergedAt != nil}
}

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
