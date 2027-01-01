package jira_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/schematicx/schematicx/internal/jira"
)

// fakeAuthorization is the access the fake Jira takes; any Authorization of no account is answered 401.
const fakeAuthorization = "ZmFjdG9yeUBleGFtcGxlLmNvbTpzZWNyZXQ="

// pageSize is how many issues or changes the fake answers per page, so that a few already take more than one.
const pageSize = 2

// fakeJira serves Jira's search, issue, changelog, transitions and myself endpoints over issues kept in memory, in the
// order put.
type fakeJira struct {
	mu        sync.Mutex
	order     []string
	issues    map[string]jira.Issue
	changelog map[string][]jira.History
	// accounts is the account of each access the fake takes.
	accounts map[string]string
	// jqls are the JQL of each search, in order.
	jqls []string
	// workflow is the transitions offered from each status, by its name.
	workflow map[string][]fakeTransition
	// moves are the transitions POSTed, each as the issue's key and the transition's id, in order.
	moves []string
	// comments are each issue's comments, oldest first.
	comments map[string][]jira.Comment
	// issueTypes are the issue types of every project.
	issueTypes []jira.IssueType
	// blocks are the Blocks links, each as the blocker's and the blocked issue's keys.
	blocks [][2]string
	// created are the bodies of the issues POSTed, in order.
	created []map[string]any
}

// fakeTransition is a move of a fake workflow to status to, which asks for a field without a default when required.
type fakeTransition struct {
	id       string
	to       jira.Status
	required bool
}

// The statuses of the fake's default workflow, named as wireIssue names a ticket's state.
var (
	toDoStatus       = jira.Status{Name: "to_do", StatusCategory: jira.StatusCategory{Key: "new"}}
	inProgressStatus = jira.Status{Name: "in_progress", StatusCategory: jira.StatusCategory{Key: "indeterminate"}}
	doneStatus       = jira.Status{Name: "done", StatusCategory: jira.StatusCategory{Key: "done"}}
)

// defaultWorkflow lets each status move to each other one.
func defaultWorkflow() map[string][]fakeTransition {
	return map[string][]fakeTransition{
		toDoStatus.Name:       {{id: "11", to: inProgressStatus}, {id: "31", to: doneStatus}},
		inProgressStatus.Name: {{id: "41", to: toDoStatus}, {id: "31", to: doneStatus}},
		doneStatus.Name:       {{id: "41", to: toDoStatus}, {id: "11", to: inProgressStatus}},
	}
}

var (
	searchPattern   = regexp.MustCompile(`^project = "([^"]*)" AND statusCategory != Done AND labels = "([^"]*)"`)
	subTasksPattern = regexp.MustCompile(`^parent = "([^"]*)" ORDER BY created ASC$`)
	newestPattern   = regexp.MustCompile(`^project = "([^"]*)" ORDER BY created DESC$`)
)

// The issue types of the fake's projects.
var (
	taskType    = jira.IssueType{ID: "10001", Name: "Task"}
	subTaskType = jira.IssueType{ID: "10003", Name: "Sub-task", Subtask: true}
)

// newFakeJira serves a fake Jira until the test ends and returns it and its address.
func newFakeJira(t *testing.T) (*fakeJira, string) {
	t.Helper()
	f := &fakeJira{
		issues: map[string]jira.Issue{}, changelog: map[string][]jira.History{}, comments: map[string][]jira.Comment{},
		accounts: map[string]string{fakeAuthorization: "factory-account"}, workflow: defaultWorkflow(),
		issueTypes: []jira.IssueType{taskType, subTaskType},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /rest/api/3/search/jql", f.search)
	mux.HandleFunc("GET /rest/api/3/issue/{key}", f.issue)
	mux.HandleFunc("GET /rest/api/3/issue/{key}/changelog", f.changes)
	mux.HandleFunc("GET /rest/api/3/issue/{key}/transitions", f.transitions)
	mux.HandleFunc("POST /rest/api/3/issue/{key}/transitions", f.transition)
	mux.HandleFunc("GET /rest/api/3/issue/{key}/comment", f.listComments)
	mux.HandleFunc("POST /rest/api/3/issue/{key}/comment", func(w http.ResponseWriter, r *http.Request) {
		f.addComment(w, r, f.accounts[strings.TrimPrefix(r.Header.Get("Authorization"), "Basic ")])
	})
	mux.HandleFunc("GET /rest/api/3/issue/createmeta/{project}/issuetypes", f.listIssueTypes)
	mux.HandleFunc("POST /rest/api/3/issue", f.createIssue)
	mux.HandleFunc("POST /rest/api/3/issueLink", f.addLink)
	mux.HandleFunc("GET /rest/api/3/myself", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]string{"accountId": f.accounts[strings.TrimPrefix(r.Header.Get("Authorization"), "Basic ")]})
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		access, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Basic ")
		if _, ok := f.accounts[access]; !ok {
			w.WriteHeader(http.StatusUnauthorized)
			writeJSON(w, map[string]any{"errorMessages": []string{"You are not signed in."}})
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return f, server.URL
}

func (f *fakeJira) put(issue jira.Issue, changes []jira.History) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.issues[issue.Key]; !ok {
		f.order = append(f.order, issue.Key)
	}
	f.issues[issue.Key] = issue
	f.changelog[issue.Key] = changes
}

