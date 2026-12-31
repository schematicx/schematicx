package github

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/ticket"
)

// IssueTracker is GitHub's issues as a ticket.Tracker, a label being a start signal. An open issue is to do and a
// closed one done; GitHub has no state for in progress, which an open issue shows by its station label alone.
type IssueTracker struct {
	Client IssueClient
	// LookDelay is the wait between two looks for an issue whose creation's answer was lost; zero means DefaultLookDelay.
	LookDelay time.Duration
	// Login reads the login Client creates issues as, "" while it is unknown; only an issue by it counts as the one whose
	// creation's answer was lost, so without it none is found.
	Login func(ctx context.Context) string
}

// NewIssueTracker is the IssueTracker reading and changing issues with client.
func NewIssueTracker(client IssueClient) IssueTracker { return IssueTracker{Client: client} }

// WithLogin is tr that reads the login its client creates issues as with login.
func (tr IssueTracker) WithLogin(login func(ctx context.Context) string) IssueTracker {
	tr.Login = login
	return tr
}

// IssueClient is the calls on GitHub's issues that IssueTracker makes, as *Client answers them.
type IssueClient interface {
	ListOpenIssues(ctx context.Context, repo, label string) ([]Issue, error)
	ListIssues(ctx context.Context, repo, state, label string, limit int) ([]Issue, error)
	NewestEntries(ctx context.Context, repo string, page int) (EntryPage, error)
	Issue(ctx context.Context, repo string, number int) (Issue, error)
	LabelAdders(ctx context.Context, repo string, number int) (map[string]string, error)
	AddLabels(ctx context.Context, repo string, number int, labels ...string) error
	RemoveLabel(ctx context.Context, repo string, number int, label string) error
	CreateIssue(ctx context.Context, repo, title, body string) (CreatedIssue, error)
	AddSubIssue(ctx context.Context, repo string, parent int, childID int64) error
	AddBlockedBy(ctx context.Context, repo string, number int, blockerID int64) error
	ListSubIssues(ctx context.Context, repo string, parent int) ([]SubIssue, error)
	ListBlockedBy(ctx context.Context, repo string, number int) ([]SubIssue, error)
	CreateComment(ctx context.Context, repo string, number int, body string) error
	CloseIssue(ctx context.Context, repo string, number int, reason string) error
	ReopenIssue(ctx context.Context, repo string, number int) error
}

var _ IssueClient = (*Client)(nil)

// Started returns repo's open issues carrying the label signal, leaving pull requests out.
func (tr IssueTracker) Started(ctx context.Context, repo, signal string) ([]factory.Ticket, error) {
	issues, err := tr.Client.ListOpenIssues(ctx, repo, signal)
	if err != nil {
		return nil, err
	}
	var started []factory.Ticket
	for _, issue := range issues {
		if !issue.PullRequest {
			started = append(started, issueTicket(repo, issue))
		}
	}
	return started, nil
}

// Read returns the issue with key (owner/repo#12) as GitHub has it now.
func (tr IssueTracker) Read(ctx context.Context, key string) (factory.Ticket, error) {
	repo, number, err := splitKey(key)
	if err != nil {
		return factory.Ticket{}, err
	}
	issue, err := tr.Client.Issue(ctx, repo, number)
	if err != nil {
		return factory.Ticket{}, err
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
	case factory.Done:
		reason := string(ticket.Completed)
		if change.Reason == ticket.NotPlanned {
			reason = string(ticket.NotPlanned)
		}
		errs = append(errs, tr.Client.CloseIssue(ctx, repo, number, reason))
	case factory.ToDo:
		errs = append(errs, tr.Client.ReopenIssue(ctx, repo, number))
	case factory.InProgress:
	default:
		errs = append(errs, fmt.Errorf("set %s to state %q: %w", key, change.State, ticket.ErrUnsupported))
	}
	return errors.Join(errs...)
}

