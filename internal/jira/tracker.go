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
}

var _ API = (*Client)(nil)

// Tracker is a Jira site's issues as a ticket.Tracker: a label is a start signal and a project is what Started lists.
// Of the writes it only moves an issue forward through its workflow and comments on it; every other one answers an
// error wrapping ticket.ErrUnsupported.
type Tracker struct {
	api  API
	site string
}

// NewTracker is the Tracker reading the issues of site (https://example.atlassian.net) through api.
func NewTracker(api API, site string) Tracker {
	return Tracker{api: api, site: strings.TrimSuffix(site, "/")}
}

var keyPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]*-[1-9][0-9]*$`)

// IsKey reports whether key is a Jira issue's key, such as ABC-12.
func IsKey(key string) bool { return keyPattern.MatchString(key) }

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

// SetState moves the issue with key (ABC-12) by a transition its workflow offers to a status of change.State's category
// that asks for no field: the one to a status named Done or In Progress, so that merged work is not shown as Won't Do,
// or else the first. An issue already in that category or one further along (to do, in progress, done)
// is left as it is, so SetState never moves one back. A move Jira refuses with a 400, as a workflow's
// validator may, is followed by the next fitting one. When none fits or is left, it answers an error wrapping
// ticket.ErrNoFittingMove. Labels stay as people set them, so change.Trigger is not taken off.
func (tr Tracker) SetState(ctx context.Context, key string, change ticket.StateChange) error {
	if err := checkKey(key); err != nil {
		return err
	}
	wanted, ok := stateOrder[change.State]
	if !ok {
		return fmt.Errorf("set the state of %s in Jira: %q is no state", key, change.State)
	}
	category := categoryKeys[change.State]
	refused := map[string]bool{}
	var refusal error
	for {
		// Read again after a refusal: someone may have moved the issue meanwhile.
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
			return t.To.StatusCategory.Key != category || t.NeedsField || refused[t.ID]
		})
		if len(fitting) == 0 {
			return errors.Join(fmt.Errorf("move %s from %s to a status of category %s: %w", key, status.Name, category,
				ticket.ErrNoFittingMove), refusal)
		}
		move := fitting[0]
		if i := slices.IndexFunc(fitting, func(t Transition) bool {
			return strings.EqualFold(t.To.Name, usualNames[change.State])
		}); i >= 0 {
			move = fitting[i]
		}
		err = tr.api.Transition(ctx, key, move.ID)
		if answer := (*StatusError)(nil); !errors.As(err, &answer) || answer.Code != http.StatusBadRequest {
			return err
		}
		refused[move.ID] = true
		refusal = errors.Join(refusal, fmt.Errorf("move %s to %s: %w", key, move.To.Name, err))
	}
}

// usualNames is the name Jira's own workflows give the status of each state a ticket is moved to.
var usualNames = map[factory.State]string{factory.InProgress: "In Progress", factory.Done: "Done"}

// stateOrder ranks the states in the order a ticket goes through them.
var stateOrder = map[factory.State]int{factory.ToDo: 0, factory.InProgress: 1, factory.Done: 2}

// categoryKeys is the key of the Jira status category of each state.
var categoryKeys = map[factory.State]string{factory.ToDo: "new", factory.InProgress: "indeterminate", factory.Done: "done"}

// Newest answers an error wrapping ticket.ErrUnsupported: the tracker creates no sub-tasks.
func (tr Tracker) Newest(_ context.Context, parentKey string) (string, error) {
	return "", unsupported("read the newest ticket beside %s", parentKey)
}

// CreateSubTask answers an error wrapping ticket.ErrUnsupported: the tracker only moves issues in Jira.
func (tr Tracker) CreateSubTask(_ context.Context, parentKey string, _ ticket.NewSubTask) (factory.Ticket, error) {
	return factory.Ticket{}, unsupported("create a sub-task of %s", parentKey)
}

// LinkSubTask answers an error wrapping ticket.ErrUnsupported: the tracker only moves issues in Jira.
func (tr Tracker) LinkSubTask(_ context.Context, parentKey, key string, _ []string) error {
	return unsupported("link %s as a sub-task of %s", key, parentKey)
}

// SubTasks answers an error wrapping ticket.ErrUnsupported: the tracker reads no sub-tasks yet.
func (tr Tracker) SubTasks(_ context.Context, parentKey string) ([]factory.Ticket, error) {
	return nil, unsupported("list the sub-tasks of %s", parentKey)
}

// Blockers answers an error wrapping ticket.ErrUnsupported: the tracker reads no blockers yet.
func (tr Tracker) Blockers(_ context.Context, key string) ([]factory.Ticket, error) {
	return nil, unsupported("read the blockers of %s", key)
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
