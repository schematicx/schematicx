package github

import (
	"context"
	"fmt"
)

// Check is one check on a commit: a check run, or a commit status by its context. It is neither pending nor failed
// once it passed, was skipped or is neutral.
type Check struct {
	Name    string
	Pending bool
	Failed  bool
}

type checkRunsWire struct {
	CheckRuns []struct {
		Name       string `json:"name"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
	} `json:"check_runs"`
}

type combinedStatusWire struct {
	Statuses []struct {
		Context string `json:"context"`
		State   string `json:"state"`
	} `json:"statuses"`
}

var failedConclusions = map[string]bool{
	"failure": true, "cancelled": true, "timed_out": true, "action_required": true, "startup_failure": true,
}

// Checks returns the check runs and then the commit statuses of commit sha in repo (owner/repo), following GitHub's
// pages. A check run not yet completed is pending, so queued, in_progress, pending, waiting and requested all are.
func (c *Client) Checks(ctx context.Context, repo, sha string) ([]Check, error) {
	var checks []Check
	next := c.base() + "/repos/" + repo + "/commits/" + sha + "/check-runs?per_page=100"
	for next != "" {
		var page checkRunsWire
		link, err := c.get(ctx, next, &page)
		if err != nil {
			return nil, fmt.Errorf("read check runs of %s in %s: %w", sha, repo, err)
		}
		for _, run := range page.CheckRuns {
			checks = append(checks, Check{
				Name: run.Name, Pending: run.Status != "completed", Failed: failedConclusions[run.Conclusion],
			})
		}
		next = nextLink(link)
	}
	next = c.base() + "/repos/" + repo + "/commits/" + sha + "/status?per_page=100"
	for next != "" {
		var page combinedStatusWire
		link, err := c.get(ctx, next, &page)
		if err != nil {
			return nil, fmt.Errorf("read commit statuses of %s in %s: %w", sha, repo, err)
		}
		for _, status := range page.Statuses {
			checks = append(checks, Check{
				Name: status.Context, Pending: status.State == "pending",
				Failed: status.State == "failure" || status.State == "error",
			})
		}
		next = nextLink(link)
	}
	return checks, nil
}