// Newest returns the key of the issue or pull request with the highest number among the 100 newest of the repo of the
// issue with parentKey (owner/repo#12): GitHub numbers both in one series, so an issue created later has a higher one.
func (tr IssueTracker) Newest(ctx context.Context, parentKey string) (string, error) {
	repo, _, err := splitKey(parentKey)
	if err != nil {
		return "", err
	}
	page, err := tr.Client.NewestEntries(ctx, repo, 1)
	if err != nil {
		return "", err
	}
	newest := 0
	for _, entry := range page.Entries {
		newest = max(newest, entry.Number)
	}
	if newest == 0 {
		return "", nil
	}
	return TicketKey(repo, newest), nil
}

// CreateSubTask opens an issue with in's title and Markdown text in the repo of the issue with parentKey
// (owner/repo#12), marks it blocked by each of in.BlockedBy, which must be sub-issues of that issue, and adds it as
// its sub-issue. A blocker GitHub refuses answers the issue with a *ticket.BlockerError naming the first one; failing
// to add the sub-issue answers the issue with that error. An issue whose creation's answer was lost is
// found by in.Attempt; when GitHub does not show it, no ticket is answered, with an error wrapping ticket.ErrMayExist. One
// found closed is answered with an error wrapping ticket.ErrTicketClosed, neither marked nor linked.
func (tr IssueTracker) CreateSubTask(ctx context.Context, parentKey string, in ticket.NewSubTask) (factory.Ticket, error) {
	repo, parent, err := splitKey(parentKey)
	if err != nil {
		return factory.Ticket{}, err
	}
	blockerIDs, err := tr.subIssueIDs(ctx, repo, parent, in.BlockedBy)
	if err != nil {
		return factory.Ticket{}, err
	}
	created, err := tr.createIssue(ctx, repo, parentKey, in)
	if errors.Is(err, ticket.ErrTicketClosed) {
		return issueTicket(repo, Issue{
			ID: created.ID, Number: created.Number, Title: in.Title, Body: in.Text, State: "closed",
		}), err
	}
	if err != nil {
		return factory.Ticket{}, err
	}
	tk := *Ticket(repo, Issue{ID: created.ID, Number: created.Number, Title: in.Title, Body: in.Text}, factory.ToDo)
	var blockerErr error
	for i, id := range blockerIDs {
		if err := tr.Client.AddBlockedBy(ctx, repo, created.Number, id); err != nil && blockerErr == nil {
			blockerErr = &ticket.BlockerError{Blocker: in.BlockedBy[i], Err: err}
		}
	}
	if err := tr.Client.AddSubIssue(ctx, repo, parent, created.ID); err != nil {
		return tk, err
	}
	return tk, blockerErr
}

// subTaskMarker is the CommentMarker kind that ends the text of an issue created as a sub-task; its ref is the
// parent's key, then "/" and the attempt.
const subTaskMarker = "subtask"

// createIssue creates the issue in describes in repo as a sub-task of parentKey. With an attempt, an issue whose
// creation's answer was lost, now or in an earlier call, is found by the marker its text carries; one found closed is
// answered with an error wrapping ticket.ErrTicketClosed.
func (tr IssueTracker) createIssue(ctx context.Context, repo, parentKey string, in ticket.NewSubTask,
) (CreatedIssue, error) {
	if in.Attempt == "" {
		return tr.Client.CreateIssue(ctx, repo, in.Title, in.Text)
	}
	marker, err := CommentMarker(subTaskMarker, parentKey+"/"+in.Attempt)
	if err != nil {
		return CreatedIssue{}, err
	}
	after := 0
	if in.After != "" {
		if _, after, err = splitKey(in.After); err != nil {
			return CreatedIssue{}, err
		}
	}
	if in.MayExist {
		issue, found, err := tr.findCreated(ctx, repo, marker, after)
		if err != nil {
			return CreatedIssue{}, fmt.Errorf("%w: %w", ticket.ErrMayExist, err)
		}
		if found {
			return foundIssue(repo, issue)
		}
	}
	created, err := tr.Client.CreateIssue(ctx, repo, in.Title, strings.TrimRight(in.Text, " \t\r\n")+"\n\n"+marker)
	if err == nil || !outcomeUnknown(err) {
		return created, err
	}
	issue, found, lookErr := tr.findCreated(ctx, repo, marker, after)
	if found {
		return foundIssue(repo, issue)
	}
	return CreatedIssue{}, fmt.Errorf("%w: %w", ticket.ErrMayExist, errors.Join(err, lookErr))
}

