package jira

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/ticket"
)

// TrackerName is the Tracker of a Jira ticket.
const TrackerName = factory.JiraTracker

// API is the calls on Jira that Tracker makes, as *Client answers them.
type API interface {
	Search(ctx context.Context, jql string) ([]Issue, error)
	GetIssue(ctx context.Context, key string) (Issue, error)
	Changelog(ctx context.Context, key string) (Changelog, error)
	Transitions(ctx context.Context, key string) ([]Transition, error)
	Transition(ctx context.Context, key, id string) error
	AddComment(ctx context.Context, key string, body json.RawMessage) (string, error)
	Comments(ctx context.Context, key string, startAt int) (CommentPage, error)
	Myself(ctx context.Context) (string, error)
	IssueTypes(ctx context.Context, project string) ([]IssueType, error)
	CreateJiraIssue(ctx context.Context, in NewIssue) (Issue, error)
	AddBlockLink(ctx context.Context, blocker, blocked string) error
}

var _ API = (*Client)(nil)

// Tracker is a Jira site's issues as a ticket.Tracker: a label is a start signal and a project is what Started lists.
// Of the writes it moves an issue to the status its project names for a station, comments on it, and creates sub-tasks and marks them
// blocked by each other; AddLabel and List answer an error wrapping ticket.ErrUnsupported.
type Tracker struct {
	api  API
	site string
	// statuses is, per project key and station, the name of the status SetState moves a ticket to.
	statuses map[string]map[string]string
}

// NewTracker is the Tracker reading the issues of site (https://example.atlassian.net) through api. It moves no issue
// until WithStatuses names statuses.
func NewTracker(api API, site string) Tracker {
	return Tracker{api: api, site: strings.TrimSuffix(site, "/")}
}

// WithStatuses is tr moving, in SetState, an issue of each project key of statuses to the status named there for the
// station its work item arrives at, end for merged work.
func (tr Tracker) WithStatuses(statuses map[string]map[string]string) Tracker {
	tr.statuses = statuses
	return tr
}

var keyPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]*-[1-9][0-9]*$`)

// IsKey reports whether key is a Jira issue's key, such as ABC-12.
func IsKey(key string) bool { return keyPattern.MatchString(key) }

var projectPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// IsProjectKey reports whether key is a Jira project's key, such as ABC.
func IsProjectKey(key string) bool { return projectPattern.MatchString(key) }

// Started returns the issues of project that are not done and carry the label signal.
func (tr Tracker) Started(ctx context.Context, project, signal string) ([]factory.Ticket, error) {
	jql := fmt.Sprintf("project = %s AND statusCategory != Done AND labels = %s ORDER BY created ASC",
		quote(project), quote(signal))
	issues, err := tr.api.Search(ctx, jql)
	if err != nil {
		return nil, err
	}
	var started []factory.Ticket
	for _, issue := range issues {
		tk := tr.ticket(issue)
		if tk.State != factory.Done && slices.Contains(tk.Labels, signal) {
			started = append(started, tk)
		}
	}
	return started, nil
}

// quote is s as a JQL string, which a label holding a colon needs.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// Read returns the issue with key (ABC-12) as Jira has it now.
func (tr Tracker) Read(ctx context.Context, key string) (factory.Ticket, error) {
	if err := checkKey(key); err != nil {
		return factory.Ticket{}, err
	}
	issue, err := tr.api.GetIssue(ctx, key)
	if err != nil {
		return factory.Ticket{}, err
	}
	return tr.ticket(issue), nil
}

// StartedBy returns, per label the issue with key (ABC-12) has, the accountId of whoever last added it, or OwnAccount for
// the account of the access that read the changelog. The labels it was created with, which Jira logs no change for, were
// added by its creator. For an issue that by now has another key or is done it answers an error wrapping
// ticket.ErrMovedOn, since the search that listed it may be older than that.
func (tr Tracker) StartedBy(ctx context.Context, key string) (map[string]string, error) {
	if err := checkKey(key); err != nil {
		return nil, err
	}
	// Read before the changelog: a label added between the two then has its change, and is not taken for the creator's.
	issue, err := tr.api.GetIssue(ctx, key)
	if err != nil {
		return nil, err
	}
	if issue.Key != key {
		return nil, fmt.Errorf("%s is now %s: %w", key, issue.Key, ticket.ErrMovedOn)
	}
	if state(issue.Fields.Status.StatusCategory.Key) == factory.Done {
		return nil, fmt.Errorf("%s is done: %w", key, ticket.ErrMovedOn)
	}
	changelog, err := tr.api.Changelog(ctx, key)
	if err != nil {
		return nil, err
	}
	if changelog.Own == "" {
		return nil, fmt.Errorf("read who labelled %s: the account of the Jira access is unknown", key)
	}
	adders := lastAdders(issue, changelog.Histories)
	for label, account := range adders {
		if account == changelog.Own {
			adders[label] = OwnAccount
		}
	}
	return adders, nil
}

// lastAdders is, per label issue has after histories, the accountId of whoever last added it.
func lastAdders(issue Issue, histories []History) map[string]string {
	histories = slices.Clone(histories)
	slices.SortStableFunc(histories, func(a, b History) int {
		return parseTime(a.Created).Compare(parseTime(b.Created))
	})
	createdWith := issue.Fields.Labels
	type change struct {
		author        string
		before, after []string
	}
	var changes []change
	for _, h := range histories {
		for _, item := range h.Items {
			if item.Field == "labels" {
				changes = append(changes, change{
					h.Author.AccountID, strings.Fields(item.FromString), strings.Fields(item.ToString),
				})
			}
		}
	}
	if len(changes) > 0 {
		createdWith = changes[0].before
	}
	adders := map[string]string{}
	if issue.Fields.Creator != nil {
		for _, label := range createdWith {
			adders[label] = issue.Fields.Creator.AccountID
		}
	}
	for _, c := range changes {
		maps.DeleteFunc(adders, func(label, _ string) bool { return !slices.Contains(c.after, label) })
		for _, label := range c.after {
			if !slices.Contains(c.before, label) {
				adders[label] = c.author
			}
		}
	}
	return adders
}

// SetState moves the issue with key (ABC-12) to the status its project names, in WithStatuses, for the station
// change brings its work item to: change.To for an in-progress change, and ticket.EndStation for a done one made as
// ticket.Completed, a merge; at end in progress, and done otherwise, it is not moved. Without a status named nothing is
// written. An issue in Jira's done category, or already in the status, is left as it is. Otherwise it takes the move
// to that status that asks for no field; a move Jira refuses with a 400, as a workflow's validator may, is followed by
// the next such one. When none is offered or left, it answers a *ticket.NoFittingMoveError. A sub-task is moved by the
// category of change.State instead (setSubTaskState). Labels stay as people set them, so change.Trigger is not taken
// off.
func (tr Tracker) SetState(ctx context.Context, key string, change ticket.StateChange) error {
	if err := checkKey(key); err != nil {
		return err
	}
	issue, err := tr.api.GetIssue(ctx, key)
	if err != nil {
		return err
	}
	if isSubTask(issue) {
		return tr.setSubTaskState(ctx, key, change)
	}
	project := projectOf(key)
	wanted := tr.statuses[project][arrivedAt(change)]
	if wanted == "" {
		return nil
	}
	refused := map[string]bool{}
	var refusal error
	// Read again after a refusal: someone may have moved the issue meanwhile.
	for ; ; issue, err = tr.api.GetIssue(ctx, key) {
		if err != nil {
			return err
		}
		status := issue.Fields.Status
		if state(status.StatusCategory.Key) == factory.Done || strings.EqualFold(status.Name, wanted) {
			return nil
		}
		transitions, err := tr.api.Transitions(ctx, key)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(transitions, func(t Transition) bool {
			return strings.EqualFold(t.To.Name, wanted) && !t.NeedsField && !refused[t.ID]
		})
		if i < 0 {
			offered := make([]string, 0, len(transitions))
			for _, t := range transitions {
				offered = append(offered, t.To.Name)
			}
			return &ticket.NoFittingMoveError{Ticket: key, Wanted: wanted, Offered: offered, Refusals: refusal}
		}
		move := transitions[i]
		err = tr.api.Transition(ctx, key, move.ID)
		if answer := (*StatusError)(nil); !errors.As(err, &answer) || answer.Code != http.StatusBadRequest {
			return err
		}
		refused[move.ID] = true
		refusal = errors.Join(refusal, fmt.Errorf("move %s to %s: %w", key, move.To.Name, err))
	}
}

// arrivedAt is the station whose status change sets a ticket to, "" for none.
func arrivedAt(change ticket.StateChange) string {
	switch {
	case change.State == factory.InProgress && change.To != ticket.EndStation:
		return change.To
	case change.State == factory.Done && change.Reason == ticket.Completed:
		return ticket.EndStation
	}
	return ""
}

// setSubTaskState moves the sub-task with key by a transition its workflow offers to a status of change.State's
// category that asks for no field: the one to a status named Done or In Progress, so that merged work is not shown as
// Won't Do, or for Done with ticket.NotPlanned one named Won't Do, then Cancelled or Canceled; else the first, for other
// Done changes one not named so if there is any, and with change.NoCancelledStatus never one named so. A sub-task
// already in that category or one further along is left as it is. A move Jira refuses with a 400 is followed by the
// next fitting one; when none fits or is left, it answers an error wrapping ticket.ErrNoFittingMove.
func (tr Tracker) setSubTaskState(ctx context.Context, key string, change ticket.StateChange) error {
	wanted, ok := stateOrder[change.State]
	if !ok {
		return fmt.Errorf("set the state of %s in Jira: %q is no state", key, change.State)
	}
	category := categoryKeys[change.State]
	refused := map[string]bool{}
	var refusal error
	for {
		issue, err := tr.api.GetIssue(ctx, key)
		if err != nil {
			return err
		}
		status := issue.Fields.Status
		if stateOrder[state(status.StatusCategory.Key)] >= wanted {
			return nil
		}
		transitions, err := tr.api.Transitions(ctx, key)
		if err != nil {
			return err
		}
		fitting := slices.DeleteFunc(slices.Clone(transitions), func(t Transition) bool {
			return t.To.StatusCategory.Key != category || t.NeedsField || refused[t.ID] ||
				change.NoCancelledStatus && isCancelled(t.To)
		})
		if len(fitting) == 0 {
			return errors.Join(fmt.Errorf("move %s from %s to a status of category %s: %w", key, status.Name, category,
				ticket.ErrNoFittingMove), refusal)
		}
		move := preferredMove(fitting, change)
		err = tr.api.Transition(ctx, key, move.ID)
		if answer := (*StatusError)(nil); !errors.As(err, &answer) || answer.Code != http.StatusBadRequest {
			return err
		}
		refused[move.ID] = true
		refusal = errors.Join(refusal, fmt.Errorf("move %s to %s: %w", key, move.To.Name, err))
	}
}

// preferredMove is the first of fitting to a status named as change is usually named, else the first of fitting, which
// for a change not made as ticket.NotPlanned is one to a status not named for dropped work if there is any.
func preferredMove(fitting []Transition, change ticket.StateChange) Transition {
	for _, name := range usualNames(change) {
		if i := slices.IndexFunc(fitting, func(t Transition) bool { return strings.EqualFold(t.To.Name, name) }); i >= 0 {
			return fitting[i]
		}
	}
	if change.Reason != ticket.NotPlanned {
		if i := slices.IndexFunc(fitting, func(t Transition) bool { return !isCancelled(t.To) }); i >= 0 {
			return fitting[i]
		}
	}
	return fitting[0]
}

// cancelledNames is the names, most fitting first, Jira's own workflows give the status of dropped work.
var cancelledNames = []string{"Won't Do", "Cancelled", "Canceled"}

func isCancelled(status Status) bool {
	return slices.ContainsFunc(cancelledNames, func(name string) bool { return strings.EqualFold(status.Name, name) })
}

// usualNames is the names, most fitting first, Jira's own workflows give the status change sets a ticket to.
func usualNames(change ticket.StateChange) []string {
	switch {
	case change.State == factory.InProgress:
		return []string{"In Progress"}
	case change.State == factory.Done && change.Reason == ticket.NotPlanned:
		return cancelledNames
	case change.State == factory.Done:
		return []string{"Done"}
	}
	return nil
}

// stateOrder ranks the states in the order a ticket goes through them.
var stateOrder = map[factory.State]int{factory.ToDo: 0, factory.InProgress: 1, factory.Done: 2}

// categoryKeys is the key of the Jira status category of each state.
var categoryKeys = map[factory.State]string{factory.ToDo: "new", factory.InProgress: "indeterminate", factory.Done: "done"}

// Newest answers "": CreateSubTask looks for a lost sub-task only among the parent's own, which needs no bound.
func (tr Tracker) Newest(_ context.Context, parentKey string) (string, error) {
	return "", checkKey(parentKey)
}

// CreateSubTask creates an issue of its project's sub-task type with in's title and Markdown text as a sub-task of the
// issue with parentKey (ABC-12), without labels, and marks it blocked by each of in.BlockedBy, which must be sub-tasks
// of that issue. A project without a sub-task type, and a parent that is itself a sub-task, answer an error saying so,
// wrapping ticket.ErrNoSubTasks.
// A blocker Jira refuses answers the sub-task with a *ticket.BlockerError naming the first one. A sub-task whose
// creation's answer was lost is found among the parent's sub-tasks by in.Attempt; when Jira does not show it, no
// ticket is answered, with an error wrapping ticket.ErrMayExist. With in.MayExist it only looks, and never creates.
// One found done is answered with an error wrapping ticket.ErrTicketClosed, not marked blocked.
func (tr Tracker) CreateSubTask(ctx context.Context, parentKey string, in ticket.NewSubTask) (factory.Ticket, error) {
	if err := checkKey(parentKey); err != nil {
		return factory.Ticket{}, err
	}
	parent, err := tr.api.GetIssue(ctx, parentKey)
	if err != nil {
		return factory.Ticket{}, err
	}
	if isSubTask(parent) {
		return factory.Ticket{}, fmt.Errorf("%s is itself a sub-task, and Jira gives a sub-task no sub-tasks: %w", parentKey,
			ticket.ErrNoSubTasks)
	}
	project := projectOf(parentKey)
	if parent.Fields.Project != nil && parent.Fields.Project.Key != "" {
		project = parent.Fields.Project.Key
	}
	for _, blocker := range in.BlockedBy {
		if !slices.ContainsFunc(parent.Fields.Subtasks, func(sub LinkedIssue) bool { return sub.Key == blocker }) {
			return factory.Ticket{}, fmt.Errorf("blocker %s is not a sub-task of %s", blocker, parentKey)
		}
	}
	types, err := tr.api.IssueTypes(ctx, project)
	if err != nil {
		return factory.Ticket{}, err
	}
	i := slices.IndexFunc(types, func(t IssueType) bool { return t.Subtask })
	if i < 0 {
		return factory.Ticket{}, fmt.Errorf("the Jira project %s has no sub-task issue type, so %s cannot get sub-tasks: %w",
			project, parentKey, ticket.ErrNoSubTasks)
	}
	created, found, err := tr.createIssue(ctx, parentKey, NewIssue{
		Project: project, IssueType: types[i].ID, Parent: parentKey, Summary: in.Title,
	}, in)
	if err != nil {
		return factory.Ticket{}, err
	}
	tk := tr.ticket(Issue{ID: created.ID, Key: created.Key, Fields: Fields{Summary: in.Title}})
	tk.Text, tk.State = in.Text, factory.ToDo
	if found && state(created.Fields.Status.StatusCategory.Key) == factory.Done {
		tk.State = factory.Done
		return tk, fmt.Errorf("%s: %w", created.Key, ticket.ErrTicketClosed)
	}
	return tk, tr.addBlockers(ctx, created, in.BlockedBy)
}

// subTaskMarker is the kind of the marker line that ends the text of an issue created as a sub-task; its ref is the
// parent's key, then "/" and the attempt.
const subTaskMarker = "subtask"

var attemptPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]+$`)

