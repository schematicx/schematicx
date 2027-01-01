// Package jiratest is a Jira site in memory for tests: a jira.API whose issues move through a small workflow.
package jiratest

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/jira"
)

// Own is the accountId of the access the fake answers as.
const Own = "own-account"

// Workflow is a Jira workflow offering every issue a move to In Progress and one to Done, whatever its status.
func Workflow() []jira.Transition {
	return []jira.Transition{
		{ID: "21", To: jira.Status{Name: "In Progress", StatusCategory: jira.StatusCategory{Key: "indeterminate"}}},
		{ID: "31", To: jira.Status{Name: "Done", StatusCategory: jira.StatusCategory{Key: "done"}}},
	}
}

// API is a Jira site in memory, offering Workflow until SetWorkflow changes it. The zero value has no issues.
type API struct {
	mu       sync.Mutex
	issues   map[string]jira.Issue
	workflow []jira.Transition
	custom   bool
	posted   []string
	answers  []Answer
	comments map[string][]jira.Comment
	// commentAnswers are how the next comment POSTs are answered, one each.
	commentAnswers []Answer
	commentsPosted int
	// created counts the issues created, which also orders them in time after every issue Put.
	created       int
	createAnswers []Answer
	linkAnswers   []Answer
	noSubTaskType bool
	links         []link
	histories     map[string][]jira.History
}

// link is a Blocks link: blocker blocks blocked.
type link struct{ blocker, blocked string }

// The issue types the fake's projects offer: a task and, unless RemoveSubTaskType took it, a sub-task.
var (
	TaskType    = jira.IssueType{ID: "10001", Name: "Task"}
	SubTaskType = jira.IssueType{ID: "10003", Name: "Sub-task", Subtask: true}
)

// putCreated is when every issue Put was created; a created issue is a minute later per issue created before it.
const putCreated = "2026-12-01T09:00:00.000+0000"

// Answer is how the fake answers one transition, comment, create or link POST.
type Answer struct {
	// Apply moves the issue before answering.
	Apply bool
	// Err is the error answered; nil answers success.
	Err error
}

// Put adds issue key of the creator, labelled labels, in status To Do.
func (a *API) Put(key, creator string, labels ...string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.issues == nil {
		a.issues = map[string]jira.Issue{}
	}
	a.issues[key] = jira.Issue{
		ID: "1" + key[strings.LastIndex(key, "-")+1:], Key: key,
		Fields: jira.Fields{
			Summary: "Issue " + key, Labels: slices.Clone(labels),
			Status:  jira.Status{Name: "To Do", StatusCategory: jira.StatusCategory{Key: "new"}},
			Creator: &jira.User{AccountID: creator}, Reporter: &jira.User{AccountID: creator},
			Created: putCreated, Project: &jira.Project{Key: projectOf(key)}, IssueType: &TaskType,
		},
	}
}

func projectOf(key string) string { return key[:max(strings.LastIndex(key, "-"), 0)] }

func numberOf(key string) int {
	n, _ := strconv.Atoi(key[strings.LastIndex(key, "-")+1:])
	return n
}

// SetCreator makes account the creator of issue key.
func (a *API) SetCreator(key, account string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	issue := a.issues[key]
	issue.Fields.Creator = &jira.User{AccountID: account}
	a.issues[key] = issue
}

// MakeSubTaskOf makes issue key a sub-task of issue parent.
func (a *API) MakeSubTaskOf(key, parent string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	issue := a.issues[key]
	issue.Fields.IssueType = &SubTaskType
	issue.Fields.Parent = &jira.LinkedIssue{Key: parent}
	a.issues[key] = issue
}

// MakeChildOf makes issue key a child of the epic parent that is no sub-task, such as a story.
func (a *API) MakeChildOf(key, parent string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	issue := a.issues[key]
	issue.Fields.Parent = &jira.LinkedIssue{Key: parent}
	a.issues[key] = issue
}

// RemoveSubTaskType makes the fake's projects offer no sub-task issue type.
func (a *API) RemoveSubTaskType() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.noSubTaskType = true
}

// AnswerNextCreates makes the next create POSTs answer as answers do, one each, and the later ones succeed; an Answer
// that applies keeps the issue.
func (a *API) AnswerNextCreates(answers ...Answer) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.createAnswers = append(a.createAnswers, answers...)
}

// AnswerNextLinks makes the next issue link POSTs answer as answers do, one each, and the later ones succeed; an Answer
// that applies keeps the link.
func (a *API) AnswerNextLinks(answers ...Answer) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.linkAnswers = append(a.linkAnswers, answers...)
}

