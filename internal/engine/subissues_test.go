package engine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/ticket"
)

// subTaskTracker is GitHub's tracker on client, except that the work item's moves between stations are not shown, so
// the sub-issue tests see only the sub-issue tools' writes.
type subTaskTracker struct{ github.IssueTracker }

func newSubTaskTracker(client *github.Client) subTaskTracker {
	return subTaskTracker{github.IssueTracker{Client: client}}
}

func (tr subTaskTracker) SetState(ctx context.Context, key string, change ticket.StateChange) error {
	if change.To != "" {
		return nil
	}
	return tr.IssueTracker.SetState(ctx, key, change)
}

// subIssuesGitHub is a fake GitHub holding the sub-issues of acme/widgets#7. A POST to the issues creates the next
// number from 20 with id 1000 above it; a POST to #7's sub_issues adds the issue with that id. It records each request.
type subIssuesGitHub struct {
	mu       sync.Mutex
	subs     []map[string]any
	created  map[int64]map[string]any
	next     int
	requests []prRequest
	// link is the Link header of the sub-issues list, naming a next page when the issue has more than one page.
	link string
	// refuseLink, when set, is the status and indented JSON message GitHub answers a POST to #7's sub_issues with.
	refuseLink *githubRefusal
	// blockedBy are the ids of the issues each issue, by its path, is marked blocked by; others are issues by id that
	// are not sub-issues of #7, which a blocker may be.
	blockedBy map[string][]string
	others    map[string]map[string]any
	// failBlockers answers each GET of an issue's blocked_by with a 500.
	failBlockers bool
	// refuseLinks, when above 0, is how many POSTs to #7's sub_issues refuseLink refuses before the rest are
	// accepted; 0 has it refuse them all.
	refuseLinks int
	// blockerStates is the state a GET of an issue's blocked_by shows the issue with an id in, as when it changed
	// after the sub-issues list was read.
	blockerStates map[string]string
	// refuseBlocks is how many POSTs to an issue's blocked_by are answered with a 500 before the rest are accepted.
	refuseBlocks int
	// linkRefused has a POST that refuseLink refuses add the issue all the same, as when GitHub's answer was lost.
	linkRefused bool
	// listedFirst, with linkRefused, is put at the head of the list along with the issue, as when another child of
	// the same title was linked meanwhile.
	listedFirst map[string]any
	// closeRefused has a POST that refuseLink refuses close the issue, as when a person closed it before the task was
	// filed again.
	closeRefused bool
	// losesCreate breaks the answer to an issue's creation off after its status, and hidden is how many
	// lists of the repo's issues after a creation leave out the created ones.
	losesCreate bool
	hidden      int
	// newerPulls is how many pull requests, newer than the created issues, the lists show once one is created.
	newerPulls int
	// dropsCreate breaks the answer to the next creation off after its status, and creates nothing.
	dropsCreate bool
	// failsOlder has the lists of issues name a page after #7's, which is answered with a 502.
	failsOlder bool
	// closesCreated creates each issue closed, as when a person closed it right after.
	closesCreated bool
	// linksCreated makes each created issue a sub-issue of #7, as when a person linked it right after.
	linksCreated bool
	// refusesNextCreate refuses to create an issue once one is created.
	refusesNextCreate bool
}

type githubRefusal struct {
	status  int
	message string
}

func newSubIssuesGitHub(existing ...string) *subIssuesGitHub {
	g := &subIssuesGitHub{
		created: map[int64]map[string]any{}, next: 20,
		blockedBy: map[string][]string{}, others: map[string]map[string]any{},
	}
	for i, title := range existing {
		g.subs = append(g.subs, map[string]any{"number": 8 + i, "id": 1008 + i, "title": title, "state": "open"})
	}
	return g
}