// createIssue creates the issue in describes, with in's text, and answers it and whether it was found rather than
// created. With an attempt, an issue whose creation's answer was lost, now or in an earlier call, is found among the
// sub-tasks of parentKey by the marker its text ends with; one of an earlier call is not created again.
func (tr Tracker) createIssue(ctx context.Context, parentKey string, issue NewIssue, in ticket.NewSubTask,
) (Issue, bool, error) {
	if in.Attempt == "" {
		issue.Description = ADF(in.Text)
		created, err := tr.api.CreateJiraIssue(ctx, issue)
		return created, false, err
	}
	if !attemptPattern.MatchString(in.Attempt) {
		return Issue{}, false, fmt.Errorf("attempt %q: want only letters, digits and . _ : -", in.Attempt)
	}
	marker := "<!-- schematicx kind=" + subTaskMarker + " ref=" + parentKey + "/" + in.Attempt + " -->"
	if in.MayExist {
		found, ok, err := tr.findCreated(ctx, parentKey, marker)
		if err != nil {
			return Issue{}, false, fmt.Errorf("look for the sub-task an earlier call may have created: %w", err)
		}
		if ok {
			return found, true, nil
		}
		// Jira may still be carrying out the earlier create, so another one could make a second sub-task.
		return Issue{}, false, fmt.Errorf("%s shows no sub-task of the earlier call: %w", parentKey, ticket.ErrMayExist)
	}
	issue.Description = adfWithLastLine(strings.TrimRight(in.Text, " \t\r\n"), marker)
	created, err := tr.api.CreateJiraIssue(ctx, issue)
	if err == nil || refusedByJira(err) {
		return created, false, err
	}
	found, ok, lookErr := tr.findCreated(ctx, parentKey, marker)
	if ok {
		return found, true, nil
	}
	return Issue{}, false, fmt.Errorf("%w: %w", ticket.ErrMayExist, errors.Join(err, lookErr))
}