// foundIssue is issue of repo as the created one, with an error wrapping ticket.ErrTicketClosed when it is closed.
func foundIssue(repo string, issue Issue) (CreatedIssue, error) {
	created := CreatedIssue{Number: issue.Number, ID: issue.ID}
	if issue.State == "closed" {
		return created, fmt.Errorf("%s: %w", TicketKey(repo, issue.Number), ticket.ErrTicketClosed)
	}
	return created, nil
}

// findCreated looks for the issue by tr's login whose text ends with marker among repo's issues numbered above after,
// open and closed, giving GitHub some seconds to show it. Not found without an error means a look read all of those.
// Anyone can copy the marker, so an issue by another login is passed by.
func (tr IssueTracker) findCreated(ctx context.Context, repo, marker string, after int) (Issue, bool, error) {
	var created Issue
	found, err := LookFor(ctx, tr.LookDelay, func(ctx context.Context) (bool, error) {
		login := ""
		if tr.Login != nil {
			login = tr.Login(ctx)
		}
		if login == "" {
			return false, errors.New("could not read the token's login from GitHub")
		}
		for number := 1; ; number++ {
			page, err := tr.Client.NewestEntries(ctx, repo, number)
			if err != nil {
				return false, err
			}
			reachedAfter := false
			for _, entry := range page.Entries {
				if !entry.PullRequest && lastLine(entry.Body) == marker && strings.EqualFold(entry.Author, login) {
					created = entry
					return true, nil
				}
				reachedAfter = reachedAfter || entry.Number <= after
			}
			if reachedAfter || !page.More {
				return false, nil
			}
		}
	})
	return created, found, err
}

// MarkedSubTaskOf reports whether body ends with the marker of an issue created as a sub-task of the issue with
// parentKey (owner/repo#12). Anyone can type the marker, so it says nothing about who wrote body.
func MarkedSubTaskOf(body, parentKey string) bool {
	line := lastLine(body)
	prefix := "<!-- schematicx kind=" + subTaskMarker + " ref=" + parentKey + "/"
	return markerLinePattern.MatchString(line) && len(line) > len(prefix) && strings.EqualFold(line[:len(prefix)], prefix)
}

// LinkSubTask adds the issue with key (owner/repo#20) as a sub-issue of the issue with parentKey (owner/repo#12), and
// marks it blocked by each of blockedBy, which must be sub-issues of that issue, it is not marked blocked by yet. A
// blocker that cannot be read or marked answers a *ticket.BlockerError naming the first one. A closed issue is not added
// and answers an error wrapping ticket.ErrTicketClosed.
func (tr IssueTracker) LinkSubTask(ctx context.Context, parentKey, key string, blockedBy []string) error {
	repo, parent, err := splitKey(parentKey)
	if err != nil {
		return err
	}
	childRepo, number, err := splitKey(key)
	if err != nil {
		return err
	}
	blockerIDs, err := tr.subIssueIDs(ctx, repo, parent, blockedBy)
	if err != nil {
		return err
	}
	child, err := tr.Client.Issue(ctx, childRepo, number)
	if err != nil {
		return err
	}
	if child.State == "closed" {
		return fmt.Errorf("link %s as a sub-issue of %s: %w", key, parentKey, ticket.ErrTicketClosed)
	}
	if err := tr.Client.AddSubIssue(ctx, repo, parent, child.ID); err != nil {
		return err
	}
	if len(blockerIDs) == 0 {
		return nil
	}
	marked, err := tr.Client.ListBlockedBy(ctx, childRepo, number)
	if err != nil {
		return &ticket.BlockerError{Blocker: blockedBy[0], Err: err}
	}
	for i, id := range blockerIDs {
		if slices.ContainsFunc(marked, func(m SubIssue) bool { return m.ID == id }) {
			continue
		}
		if err := tr.Client.AddBlockedBy(ctx, childRepo, number, id); err != nil {
			return &ticket.BlockerError{Blocker: blockedBy[i], Err: err}
		}
	}
	return nil
}