// listIssues answers a page of 100 of the newer pull requests, the created issues and #7, newest first.
func (g *subIssuesGitHub) listIssues(w http.ResponseWriter, r *http.Request) {
	entries := []map[string]any{}
	if len(g.created) > 0 {
		for i := range g.newerPulls {
			number := 1000 + g.newerPulls - i
			entries = append(entries, map[string]any{
				"number": number, "id": 9000 + number, "state": "open", "pull_request": map[string]any{"url": "x"},
			})
		}
		if g.hidden--; g.hidden < 0 {
			for _, id := range slices.Backward(slices.Sorted(maps.Keys(g.created))) {
				entries = append(entries, g.created[id])
			}
		}
	}
	entries = append(entries, map[string]any{"number": 7, "id": 1007, "state": "open"})
	if state := r.URL.Query().Get("state"); state != "all" {
		entries = slices.DeleteFunc(entries, func(entry map[string]any) bool { return entry["state"] != state })
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	first := min(100*max(page-1, 0), len(entries))
	last := min(first+100, len(entries))
	if g.failsOlder && first == len(entries) {
		http.Error(w, `{"message":"bad gateway"}`, http.StatusBadGateway)
		return
	}
	if last < len(entries) || g.failsOlder {
		w.Header().Set("Link", fmt.Sprintf(`<http://%s%s?page=%d>; rel="next"`, r.Host, r.URL.Path, max(page, 1)+1))
	}
	_ = json.NewEncoder(w).Encode(entries[first:last])
}

func (g *subIssuesGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.requests = append(g.requests, prRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(body)})
	var in map[string]any
	_ = json.Unmarshal(body, &in)
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/widgets/issues/7/sub_issues":
		if g.link != "" {
			w.Header().Set("Link", g.link)
		}
		_ = json.NewEncoder(w).Encode(append([]map[string]any{}, g.subs...))
	case r.Method == http.MethodPost && r.URL.Path == "/graphql":
		_, _ = w.Write([]byte(`{"data":{"viewer":{"login":"factory-bot"}}}`))
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/widgets/issues":
		g.listIssues(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/widgets/issues" && g.dropsCreate:
		g.dropsCreate = false
		w.WriteHeader(http.StatusCreated)
		_ = http.NewResponseController(w).Flush()
		panic(http.ErrAbortHandler)
	case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/widgets/issues" && g.refusesNextCreate && len(g.created) > 0:
		http.Error(w, `{"message":"Validation Failed"}`, http.StatusUnprocessableEntity)
	case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/widgets/issues":
		issue := map[string]any{
			"number": g.next, "id": 1000 + g.next, "title": in["title"], "state": "open",
			"body": in["body"], "user": map[string]any{"login": "factory-bot"},
		}
		if g.closesCreated {
			issue["state"] = "closed"
		}
		g.created[int64(1000+g.next)] = issue
		if g.linksCreated {
			g.subs = append(g.subs, issue)
		}
		g.next++
		if g.losesCreate {
			w.WriteHeader(http.StatusCreated)
			_ = http.NewResponseController(w).Flush()
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(issue)
	case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/widgets/issues/7/sub_issues" && g.refuseLink != nil:
		refusal := g.refuseLink
		if id, ok := in["sub_issue_id"].(float64); ok && g.linkRefused {
			g.subs = append(g.subs, g.created[int64(id)])
			if g.listedFirst != nil {
				g.subs = append([]map[string]any{g.listedFirst}, g.subs...)
			}
		}
		if id, ok := in["sub_issue_id"].(float64); ok && g.closeRefused {
			g.created[int64(id)]["state"] = "closed"
		}
		if g.refuseLinks--; g.refuseLinks == 0 {
			g.refuseLink = nil
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(refusal.status)
		body, _ := json.MarshalIndent(map[string]string{"message": refusal.message}, "", "  ")
		_, _ = w.Write(body)
	case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/widgets/issues/7/sub_issues":
		id, ok := in["sub_issue_id"].(float64)
		if !ok {
			http.Error(w, "sub_issue_id is not a number", http.StatusUnprocessableEntity)
			return
		}
		g.subs = append(g.subs, g.created[int64(id)])
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{}`))
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/dependencies/blocked_by") && g.refuseBlocks > 0:
		g.refuseBlocks--
		http.Error(w, `{"message":"Server Error"}`, http.StatusInternalServerError)
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/dependencies/blocked_by"):
		issue := strings.TrimSuffix(r.URL.Path, "/dependencies/blocked_by")
		g.blockedBy[issue] = append(g.blockedBy[issue], fmt.Sprint(in["issue_id"]))
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{}`))
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/dependencies/blocked_by") && g.failBlockers:
		http.Error(w, `{"message":"Server Error"}`, http.StatusInternalServerError)
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/dependencies/blocked_by"):
		blockers := []map[string]any{}
		for _, id := range g.blockedBy[strings.TrimSuffix(r.URL.Path, "/dependencies/blocked_by")] {
			issue := g.issueWithID(id)
			if issue == nil {
				continue
			}
			if state, ok := g.blockerStates[id]; ok {
				issue = maps.Clone(issue)
				issue["state"] = state
			}
			blockers = append(blockers, issue)
		}
		_ = json.NewEncoder(w).Encode(blockers)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/repos/acme/widgets/issues/") &&
		g.createdNumbered(r.URL.Path) != nil:
		_ = json.NewEncoder(w).Encode(g.createdNumbered(r.URL.Path))
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/comments"):
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":1}`))
	case r.Method == http.MethodPatch && strings.Contains(r.URL.Path, "/issues/"):
		n, _ := strconv.Atoi(r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:])
		for _, sub := range g.subs {
			if sub["number"] == n {
				sub["state"], sub["state_reason"] = in["state"], in["state_reason"]
			}
		}
		_, _ = w.Write([]byte(`{}`))
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/labels"):
		n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/repos/acme/widgets/issues/"), "/labels"))
		labels, _ := in["labels"].([]any)
		for _, l := range labels {
			g.addLabel(n, fmt.Sprint(l))
		}
		_, _ = w.Write([]byte(`[]`))
	case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/labels/"):
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

// createdNumbered is the created issue whose number ends path, nil when there is none.
func (g *subIssuesGitHub) createdNumbered(path string) map[string]any {
	n, err := strconv.Atoi(strings.TrimPrefix(path, "/repos/acme/widgets/issues/"))
	if err != nil {
		return nil
	}
	return g.created[int64(1000+n)]
}

// block marks acme/widgets#n blocked by the issues with ids, as a POST to its blocked_by does.
func (g *subIssuesGitHub) block(n int, ids ...int) {
	issue := "/repos/acme/widgets/issues/" + strconv.Itoa(n)
	for _, id := range ids {
		g.blockedBy[issue] = append(g.blockedBy[issue], strconv.Itoa(id))
	}
}

// issueWithID is the sub-issue, created issue or other issue with id as it is now, nil when there is none.
func (g *subIssuesGitHub) issueWithID(id string) map[string]any {
	for _, sub := range g.subs {
		if fmt.Sprint(sub["id"]) == id {
			return sub
		}
	}
	for _, issue := range g.created {
		if fmt.Sprint(issue["id"]) == id {
			return issue
		}
	}
	return g.others[id]
}

// blockerReads is the number of GETs of an issue's blocked_by.
func (g *subIssuesGitHub) blockerReads() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, r := range g.requests {
		if r.Method == http.MethodGet && strings.HasSuffix(r.Path, "/dependencies/blocked_by") {
			n++
		}
	}
	return n
}