// withLinks is issue with its Blocks links, each naming the other issue as it is now.
func (f *fakeJira) withLinks(issue jira.Issue) jira.Issue {
	linked := func(key string) *jira.LinkedIssue {
		other := f.issues[key]
		return &jira.LinkedIssue{ID: other.ID, Key: key, Fields: jira.LinkedFields{Summary: other.Fields.Summary, Status: other.Fields.Status}}
	}
	blocks := jira.LinkType{Name: "Blocks", Inward: "is blocked by", Outward: "blocks"}
	for _, b := range f.blocks {
		switch issue.Key {
		case b[1]:
			issue.Fields.IssueLinks = append(issue.Fields.IssueLinks, jira.IssueLink{Type: blocks, InwardIssue: linked(b[0])})
		case b[0]:
			issue.Fields.IssueLinks = append(issue.Fields.IssueLinks, jira.IssueLink{Type: blocks, OutwardIssue: linked(b[1])})
		}
	}
	return issue
}

// listIssueTypes answers the issue types of any project, a page of pageSize from startAt.
func (f *fakeJira) listIssueTypes(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	start, _ := strconv.Atoi(r.URL.Query().Get("startAt"))
	end := min(start+pageSize, len(f.issueTypes))
	writeJSON(w, map[string]any{
		"startAt": start, "maxResults": pageSize, "total": len(f.issueTypes), "issueTypes": f.issueTypes[min(start, end):end],
	})
}

// createIssue keeps the issue the body's fields describe, by the factory's account and numbered after the newest of its
// project, refusing a sub-task whose parent is not in its project.
func (f *fakeJira) createIssue(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var body struct {
		Fields struct {
			Project     struct{ Key string }  `json:"project"`
			IssueType   struct{ ID string }   `json:"issuetype"`
			Parent      *struct{ Key string } `json:"parent"`
			Summary     string                `json:"summary"`
			Description json.RawMessage       `json:"description"`
		} `json:"fields"`
	}
	raw := map[string]any{}
	data, _ := io.ReadAll(r.Body)
	if json.Unmarshal(data, &body) != nil || json.Unmarshal(data, &raw) != nil {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]any{"errorMessages": []string{"The body is not JSON."}})
		return
	}
	f.created = append(f.created, raw)
	fields := body.Fields
	i := slices.IndexFunc(f.issueTypes, func(t jira.IssueType) bool { return t.ID == fields.IssueType.ID })
	if i < 0 || f.issueTypes[i].Subtask != (fields.Parent != nil) {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]any{"errors": map[string]string{"issuetype": "The issue type is not valid."}})
		return
	}
	kind := f.issueTypes[i]
	var parent *jira.LinkedIssue
	if fields.Parent != nil {
		p, ok := f.issues[fields.Parent.Key]
		if project, _, _ := cutKey(fields.Parent.Key); !ok || project != fields.Project.Key {
			w.WriteHeader(http.StatusBadRequest)
			writeJSON(w, map[string]any{"errors": map[string]string{"parent": "The parent is not valid."}})
			return
		}
		parent = &jira.LinkedIssue{ID: p.ID, Key: p.Key}
	}
	number := 0
	for _, key := range f.order {
		if project, n, _ := cutKey(key); project == fields.Project.Key {
			number = max(number, n)
		}
	}
	key := fields.Project.Key + "-" + strconv.Itoa(number+1)
	issue := jira.Issue{
		ID: strconv.Itoa(10000 + number + 1), Key: key,
		Fields: jira.Fields{
			Summary: fields.Summary, Description: fields.Description, Status: toDoStatus,
			Creator: &jira.User{AccountID: "factory-account"}, Reporter: &jira.User{AccountID: "factory-account"},
			Created: "2026-12-02T10:00:" + fmt.Sprintf("%02d", len(f.created)) + ".000+0000", Parent: parent,
			Project: &jira.Project{Key: fields.Project.Key}, IssueType: &kind,
		},
	}
	f.order = append(f.order, key)
	f.issues[key] = issue
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, map[string]string{"id": issue.ID, "key": key, "self": "https://example.atlassian.net/rest/api/3/issue/" + issue.ID})
}

