package github

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/schematicx/schematicx/internal/ticket"
)

// IssueTracker is GitHub's issues as a ticket.Tracker, a label being a start signal. An open issue is to do and a
// closed one done; GitHub has no state for in progress, which an open issue shows by its station label alone.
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

// FactoryLabelPrefix starts the label that puts an issue in a factory, factory:<key>, and an issue's station label.
const FactoryLabelPrefix = "factory:"

// DoneLabel is the label of an issue whose work item has reached the end of its factory.
const DoneLabel = FactoryLabelPrefix + "done"

// StationLabel is the label that shows a work item at station on its issue: factory:<station>, or DoneLabel at end.
func StationLabel(station string) string {
	if station == ticket.EndStation {
		return DoneLabel
	}
	return FactoryLabelPrefix + station
}

// SetState sets the issue with key (owner/repo#12) to change: it adds the label of the station moved to, then removes
// the one moved from, removes the trigger label unless it is DoneLabel or the factory's label, which the issue keeps at
// end, and then closes the issue for done or reopens it for to do. Every call is tried; the error joins each failure.
func (tr IssueTracker) SetState(ctx context.Context, key string, change ticket.StateChange) error {
	repo, number, err := splitKey(key)
	if err != nil {
		return err
	}
	var errs []error
	if change.To != "" {
		added := StationLabel(change.To)
		errs = append(errs, tr.Client.AddLabels(ctx, repo, number, added))
		if removed := StationLabel(change.From); change.From != "" && removed != added {
			errs = append(errs, tr.Client.RemoveLabel(ctx, repo, number, removed))
		}
	}
	if t := change.Trigger; t != "" && t != DoneLabel && t != FactoryLabelPrefix+change.Factory {
		errs = append(errs, tr.Client.RemoveLabel(ctx, repo, number, t))
	}
	switch change.State {
	case ticket.Done:
		reason := string(ticket.Completed)
		if change.Reason == ticket.NotPlanned {
			reason = string(ticket.NotPlanned)
		}
		errs = append(errs, tr.Client.CloseIssue(ctx, repo, number, reason))
	case ticket.ToDo:
		errs = append(errs, tr.Client.ReopenIssue(ctx, repo, number))
	case ticket.InProgress:
	default:
		errs = append(errs, fmt.Errorf("set %s to state %q: %w", key, change.State, ticket.ErrUnsupported))
	}
	return errors.Join(errs...)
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
