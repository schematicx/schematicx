package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// DefaultBranch returns the name of repo's (owner/repo) default branch.
func (c *Client) DefaultBranch(ctx context.Context, repo string) (string, error) {
	var wire struct {
		DefaultBranch string `json:"default_branch"`
	}
	if _, err := c.get(ctx, c.base()+"/repos/"+repo, &wire); err != nil {
		return "", fmt.Errorf("read default branch of %s: %w", repo, err)
	}
	if wire.DefaultBranch == "" {
		return "", fmt.Errorf("read default branch of %s: GitHub answered none", repo)
	}
	return wire.DefaultBranch, nil
}

// FileAt returns the content of the file at path in repo (owner/repo) at ref, and false when ref has no such file.
func (c *Client) FileAt(ctx context.Context, repo, path, ref string) (string, bool, error) {
	escaped := make([]string, 0, strings.Count(path, "/")+1)
	for part := range strings.SplitSeq(path, "/") {
		escaped = append(escaped, url.PathEscape(part))
	}
	getURL := c.base() + "/repos/" + repo + "/contents/" + strings.Join(escaped, "/") + "?" +
		url.Values{"ref": {ref}}.Encode()
	content, err := c.getRaw(ctx, getURL, "application/vnd.github.raw+json")
	if status := (*StatusError)(nil); errors.As(err, &status) && status.Code == http.StatusNotFound {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read %s of %s at %s: %w", path, repo, ref, err)
	}
	return content, true, nil
}

// CommitTree returns the SHA of the tree of commit sha in repo (owner/repo).
func (c *Client) CommitTree(ctx context.Context, repo, sha string) (string, error) {
	var wire struct {
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	}
	if _, err := c.get(ctx, c.base()+"/repos/"+repo+"/git/commits/"+url.PathEscape(sha), &wire); err != nil {
		return "", fmt.Errorf("read tree of %s at %s: %w", repo, sha, err)
	}
	if wire.Tree.SHA == "" {
		return "", fmt.Errorf("read tree of %s at %s: GitHub answered none", repo, sha)
	}
	return wire.Tree.SHA, nil
}

// CommitParents returns the SHAs of the parents of commit sha in repo (owner/repo), first parent first.
func (c *Client) CommitParents(ctx context.Context, repo, sha string) ([]string, error) {
	var wire struct {
		Parents []struct {
			SHA string `json:"sha"`
		} `json:"parents"`
	}
	if _, err := c.get(ctx, c.base()+"/repos/"+repo+"/git/commits/"+url.PathEscape(sha), &wire); err != nil {
		return nil, fmt.Errorf("read parents of %s at %s: %w", repo, sha, err)
	}
	parents := make([]string, 0, len(wire.Parents))
	for _, p := range wire.Parents {
		parents = append(parents, p.SHA)
	}
	return parents, nil
}