// findCreated looks for the sub-task of the issue with parentKey that the access's own account created and whose text
// ends with marker. Anyone can copy the marker, so one another account created is passed by.
func (tr Tracker) findCreated(ctx context.Context, parentKey, marker string) (Issue, bool, error) {
	own, err := tr.api.Myself(ctx)
	if err != nil {
		return Issue{}, false, err
	}
	issues, err := tr.subTasks(ctx, parentKey)
	if err != nil {
		return Issue{}, false, err
	}
	for _, issue := range issues {
		if issue.Fields.Creator == nil || issue.Fields.Creator.AccountID != own {
			continue
		}
		text := strings.TrimRight(Markdown(issue.Fields.Description), " \t\r\n")
		if text[strings.LastIndex(text, "\n")+1:] == marker {
			return issue, true, nil
		}
	}
	return Issue{}, false, nil
}

// refusedByJira reports whether err is Jira's answer refusing a request, which it then did not carry out.
func refusedByJira(err error) bool {
	var status *StatusError
	return errors.As(err, &status) && status.Code >= 400 && status.Code < 500
}

// addBlockers marks issue blocked by each of blockers it is not marked blocked by yet, answering a
// *ticket.BlockerError for the first one Jira refuses.
func (tr Tracker) addBlockers(ctx context.Context, issue Issue, blockers []string) error {
	marked := blockerKeys(issue)
	for _, blocker := range blockers {
		if slices.Contains(marked, blocker) {
			continue
		}
		if err := tr.api.AddBlockLink(ctx, blocker, issue.Key); err != nil {
			return &ticket.BlockerError{Blocker: blocker, Err: err}
		}
	}
	return nil
}