// addLabel puts label on sub-issue n, which the sub-issues list then shows; a label on any other issue is not kept.
func (g *subIssuesGitHub) addLabel(n int, label string) {
	for _, sub := range g.subs {
		if sub["number"] != n {
			continue
		}
		labels, _ := sub["labels"].([]map[string]any)
		sub["labels"] = append(labels, map[string]any{"name": label})
	}
}

// labelsOf is the names of the labels sub-issue n carries, as the sub-issues list shows them.
func (g *subIssuesGitHub) labelsOf(n int) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var names []string
	for _, sub := range g.subs {
		if sub["number"] != n {
			continue
		}
		labels, _ := sub["labels"].([]map[string]any)
		for _, l := range labels {
			names = append(names, fmt.Sprint(l["name"]))
		}
	}
	return names
}

// writes are the requests that change GitHub: every one but a GET.
func (g *subIssuesGitHub) writes() []prRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	var writes []prRequest
	for _, r := range g.requests {
		if r.Method != http.MethodGet {
			writes = append(writes, r)
		}
	}
	return writes
}

func (g *subIssuesGitHub) posts() []prRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	var posts []prRequest
	for _, r := range g.requests {
		if r.Method == http.MethodPost {
			posts = append(posts, r)
		}
	}
	return posts
}

// planFixture is a fixture whose station plans: it lists create_subissue and no tool that writes code, reading gh.
