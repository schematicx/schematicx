package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// mergingGitHub is a fake GitHub for acme/widgets, whose default branch main has a .factory/repo.yaml letting the
// factory merge without review. It lists issue 7, labelled factory:minimal and ready, with no sub-issues, takes any
// change of its labels and its closing, opens PR #5 from the branch a
// POST names, at the commit origin has for it, with no checks, reviews or threads, counting each opening, and merges
// PR #5 on a PUT of its merge, recording each. Any other request is answered 404 and recorded as unknown.
type mergingGitHub struct {
	// origin is the bare repository the gateway pushes the work item's branch to.
	origin  string
	mu      sync.Mutex
	pull    map[string]any
	opened  int
	merges  []map[string]string
	unknown []string
}

func (g *mergingGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if serveTokensLoginAndLabelEvents(w, r) {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	path := r.URL.Path
	switch {
	case r.Method == http.MethodGet && path == "/repos/acme/widgets/issues":
		if r.URL.Query().Get("labels") != "factory:minimal" {
			_, _ = io.WriteString(w, "[]")
			return
		}
		_, _ = io.WriteString(w, `[{"number":7,"title":"Add a widget","body":"Please","created_at":"2026-12-01T10:00:00Z",`+
			`"user":{"login":"octo"},"labels":[{"name":"factory:minimal"},{"name":"ready"}]}]`)
	case path == "/repos/acme/widgets/issues/7/labels" || strings.HasPrefix(path, "/repos/acme/widgets/issues/7/labels/"):
		_, _ = io.WriteString(w, "[]")
	case r.Method == http.MethodPatch && path == "/repos/acme/widgets/issues/7":
		_, _ = io.WriteString(w, `{"number":7,"state":"closed"}`)
	case r.Method == http.MethodGet && path == "/repos/acme/widgets/issues/7/sub_issues":
		_, _ = io.WriteString(w, "[]")
	case r.Method == http.MethodGet && path == "/repos/acme/widgets":
		_, _ = io.WriteString(w, `{"default_branch":"main"}`)
	case r.Method == http.MethodGet && path == "/repos/acme/widgets/contents/.factory/repo.yaml":
		_, _ = io.WriteString(w, "merge: factory\nreview: none\n")
	case r.Method == http.MethodGet && path == "/repos/acme/widgets/pulls":
		g.encode(w, g.pulls())
	case r.Method == http.MethodPost && path == "/repos/acme/widgets/pulls":
		var body struct {
			Title string `json:"title"`
			Head  string `json:"head"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		head := g.originCommit(r.Context(), body.Head)
		g.opened++
		g.pull = map[string]any{
			"number": 5, "html_url": "https://github.com/acme/widgets/pull/5", "state": "open", "title": body.Title,
			"head": map[string]any{"sha": head, "ref": body.Head}, "base": map[string]any{"sha": g.originCommit(r.Context(), "main")},
			"mergeable": true, "mergeable_state": "clean", "changed_files": 1, "additions": 1, "deletions": 0,
			"user": map[string]any{"login": "factory-bot"},
		}
		w.WriteHeader(http.StatusCreated)
		g.encode(w, g.pull)
	case r.Method == http.MethodGet && path == "/repos/acme/widgets/pulls/5" && g.pull != nil:
		g.encode(w, g.pull)
	case r.Method == http.MethodGet && path == "/repos/acme/widgets/pulls/5/files":
		_, _ = io.WriteString(w, `[{"filename":"widget.txt","status":"added","additions":1,"deletions":0}]`)
	case r.Method == http.MethodGet && path == "/repos/acme/widgets/pulls/5/reviews":
		_, _ = io.WriteString(w, "[]")
	case r.Method == http.MethodGet && path == "/repos/acme/widgets/issues/5/comments":
		_, _ = io.WriteString(w, "[]")
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/check-runs"):
		_, _ = io.WriteString(w, `{"total_count":0,"check_runs":[]}`)
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/status"):
		_, _ = io.WriteString(w, `{"state":"success","statuses":[]}`)
	case r.Method == http.MethodPut && path == "/repos/acme/widgets/pulls/5/merge" && g.pull != nil:
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		g.merges = append(g.merges, body)
		g.pull["state"], g.pull["merged_at"] = "closed", "2026-12-01T11:00:00Z"
		_, _ = io.WriteString(w, `{"merged":true,"message":"Pull Request successfully merged","sha":"merged1"}`)
	default:
		g.unknown = append(g.unknown, r.Method+" "+r.URL.String())
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
	}
}

// pulls is PR #5 once it is open, else none.
func (g *mergingGitHub) pulls() []map[string]any {
	if g.pull == nil {
		return []map[string]any{}
	}
	return []map[string]any{g.pull}
}

func (g *mergingGitHub) encode(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// originCommit is the commit origin's branch points at, "" when origin has no such branch.
func (g *mergingGitHub) originCommit(ctx context.Context, branch string) string {
	out, err := exec.CommandContext(ctx, "git", "-C", g.origin, "rev-parse", "--verify", "--quiet",
		"refs/heads/"+branch).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// recorded are the bodies of the merges asked for and the requests the fake did not know.
func (g *mergingGitHub) recorded() (merges []map[string]string, unknown []string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]map[string]string(nil), g.merges...), append([]string(nil), g.unknown...)
}

// openedPulls is how many times PR #5 was opened.
func (g *mergingGitHub) openedPulls() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.opened
}

// headCommit is the head commit of PR #5, "" while it is not open.
func (g *mergingGitHub) headCommit() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pull == nil {
		return ""
	}
	head, _ := g.pull["head"].(map[string]any)
	sha, _ := head["sha"].(string)
	return sha
}

// gatewayListenerWatch passes the requests that reach the gateway's listener to its handler, except one for the
// engine's gateway API under /gateway/v1/, which fails the test and is answered 403. It counts both kinds.
type gatewayListenerWatch struct {
	t                *testing.T
	engineAPI, gitIn atomic.Int64
}

func (l *gatewayListenerWatch) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/gateway/v1/") {
			l.engineAPI.Add(1)
			l.t.Errorf("the gateway's listener got %s %s; want the engine's calls to arrive as jobs only", r.Method,
				r.URL.Path)
			http.Error(w, "the engine's gateway API is not served on the listener", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/git/") {
			l.gitIn.Add(1)
		}
		next.ServeHTTP(w, r)
	})
}