// blockerKeys are the keys of the issues issue's links name as blocking it.
func blockerKeys(issue Issue) []string {
	var keys []string
	for _, link := range issue.Fields.IssueLinks {
		if link.Type.Name == BlocksLink && link.InwardIssue != nil {
			keys = append(keys, link.InwardIssue.Key)
		}
	}
	return keys
}

// LinkSubTask marks the sub-task with key (ABC-13) of the issue with parentKey (ABC-12) blocked by each of blockedBy
// it is not marked blocked by yet. Jira makes an issue a sub-task only when it is created, so one that is no sub-task
// of parentKey answers an error, and a done one an error wrapping ticket.ErrTicketClosed. A blocker Jira refuses
// answers a *ticket.BlockerError naming the first one.
func (tr Tracker) LinkSubTask(ctx context.Context, parentKey, key string, blockedBy []string) error {
	if err := checkKey(parentKey); err != nil {
		return err
	}
	if err := checkKey(key); err != nil {
		return err
	}
	issue, err := tr.api.GetIssue(ctx, key)
	if err != nil {
		return err
	}
	if !isSubTask(issue) || issue.Fields.Parent == nil || issue.Fields.Parent.Key != parentKey {
		return fmt.Errorf("%s is not a sub-task of %s, and Jira makes an issue a sub-task only when it is created",
			key, parentKey)
	}
	if state(issue.Fields.Status.StatusCategory.Key) == factory.Done {
		return fmt.Errorf("link %s as a sub-task of %s: %w", key, parentKey, ticket.ErrTicketClosed)
	}
	return tr.addBlockers(ctx, issue, blockedBy)
}

