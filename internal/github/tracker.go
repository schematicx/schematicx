package github

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/schematicx/schematicx/internal/ticket"
)

// IssueTracker is GitHub's issues as a ticket.Tracker, a label being a start signal. An open issue is to do and a
// closed one done; GitHub has no state for in progress.
type IssueTracker struct {
	Client *Client
}

// Started returns repo's open issues carrying the label signal, leaving pull requests out.
func (tr IssueTracker) Started(ctx context.Context, repo, signal string) ([]ticket.Ticket, error) {
	issues, err := tr.Client.ListOpenIssues(ctx, repo, signal)
	if err != nil {
		return nil, err
	}
	var started []ticket.Ticket
	for _, issue := range issues {
		if !issue.PullRequest {
			started = append(started, issueTicket(repo, issue))
		}
	}
	return started, nil
}

// Read returns the issue with key (owner/repo#12) as GitHub has it now.
func (tr IssueTracker) Read(ctx context.Context, key string) (ticket.Ticket, error) {
	repo, number, err := splitKey(key)
	if err != nil {
		return ticket.Ticket{}, err
	}
	issue, err := tr.Client.Issue(ctx, repo, number)
	if err != nil {
		return ticket.Ticket{}, err
	}
	return issueTicket(repo, issue), nil
}

// StartedBy returns, per label of the issue with key (owner/repo#12), the login that last added it.
func (tr IssueTracker) StartedBy(ctx context.Context, key string) (map[string]string, error) {
	repo, number, err := splitKey(key)
	if err != nil {
		return nil, err
	}
	return tr.Client.LabelAdders(ctx, repo, number)
}

func issueTicket(repo string, issue Issue) ticket.Ticket {
	state := ticket.ToDo
	if issue.State == "closed" {
		state = ticket.Done
	}
	t := *Ticket(repo, issue, state)
	t.Labels = issue.Labels
	return t
}

func splitKey(key string) (repo string, number int, err error) {
	repo, n, ok := strings.Cut(key, "#")
	if ok {
		number, err = strconv.Atoi(n)
	}
	if !ok || err != nil || number <= 0 || strings.Count(repo, "/") != 1 {
		return "", 0, fmt.Errorf("ticket key %q is not owner/repo#number", key)
	}
	return repo, number, nil
}