// AddLabel puts label on issue key as account's change, which its changelog shows.
func (a *API) AddLabel(key, account, label string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	issue := a.issues[key]
	before := strings.Join(issue.Fields.Labels, " ")
	issue.Fields.Labels = append(slices.Clone(issue.Fields.Labels), label)
	a.issues[key] = issue
	if a.histories == nil {
		a.histories = map[string][]jira.History{}
	}
	a.histories[key] = append(a.histories[key], jira.History{
		Author: jira.User{AccountID: account}, Created: jira.FormatTime(createdAt(a.created + len(a.histories[key]) + 1)),
		Items: []jira.HistoryItem{{Field: "labels", FromString: before, ToString: strings.Join(issue.Fields.Labels, " ")}},
	})
}

// Issues answers every issue of the fake, by key, as GetIssue answers it.
func (a *API) Issues() []jira.Issue {
	a.mu.Lock()
	defer a.mu.Unlock()
	issues := make([]jira.Issue, 0, len(a.issues))
	for key := range a.issues {
		issues = append(issues, a.withLinks(a.issues[key]))
	}
	slices.SortFunc(issues, func(x, y jira.Issue) int { return strings.Compare(x.Key, y.Key) })
	return issues
}

// IssueTypes answers TaskType and, unless RemoveSubTaskType took it, SubTaskType.
func (a *API) IssueTypes(_ context.Context, _ string) ([]jira.IssueType, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.noSubTaskType {
		return []jira.IssueType{TaskType}, nil
	}
	return []jira.IssueType{TaskType, SubTaskType}, nil
}

// CreateJiraIssue keeps the issue in describes, by Own and numbered after the newest of its project, unless the next
// create Answer says otherwise. As Jira does, it refuses a sub-task without a parent or in another project than its
// parent's, a parent that is a sub-task, and a parent for an issue that is no sub-task.
func (a *API) CreateJiraIssue(_ context.Context, in jira.NewIssue) (jira.Issue, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	refusal := func(message string) error {
		return &jira.StatusError{Method: http.MethodPost, Path: "/rest/api/3/issue", Code: 400, Messages: message}
	}
	types := map[string]jira.IssueType{TaskType.ID: TaskType}
	if !a.noSubTaskType {
		types[SubTaskType.ID] = SubTaskType
	}
	kind, ok := types[in.IssueType]
	if !ok {
		return jira.Issue{}, refusal("no such issue type")
	}
	var parent *jira.LinkedIssue
	if in.Parent != "" {
		p, ok := a.issues[in.Parent]
		switch {
		case !ok:
			return jira.Issue{}, refusal("no such parent")
		case !kind.Subtask || p.Fields.IssueType != nil && p.Fields.IssueType.Subtask || projectOf(in.Parent) != in.Project:
			return jira.Issue{}, refusal("the parent cannot have this issue")
		}
		parent = &jira.LinkedIssue{ID: p.ID, Key: p.Key, Fields: jira.LinkedFields{Summary: p.Fields.Summary, Status: p.Fields.Status}}
	} else if kind.Subtask {
		return jira.Issue{}, refusal("a sub-task needs a parent")
	}
	answer := Answer{Apply: true}
	if len(a.createAnswers) > 0 {
		answer, a.createAnswers = a.createAnswers[0], a.createAnswers[1:]
	}
	var created jira.Issue
	if answer.Apply {
		if a.issues == nil {
			a.issues = map[string]jira.Issue{}
		}
		number := 0
		for key := range a.issues {
			if projectOf(key) == in.Project {
				number = max(number, numberOf(key))
			}
		}
		a.created++
		key := in.Project + "-" + strconv.Itoa(number+1)
		created = jira.Issue{
			ID: "1" + strconv.Itoa(number+1), Key: key,
			Fields: jira.Fields{
				Summary: in.Summary, Description: append(json.RawMessage(nil), in.Description...),
				Status:  jira.Status{Name: "To Do", StatusCategory: jira.StatusCategory{Key: "new"}},
				Creator: &jira.User{AccountID: Own}, Reporter: &jira.User{AccountID: Own},
				Created: jira.FormatTime(createdAt(a.created)), Parent: parent,
				Project: &jira.Project{Key: in.Project}, IssueType: &kind,
			},
		}
		a.issues[key] = created
	}
	if answer.Err != nil {
		return jira.Issue{}, answer.Err
	}
	return jira.Issue{ID: created.ID, Key: created.Key}, nil
}