// subIssueIDs is GitHub's id of each of keys, in order, each a sub-issue of issue parent of repo.
func (tr IssueTracker) subIssueIDs(ctx context.Context, repo string, parent int, keys []string) ([]int64, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	subs, err := tr.Client.ListSubIssues(ctx, repo, parent)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(keys))
	for _, key := range keys {
		i := slices.IndexFunc(subs, func(sub SubIssue) bool { return TicketKey(sub.Repo, sub.Number) == key })
		if i < 0 {
			return nil, fmt.Errorf("blocker %s is not a sub-issue of %s", key, TicketKey(repo, parent))
		}
		ids = append(ids, subs[i].ID)
	}
	return ids, nil
}

// SubTasks returns the sub-issues of the issue with parentKey (owner/repo#12) in GitHub's order, failing on more than
// 100.
func (tr IssueTracker) SubTasks(ctx context.Context, parentKey string) ([]factory.Ticket, error) {
	repo, parent, err := splitKey(parentKey)
	if err != nil {
		return nil, err
	}
	subs, err := tr.Client.ListSubIssues(ctx, repo, parent)
	if err != nil {
		return nil, err
	}
	return subIssueTickets(subs), nil
}

// Blockers returns the issues the issue with key (owner/repo#12) is marked blocked by, open and closed.
func (tr IssueTracker) Blockers(ctx context.Context, key string) ([]factory.Ticket, error) {
	repo, number, err := splitKey(key)
	if err != nil {
		return nil, err
	}
	blockers, err := tr.Client.ListBlockedBy(ctx, repo, number)
	if err != nil {
		return nil, err
	}
	return subIssueTickets(blockers), nil
}

// subIssueTickets is subs as tickets, each keyed in its own repo.
func subIssueTickets(subs []SubIssue) []factory.Ticket {
	tickets := make([]factory.Ticket, 0, len(subs))
	for _, sub := range subs {
		tickets = append(tickets, issueTicket(sub.Repo, Issue{
			ID: sub.ID, Number: sub.Number, Title: sub.Title, Body: sub.Body, State: sub.State, Labels: sub.Labels,
		}))
	}
	return tickets
}

// AddLabel adds label to the issue with key (owner/repo#12).
func (tr IssueTracker) AddLabel(ctx context.Context, key, label string) error {
	repo, number, err := splitKey(key)
	if err != nil {
		return err
	}
	return tr.Client.AddLabels(ctx, repo, number, label)
}

// List returns up to query.Limit issues of repo that query picks, newest first, leaving pull requests out. An issue
// is not done while it is open.
func (tr IssueTracker) List(ctx context.Context, repo string, query ticket.ListQuery) ([]factory.Ticket, error) {
	var state string
	switch query.States {
	case ticket.NotDone:
		state = "open"
	case ticket.DoneOnly:
		state = "closed"
	case ticket.AnyState:
		state = "all"
	default:
		return nil, fmt.Errorf("list issues of %s in states %q: %w", repo, query.States, ticket.ErrUnsupported)
	}
	issues, err := tr.Client.ListIssues(ctx, repo, state, query.Label, query.Limit)
	if err != nil {
		return nil, err
	}
	tickets := make([]factory.Ticket, 0, len(issues))
	for _, issue := range issues {
		tickets = append(tickets, issueTicket(repo, issue))
	}
	return tickets, nil
}

// Comment posts markdown, which GitHub shows as it is, as a comment on the issue with key (owner/repo#12).
func (tr IssueTracker) Comment(ctx context.Context, key, markdown string) error {
	repo, number, err := splitKey(key)
	if err != nil {
		return err
	}
	return tr.Client.CreateComment(ctx, repo, number, markdown)
}

func issueTicket(repo string, issue Issue) factory.Ticket {
	state := factory.ToDo
	if issue.State == "closed" {
		state = factory.Done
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
