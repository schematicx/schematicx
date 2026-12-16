package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// AddLabels adds labels to issue number of repo (owner/repo), keeping the labels it already carries.
func (c *Client) AddLabels(ctx context.Context, repo string, number int, labels ...string) error {
	path := c.base() + "/repos/" + repo + "/issues/" + strconv.Itoa(number) + "/labels"
	body := struct {
		Labels []string `json:"labels"`
	}{Labels: labels}
	if _, err := c.send(ctx, http.MethodPost, path, body, nil); err != nil {
		return fmt.Errorf("add labels %q to %s#%d: %w", labels, repo, number, err)
	}
	return nil
}

// RemoveLabel removes label from issue number of repo (owner/repo). An issue that does not carry it, which GitHub
// answers 404, is not an error.
func (c *Client) RemoveLabel(ctx context.Context, repo string, number int, label string) error {
	path := c.base() + "/repos/" + repo + "/issues/" + strconv.Itoa(number) + "/labels/" + url.PathEscape(label)
	_, err := c.send(ctx, http.MethodDelete, path, nil, nil)
	var status *StatusError
	if errors.As(err, &status) && status.Code == http.StatusNotFound {
		return nil
	}
	if err != nil {
		return fmt.Errorf("remove label %q from %s#%d: %w", label, repo, number, err)
	}
	return nil
}