// AddBlockLink keeps blocker as blocking blocked, unless the next link Answer says otherwise; an issue that is not
// there is answered with a 404.
func (a *API) AddBlockLink(_ context.Context, blocker, blocked string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, key := range []string{blocker, blocked} {
		if _, ok := a.issues[key]; !ok {
			return &jira.StatusError{Method: http.MethodPost, Path: "/rest/api/3/issueLink", Code: 404}
		}
	}
	answer := Answer{Apply: true}
	if len(a.linkAnswers) > 0 {
		answer, a.linkAnswers = a.linkAnswers[0], a.linkAnswers[1:]
	}
	if answer.Apply {
		a.links = append(a.links, link{blocker: blocker, blocked: blocked})
	}
	return answer.Err
}

// createdAt is when the n-th issue created was created.
func createdAt(n int) time.Time {
	start, _ := time.Parse("2006-01-02T15:04:05.000-0700", putCreated)
	return start.Add(time.Duration(n) * time.Minute)
}

// withLinks is issue with the links kept for it and its sub-tasks, each naming the other issue as it is now.
func (a *API) withLinks(issue jira.Issue) jira.Issue {
	linked := func(key string) *jira.LinkedIssue {
		other := a.issues[key]
		return &jira.LinkedIssue{
			ID: other.ID, Key: key, Fields: jira.LinkedFields{Summary: other.Fields.Summary, Status: other.Fields.Status},
		}
	}
	issue.Fields.IssueLinks = nil
	blocks := jira.LinkType{Name: jira.BlocksLink, Inward: "is blocked by", Outward: "blocks"}
	for _, l := range a.links {
		switch issue.Key {
		case l.blocked:
			issue.Fields.IssueLinks = append(issue.Fields.IssueLinks, jira.IssueLink{Type: blocks, InwardIssue: linked(l.blocker)})
		case l.blocker:
			issue.Fields.IssueLinks = append(issue.Fields.IssueLinks, jira.IssueLink{Type: blocks, OutwardIssue: linked(l.blocked)})
		}
	}
	if issue.Fields.Parent != nil {
		parent := linked(issue.Fields.Parent.Key)
		issue.Fields.Parent = parent
	}
	issue.Fields.Subtasks = nil
	for _, key := range slices.Sorted(maps.Keys(a.issues)) {
		fields := a.issues[key].Fields
		if fields.Parent != nil && fields.Parent.Key == issue.Key && fields.IssueType.Subtask {
			issue.Fields.Subtasks = append(issue.Fields.Subtasks, *linked(key))
		}
	}
	return issue
}

// SetWorkflow makes the fake offer transitions, nil for none, instead of Workflow.
func (a *API) SetWorkflow(transitions []jira.Transition) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.workflow, a.custom = slices.Clone(transitions), true
}

// AnswerNext makes the next transition POSTs answer as answers do, one each, and the later ones succeed.
func (a *API) AnswerNext(answers ...Answer) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.answers = append(a.answers, answers...)
}

// Posted answers each transition POST so far as "<key> <transition id>", answered or not.
func (a *API) Posted() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.posted)
}

// Category answers the status category key of issue key: new, indeterminate or done.
func (a *API) Category(key string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.issues[key].Fields.Status.StatusCategory.Key
}

// Search answers, ordered by created and then by key, every issue of the project a `project = "<key>"` clause names.
func (a *API) Search(_ context.Context, jql string) ([]jira.Issue, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var found []jira.Issue
	for key, issue := range a.issues {
		if strings.Contains(jql, `project = "`+projectOf(key)+`"`) {
			found = append(found, a.withLinks(issue))
		}
	}
	slices.SortFunc(found, func(x, y jira.Issue) int {
		if c := strings.Compare(x.Fields.Created, y.Fields.Created); c != 0 {
			return c
		}
		return strings.Compare(x.Key, y.Key)
	})
	return found, nil
}

// GetIssue answers issue key, or a 404 when there is none.
func (a *API) GetIssue(_ context.Context, key string) (jira.Issue, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	issue, ok := a.issues[key]
	if !ok {
		return jira.Issue{}, &jira.StatusError{Method: http.MethodGet, Path: "/rest/api/3/issue/" + key, Code: 404}
	}
	return a.withLinks(issue), nil
}

