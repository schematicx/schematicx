// Package jiratest is a Jira site in memory for tests: a jira.API whose issues move through a small workflow.
package jiratest

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"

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
}

// Answer is how the fake answers one transition POST.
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
			Created: "2026-12-01T09:00:00.000+0000",
		},
	}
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

// Search answers every issue of the project the JQL names in a `project = "<key>"` clause, by key.
func (a *API) Search(_ context.Context, jql string) ([]jira.Issue, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var found []jira.Issue
	for key, issue := range a.issues {
		if strings.Contains(jql, `project = "`+key[:strings.LastIndex(key, "-")]+`"`) {
			found = append(found, issue)
		}
	}
	slices.SortFunc(found, func(x, y jira.Issue) int { return strings.Compare(x.Key, y.Key) })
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
	return issue, nil
}

// Changelog answers no changes, so the creator added every label, read by Own.
func (a *API) Changelog(ctx context.Context, key string) (jira.Changelog, error) {
	if _, err := a.GetIssue(ctx, key); err != nil {
		return jira.Changelog{}, err
	}
	return jira.Changelog{Own: Own}, nil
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

var _ jira.API = (*API)(nil)
