package jira

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/ticket"
)

// TrackerName is the Tracker of a Jira ticket.
const TrackerName = "jira"

// API is the calls on Jira that Tracker makes, as *Client answers them.
type API interface {
	Search(ctx context.Context, jql string) ([]Issue, error)
	GetIssue(ctx context.Context, key string) (Issue, error)
	Changelog(ctx context.Context, key string) ([]History, error)
}

var _ API = (*Client)(nil)

// Tracker is a Jira site's issues as a ticket.Tracker, read only: a label is a start signal and a project is what
// Started lists. Writing to Jira is not supported, so every write answers an error wrapping ticket.ErrUnsupported.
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

// StartedBy returns, per label of the issue with key (ABC-12), the accountId of whoever last added it: the newest change
// whose labels after it hold the label and before it did not.
func (tr Tracker) StartedBy(ctx context.Context, key string) (map[string]string, error) {
	if err := checkKey(key); err != nil {
		return nil, err
	}
	histories, err := tr.api.Changelog(ctx, key)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(histories, func(a, b History) int {
		return parseTime(a.Created).Compare(parseTime(b.Created))
	})
	adders := map[string]string{}
	for _, h := range histories {
		for _, item := range h.Items {
			if item.Field != "labels" {
				continue
			}
			before := strings.Fields(item.FromString)
			for _, label := range strings.Fields(item.ToString) {
				if !slices.Contains(before, label) {
					adders[label] = h.Author.AccountID
				}
			}
		}
	}
	return adders, nil
}

// SetState answers an error wrapping ticket.ErrUnsupported: the tracker does not write to Jira.
func (tr Tracker) SetState(_ context.Context, key string, change ticket.StateChange) error {
	return unsupported("set the state of %s to %s", key, change.State)
}

// Newest answers an error wrapping ticket.ErrUnsupported: the tracker creates no sub-tasks.
func (tr Tracker) Newest(_ context.Context, parentKey string) (string, error) {
	return "", unsupported("read the newest ticket beside %s", parentKey)
}

// CreateSubTask answers an error wrapping ticket.ErrUnsupported: the tracker does not write to Jira.
func (tr Tracker) CreateSubTask(_ context.Context, parentKey string, _ ticket.NewSubTask) (factory.Ticket, error) {
	return factory.Ticket{}, unsupported("create a sub-task of %s", parentKey)
}

// LinkSubTask answers an error wrapping ticket.ErrUnsupported: the tracker does not write to Jira.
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

// AddLabel answers an error wrapping ticket.ErrUnsupported: the tracker does not write to Jira.
func (tr Tracker) AddLabel(_ context.Context, key, label string) error {
	return unsupported("add %s to %s", label, key)
}

// List answers an error wrapping ticket.ErrUnsupported: the tracker lists no tickets but Started's.
func (tr Tracker) List(_ context.Context, project string, _ ticket.ListQuery) ([]factory.Ticket, error) {
	return nil, unsupported("list the tickets of %s", project)
}

// Comment answers an error wrapping ticket.ErrUnsupported: the tracker does not write to Jira.
func (tr Tracker) Comment(_ context.Context, key, _ string) error {
	return unsupported("comment on %s", key)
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