// SubTasks returns the sub-tasks of the issue with parentKey (ABC-12), oldest first.
func (tr Tracker) SubTasks(ctx context.Context, parentKey string) ([]factory.Ticket, error) {
	if err := checkKey(parentKey); err != nil {
		return nil, err
	}
	issues, err := tr.subTasks(ctx, parentKey)
	if err != nil {
		return nil, err
	}
	tickets := make([]factory.Ticket, 0, len(issues))
	for _, issue := range issues {
		tickets = append(tickets, tr.ticket(issue))
	}
	return tickets, nil
}

// subTasks reads the sub-tasks the issue with parentKey names, oldest first. Jira's search is not used: it can miss an
// issue just created, and its parent clause also finds the stories of an epic.
func (tr Tracker) subTasks(ctx context.Context, parentKey string) ([]Issue, error) {
	parent, err := tr.api.GetIssue(ctx, parentKey)
	if err != nil {
		return nil, err
	}
	issues := make([]Issue, 0, len(parent.Fields.Subtasks))
	for _, sub := range parent.Fields.Subtasks {
		issue, err := tr.api.GetIssue(ctx, sub.Key)
		if err != nil {
			return nil, err
		}
		if isSubTask(issue) {
			issues = append(issues, issue)
		}
	}
	slices.SortStableFunc(issues, func(a, b Issue) int {
		return parseTime(a.Fields.Created).Compare(parseTime(b.Fields.Created))
	})
	return issues, nil
}

func isSubTask(issue Issue) bool {
	return issue.Fields.IssueType != nil && issue.Fields.IssueType.Subtask
}