// addLink keeps a Blocks link from the body's outward issue, the blocker, to its inward one.
func (f *fakeJira) addLink(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var body struct {
		Type         struct{ Name string } `json:"type"`
		InwardIssue  struct{ Key string }  `json:"inwardIssue"`
		OutwardIssue struct{ Key string }  `json:"outwardIssue"`
	}
	if json.NewDecoder(r.Body).Decode(&body) != nil || body.Type.Name != "Blocks" {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]any{"errorMessages": []string{"The link is not valid."}})
		return
	}
	for _, key := range []string{body.InwardIssue.Key, body.OutwardIssue.Key} {
		if _, ok := f.issues[key]; !ok {
			w.WriteHeader(http.StatusNotFound)
			writeJSON(w, map[string]any{"errorMessages": []string{"Issue " + key + " does not exist."}})
			return
		}
	}
	f.blocks = append(f.blocks, [2]string{body.OutwardIssue.Key, body.InwardIssue.Key})
	w.WriteHeader(http.StatusCreated)
}

func (f *fakeJira) searched() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.jqls)
}

func (f *fakeJira) setWorkflow(workflow map[string][]fakeTransition) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.workflow = workflow
}

func (f *fakeJira) moved() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.moves)
}

// transitions answers the moves from the issue's status, with their fields only when asked to expand them.
func (f *fakeJira) transitions(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	issue, ok := f.issues[r.PathValue("key")]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		writeJSON(w, map[string]any{"errorMessages": []string{"Issue does not exist."}})
		return
	}
	expand := r.URL.Query().Get("expand") == "transitions.fields"
	transitions := []map[string]any{}
	for _, t := range f.workflow[issue.Fields.Status.Name] {
		wire := map[string]any{"id": t.id, "name": "To " + t.to.Name, "to": t.to}
		if expand {
			fields := map[string]any{"summary": map[string]any{"required": true, "hasDefaultValue": true}}
			if t.required {
				fields["resolution"] = map[string]any{"required": true, "hasDefaultValue": false}
			}
			wire["fields"] = fields
		}
		transitions = append(transitions, wire)
	}
	writeJSON(w, map[string]any{"transitions": transitions})
}