// Changelog answers the labels AddLabel added, so the creator added every other label, read by Own.
func (a *API) Changelog(ctx context.Context, key string) (jira.Changelog, error) {
	if _, err := a.GetIssue(ctx, key); err != nil {
		return jira.Changelog{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return jira.Changelog{Own: Own, Histories: slices.Clone(a.histories[key])}, nil
}

// Transitions answers the workflow's transitions for issue key.
func (a *API) Transitions(ctx context.Context, key string) ([]jira.Transition, error) {
	if _, err := a.GetIssue(ctx, key); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.custom {
		return slices.Clone(a.workflow), nil
	}
	return Workflow(), nil
}

// Transition records the POST and moves issue key by transition id, unless the next Answer says otherwise.
func (a *API) Transition(_ context.Context, key, id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.posted = append(a.posted, key+" "+id)
	answer := Answer{Apply: true}
	if len(a.answers) > 0 {
		answer, a.answers = a.answers[0], a.answers[1:]
	}
	if answer.Apply {
		if err := a.move(key, id); err != nil {
			return err
		}
	}
	return answer.Err
}

func (a *API) move(key, id string) error {
	issue, ok := a.issues[key]
	if !ok {
		return &jira.StatusError{Method: http.MethodPost, Path: "/rest/api/3/issue/" + key + "/transitions", Code: 404}
	}
	workflow := Workflow()
	if a.custom {
		workflow = a.workflow
	}
	i := slices.IndexFunc(workflow, func(t jira.Transition) bool { return t.ID == id })
	if i < 0 {
		return fmt.Errorf("issue %s offers no transition %s", key, id)
	}
	issue.Fields.Status = workflow[i].To
	a.issues[key] = issue
	return nil
}

// AnswerNextComments makes the next comment POSTs answer as answers do, one each, and the later ones succeed; an
// Answer that applies keeps the comment.
func (a *API) AnswerNextComments(answers ...Answer) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.commentAnswers = append(a.commentAnswers, answers...)
}

// PutComment adds a comment by author with body, a document in Jira's format, to issue key.
func (a *API) PutComment(key, author string, body json.RawMessage) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.keep(key, author, body)
}

func (a *API) keep(key, author string, body json.RawMessage) string {
	if a.comments == nil {
		a.comments = map[string][]jira.Comment{}
	}
	id := strconv.Itoa(10000 + len(a.comments[key]))
	a.comments[key] = append(a.comments[key], jira.Comment{
		ID: id, Author: jira.User{AccountID: author}, Body: append(json.RawMessage(nil), body...),
	})
	return id
}

// CommentsPosted counts the comment POSTs so far, answered or not.
func (a *API) CommentsPosted() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.commentsPosted
}

// AddComment keeps body as a comment by Own on issue key and answers its id, unless the next comment Answer says
// otherwise.
func (a *API) AddComment(_ context.Context, key string, body json.RawMessage) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.commentsPosted++
	if _, ok := a.issues[key]; !ok {
		return "", &jira.StatusError{Method: http.MethodPost, Path: "/rest/api/3/issue/" + key + "/comment", Code: 404}
	}
	answer := Answer{Apply: true}
	if len(a.commentAnswers) > 0 {
		answer, a.commentAnswers = a.commentAnswers[0], a.commentAnswers[1:]
	}
	id := ""
	if answer.Apply {
		id = a.keep(key, Own, body)
	}
	if answer.Err != nil {
		return "", answer.Err
	}
	return id, nil
}

// Comments answers the comments on issue key after the first startAt, oldest first, or a 404 when there is no such
// issue.
func (a *API) Comments(ctx context.Context, key string, startAt int) (jira.CommentPage, error) {
	if _, err := a.GetIssue(ctx, key); err != nil {
		return jira.CommentPage{}, err
	}
	all := a.CommentsOn(key)
	return jira.CommentPage{Comments: all[min(startAt, len(all)):], Total: len(all)}, nil
}

// CommentsOn answers every comment on issue key, oldest first.
func (a *API) CommentsOn(key string) []jira.Comment {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.comments[key])
}

// Myself answers Own.
func (a *API) Myself(context.Context) (string, error) { return Own, nil }

var _ jira.API = (*API)(nil)

// Stepwise is an API that offers an issue only the move to the category after its own.
type Stepwise struct{ *API }

// Transitions answers the one move key has from its category, none once it is done.
func (s *Stepwise) Transitions(_ context.Context, key string) ([]jira.Transition, error) {
	next := map[string]string{"new": "indeterminate", "indeterminate": "done"}[s.Category(key)]
	return slices.DeleteFunc(Workflow(), func(t jira.Transition) bool {
		return t.To.StatusCategory.Key != next
	}), nil
}