// Blockers returns the issues the issue with key (ABC-12) is linked to as blocked by, open and done.
func (tr Tracker) Blockers(ctx context.Context, key string) ([]factory.Ticket, error) {
	if err := checkKey(key); err != nil {
		return nil, err
	}
	issue, err := tr.api.GetIssue(ctx, key)
	if err != nil {
		return nil, err
	}
	var blockers []factory.Ticket
	for _, link := range issue.Fields.IssueLinks {
		if link.Type.Name != BlocksLink || link.InwardIssue == nil {
			continue
		}
		other := link.InwardIssue
		blockers = append(blockers, tr.ticket(Issue{
			ID: other.ID, Key: other.Key,
			Fields: Fields{Summary: other.Fields.Summary, Status: other.Fields.Status},
		}))
	}
	return blockers, nil
}

// AddLabel answers an error wrapping ticket.ErrUnsupported: the tracker only moves issues in Jira.
func (tr Tracker) AddLabel(_ context.Context, key, label string) error {
	return unsupported("add %s to %s", label, key)
}

// List answers an error wrapping ticket.ErrUnsupported: the tracker lists no tickets but Started's.
func (tr Tracker) List(_ context.Context, project string, _ ticket.ListQuery) ([]factory.Ticket, error) {
	return nil, unsupported("list the tickets of %s", project)
}

// Comment posts markdown, as a document in Jira's format, as a comment on the issue with key (ABC-12).
func (tr Tracker) Comment(ctx context.Context, key, markdown string) error {
	_, err := tr.PostComment(ctx, key, markdown)
	return err
}

// PostComment posts markdown, as a document in Jira's format, as a comment on the issue with key (ABC-12) and answers
// the comment's id. Jira lets nobody choose that id, so a comment whose answer was lost is found with OwnComment.
func (tr Tracker) PostComment(ctx context.Context, key, markdown string) (string, error) {
	if err := checkKey(key); err != nil {
		return "", err
	}
	return tr.api.AddComment(ctx, key, ADF(markdown))
}

// OwnComment answers the id of the oldest comment on the issue with key (ABC-12) by the access's own account whose
// text links to link or holds it, "" when there is none. It answers an error when it cannot tell: a comment it had read
// was deleted meanwhile, which moves a later one to a place it takes for read, or Jira counts comments it does not give.
func (tr Tracker) OwnComment(ctx context.Context, key, link string) (string, error) {
	if err := checkKey(key); err != nil {
		return "", err
	}
	own, err := tr.api.Myself(ctx)
	if err != nil {
		return "", err
	}
	last := ""
	for read := 0; ; {
		page, err := tr.commentsAfter(ctx, key, read, last)
		if err != nil {
			return "", err
		}
		for _, c := range page.Comments {
			if c.Author.AccountID == own && holdsLink(c.Body, link) {
				return c.ID, nil
			}
		}
		read += len(page.Comments)
		if read >= page.Total {
			return "", nil
		}
		if len(page.Comments) == 0 {
			return "", fmt.Errorf("look for a comment on %s: Jira gave %d of its %d comments", key, read, page.Total)
		}
		last = page.Comments[len(page.Comments)-1].ID
	}
}

// commentsAfter is a page of the comments on the issue with key after the first read ones, the last of which has the id
// last. It answers an error when another comment is in the place of that one, which tells that one was deleted.
func (tr Tracker) commentsAfter(ctx context.Context, key string, read int, last string) (CommentPage, error) {
	if read == 0 {
		return tr.api.Comments(ctx, key, 0)
	}
	page, err := tr.commentsFrom(ctx, key, read, last)
	if err != nil {
		return CommentPage{}, err
	}
	page.Comments = page.Comments[1:]
	if len(page.Comments) > 0 || read >= page.Total {
		return page, nil
	}
	// Jira may give fewer comments than asked for, down to only the one already read.
	next, err := tr.api.Comments(ctx, key, read)
	if err != nil {
		return CommentPage{}, err
	}
	// Checked after the read: a comment deleted before it would have moved an unread one out of next.
	if _, err := tr.commentsFrom(ctx, key, read, last); err != nil {
		return CommentPage{}, err
	}
	return next, nil
}