// transition moves the issue by the transition with the body's id, refusing with a 400 one not offered from its
// status or one that asks for a field the body leaves out.
func (f *fakeJira) transition(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := r.PathValue("key")
	issue, ok := f.issues[key]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		writeJSON(w, map[string]any{"errorMessages": []string{"Issue does not exist."}})
		return
	}
	var body struct {
		Transition struct {
			ID string `json:"id"`
		} `json:"transition"`
		Fields map[string]any `json:"fields"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]any{"errorMessages": []string{"The body is not JSON."}})
		return
	}
	f.moves = append(f.moves, key+" "+body.Transition.ID)
	for _, t := range f.workflow[issue.Fields.Status.Name] {
		if t.id != body.Transition.ID {
			continue
		}
		if _, given := body.Fields["resolution"]; t.required && !given {
			w.WriteHeader(http.StatusBadRequest)
			writeJSON(w, map[string]any{"errors": map[string]string{"resolution": "Resolution is required."}})
			return
		}
		issue.Fields.Status = t.to
		f.issues[key] = issue
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.WriteHeader(http.StatusBadRequest)
	writeJSON(w, map[string]any{"errorMessages": []string{"Transition id '" + body.Transition.ID + "' is not valid for this issue."}})
}

func (f *fakeJira) search(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	jql := r.URL.Query().Get("jql")
	f.jqls = append(f.jqls, jql)
	if m := subTasksPattern.FindStringSubmatch(jql); m != nil {
		var found []jira.Issue
		for _, key := range f.order {
			if issue := f.issues[key]; issue.Fields.Parent != nil && issue.Fields.Parent.Key == m[1] {
				found = append(found, f.withLinks(issue))
			}
		}
		writeJSON(w, map[string]any{"issues": found})
		return
	}
	if m := newestPattern.FindStringSubmatch(jql); m != nil {
		var found []jira.Issue
		for _, key := range slices.Backward(f.order) {
			if project, _, _ := cutKey(key); project == m[1] {
				found = append(found, f.issues[key])
			}
		}
		writeJSON(w, map[string]any{"issues": found})
		return
	}
	m := searchPattern.FindStringSubmatch(jql)
	if m == nil {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]any{"errorMessages": []string{"The JQL query is not understood."}})
		return
	}
	var found []jira.Issue
	for _, key := range f.order {
		issue := f.issues[key]
		projectKey, _, _ := cutKey(key)
		if projectKey == m[1] && issue.Fields.Status.StatusCategory.Key != "done" &&
			slices.Contains(issue.Fields.Labels, m[2]) {
			found = append(found, issue)
		}
	}
	start, _ := strconv.Atoi(r.URL.Query().Get("nextPageToken"))
	end := min(start+pageSize, len(found))
	page := map[string]any{"issues": found[min(start, end):end]}
	if end < len(found) {
		page["nextPageToken"] = strconv.Itoa(end)
	}
	writeJSON(w, page)
}

func (f *fakeJira) issue(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	issue, ok := f.issues[r.PathValue("key")]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		writeJSON(w, map[string]any{"errorMessages": []string{"Issue does not exist or you do not have permission to see it."}})
		return
	}
	writeJSON(w, f.withLinks(issue))
}

func (f *fakeJira) changes(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := r.PathValue("key")
	if _, ok := f.issues[key]; !ok {
		w.WriteHeader(http.StatusNotFound)
		writeJSON(w, map[string]any{"errorMessages": []string{"Issue does not exist."}})
		return
	}
	all := f.changelog[key]
	start, _ := strconv.Atoi(r.URL.Query().Get("startAt"))
	end := min(start+pageSize, len(all))
	writeJSON(w, map[string]any{
		"startAt": start, "maxResults": pageSize, "total": len(all), "isLast": end >= len(all),
		"values": all[min(start, end):end],
	})
}

func (f *fakeJira) deleteFirstComment(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.comments[key] = f.comments[key][1:]
}

// putComment adds a comment by author with body to the issue with key.
func (f *fakeJira) putComment(key, author string, body json.RawMessage) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := strconv.Itoa(20000 + len(f.comments[key]))
	f.comments[key] = append(f.comments[key], jira.Comment{ID: id, Author: jira.User{AccountID: author}, Body: body})
	return id
}

// commented answers the comments on the issue with key, each as Markdown.
func (f *fakeJira) commented(key string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var texts []string
	for _, c := range f.comments[key] {
		texts = append(texts, jira.Markdown(c.Body))
	}
	return texts
}

// addComment keeps the body's document as a comment by author, refusing a body that is not one.
func (f *fakeJira) addComment(w http.ResponseWriter, r *http.Request, author string) {
	key := r.PathValue("key")
	f.mu.Lock()
	_, ok := f.issues[key]
	f.mu.Unlock()
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		writeJSON(w, map[string]any{"errorMessages": []string{"Issue does not exist."}})
		return
	}
	var body struct {
		Body json.RawMessage `json:"body"`
	}
	var doc struct {
		Type    string `json:"type"`
		Version int    `json:"version"`
	}
	if json.NewDecoder(r.Body).Decode(&body) != nil || json.Unmarshal(body.Body, &doc) != nil || doc.Type != "doc" ||
		doc.Version != 1 {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]any{"errorMessages": []string{"Comment body is not valid."}})
		return
	}
	id := f.putComment(key, author, body.Body)
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, map[string]any{"id": id, "author": map[string]string{"accountId": author}, "body": body.Body})
}

func (f *fakeJira) listComments(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := r.PathValue("key")
	if _, ok := f.issues[key]; !ok {
		w.WriteHeader(http.StatusNotFound)
		writeJSON(w, map[string]any{"errorMessages": []string{"Issue does not exist."}})
		return
	}
	all := f.comments[key]
	start, _ := strconv.Atoi(r.URL.Query().Get("startAt"))
	end := min(start+pageSize, len(all))
	writeJSON(w, map[string]any{
		"startAt": start, "maxResults": pageSize, "total": len(all), "comments": all[min(start, end):end],
	})
}

func cutKey(key string) (project string, number int, ok bool) {
	i := len(key) - 1
	for i >= 0 && key[i] != '-' {
		i--
	}
	if i <= 0 {
		return "", 0, false
	}
	n, err := strconv.Atoi(key[i+1:])
	return key[:i], n, err == nil
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// paragraphs is text as a Jira document of one paragraph per line.
func paragraphs(lines ...string) json.RawMessage {
	content := make([]map[string]any, 0, len(lines))
	for _, line := range lines {
		content = append(content, map[string]any{
			"type": "paragraph", "content": []map[string]any{{"type": "text", "text": line}},
		})
	}
	doc, _ := json.Marshal(map[string]any{"type": "doc", "version": 1, "content": content})
	return doc
}

// labelAdded is the change by account that added label to an issue carrying before.
func labelAdded(account, created string, before []string, label string) jira.History {
	after := append(slices.Clone(before), label)
	return labelChange(account, created, before, after)
}

func labelChange(account, created string, before, after []string) jira.History {
	return jira.History{
		Author: jira.User{AccountID: account}, Created: created,
		Items: []jira.HistoryItem{{Field: "labels", FromString: joinLabels(before), ToString: joinLabels(after)}},
	}
}

func joinLabels(labels []string) string {
	text := ""
	for i, l := range labels {
		if i > 0 {
			text += " "
		}
		text += l
	}
	return text
}