// commentsFrom is a page of the comments on the issue with key from the read-th on, which must have the id last.
func (tr Tracker) commentsFrom(ctx context.Context, key string, read int, last string) (CommentPage, error) {
	page, err := tr.api.Comments(ctx, key, read-1)
	if err != nil {
		return CommentPage{}, err
	}
	if len(page.Comments) == 0 || page.Comments[0].ID != last {
		return CommentPage{}, fmt.Errorf("look for a comment on %s: its comments changed while they were read", key)
	}
	return page, nil
}

// containsWhole reports whether text holds link not followed by more of an address, so PR 5's is not found in PR 50's.
func containsWhole(text, link string) bool {
	for i := strings.Index(text, link); i >= 0; {
		end := i + len(link)
		if end == len(text) || !isWordByte(text[end]) && !strings.ContainsRune("/-", rune(text[end])) {
			return true
		}
		next := strings.Index(text[i+1:], link)
		if next < 0 {
			return false
		}
		i += 1 + next
	}
	return false
}

// holdsLink reports whether body, a document in Jira's format, has a link to link or text holding it.
func holdsLink(body json.RawMessage, link string) bool {
	var doc adfNode
	if link == "" || json.Unmarshal(body, &doc) != nil {
		return false
	}
	var holds func(adfNode) bool
	holds = func(n adfNode) bool {
		if containsWhole(n.Text, link) {
			return true
		}
		for _, m := range n.Marks {
			if href, _ := m.Attrs["href"].(string); m.Type == "link" && href == link {
				return true
			}
		}
		return slices.ContainsFunc(n.Content, holds)
	}
	return holds(doc)
}

func unsupported(format string, args ...any) error {
	return fmt.Errorf(format+" in Jira: %w", append(args, ticket.ErrUnsupported)...)
}

// projectOf is the project of key, a Jira key such as ABC-12.
func projectOf(key string) string {
	return key[:max(strings.LastIndexByte(key, '-'), 0)]
}

func checkKey(key string) error {
	if !IsKey(key) {
		return fmt.Errorf("ticket key %q is not a Jira key such as ABC-12", key)
	}
	return nil
}

// ticket is issue as a ticket of tr's site.
func (tr Tracker) ticket(issue Issue) factory.Ticket {
	tk := factory.Ticket{
		Tracker: TrackerName, Key: issue.Key, TrackerID: issue.ID, URL: tr.site + "/browse/" + issue.Key,
		Title: issue.Fields.Summary, Text: Markdown(issue.Fields.Description), CreatedAt: parseTime(issue.Fields.Created),
		State: state(issue.Fields.Status.StatusCategory.Key),
	}
	if issue.Fields.Reporter != nil {
		tk.Author = issue.Fields.Reporter.AccountID
	}
	if len(issue.Fields.Labels) > 0 {
		tk.Labels = slices.Clone(issue.Fields.Labels)
	}
	return tk
}

// state is the factory.State of Jira's status category key: new is to do, indeterminate in progress and done done. A
// category Jira does not name is to do.
func state(category string) factory.State {
	switch category {
	case "indeterminate":
		return factory.InProgress
	case "done":
		return factory.Done
	}
	return factory.ToDo
}

// timeLayouts are the forms Jira writes a time in, with and without its milliseconds.
var timeLayouts = []string{"2006-01-02T15:04:05.000-0700", "2006-01-02T15:04:05-0700", time.RFC3339Nano}

// parseTime is Jira's time text in UTC, the zero time when it reads as none of timeLayouts.
func parseTime(text string) time.Time {
	for _, layout := range timeLayouts {
		if t, err := time.Parse(layout, text); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// FormatTime is t as Jira writes a time.
func FormatTime(t time.Time) string { return t.UTC().Format(timeLayouts[0]) }
