package gateway

import (
	"fmt"
	"net/http"
	"strings"
)

// who is which callers may use an endpoint; its zero value lets none and stops the gateway at start.
type who uint8

const (
	// byEngine is the engine, with the gateway's key as a bearer token.
	byEngine who = 1 << iota
	// byRun is a run, with its id and RunKey.
	byRun
	// byRunner is the runner itself, with RunnerAuthorization, for the fetches no run makes.
	byRunner
)

func (w who) allows(caller who) bool { return w&caller != 0 }

// endpoint is one thing the gateway answers: its method and pattern as http.ServeMux takes them, the service git's
// info/refs names in its query ("" for any other endpoint), who may use it, and its handler.
type endpoint struct {
	pattern string
	service string
	who     who
	handle  http.HandlerFunc
}

// endpoints are every endpoint the gateway answers. The engine alone reads tickets, issues and PRs for scheduling and
// waiting, sets labels, closes and reopens issues, reads logins and grants runs; what a run's tools do is open to runs
// too, and git's copies to runs alone, but for the runner's own fetches.
func (s *Server) endpoints() []endpoint {
	const repo = "/gateway/v1/repos/{owner}/{repo}"
	const git = GitPrefix + "{owner}/{repo}"
	both := byEngine | byRun
	return []endpoint{
		{pattern: "GET " + repo + "/pulls/{number}", who: byEngine, handle: s.pullRequest},
		{pattern: "GET " + repo + "/pulls", who: byEngine, handle: s.listOpenPullRequests},
		{pattern: "POST " + repo + "/pulls", who: both, handle: s.openPullRequest},
		{pattern: "GET " + repo + "/commits/{sha}/checks", who: byEngine, handle: s.checks},
		{pattern: "GET " + repo + "/default-branch", who: both, handle: s.defaultBranch},
		{pattern: "GET " + repo + "/branch-pull", who: byEngine, handle: s.findPullRequest},
		{pattern: "GET " + repo + "/file", who: both, handle: s.fileAt},
		{pattern: "GET " + repo + "/compare", who: both, handle: s.compareDiff},
		{pattern: "GET " + repo + "/commits/{sha}/tree", who: both, handle: s.commitTree},
		{pattern: "GET " + repo + "/pulls/{number}/review-threads", who: byEngine, handle: s.reviewThreads},
		{pattern: "GET " + repo + "/pulls/{number}/reviews", who: byEngine, handle: s.reviews},
		{pattern: "POST " + repo + "/pulls/{number}/reviews", who: both, handle: s.createReview},
		{pattern: "GET " + repo + "/pulls/{number}/files", who: both, handle: s.pullRequestFiles},
		{pattern: "PUT " + repo + "/pulls/{number}/merge", who: byEngine, handle: s.mergePullRequest},
		{pattern: "PUT " + repo + "/pulls/{number}/update-branch", who: byEngine, handle: s.updatePullRequestBranch},
		{pattern: "POST " + repo + "/issues/{number}/comments", who: both, handle: s.createComment},
		{pattern: "GET " + repo + "/open-issues", who: byEngine, handle: s.listOpenIssues},
		{pattern: "GET " + repo + "/issues", who: byEngine, handle: s.listIssues},
		{pattern: "POST " + repo + "/issues", who: both, handle: s.createIssue},
		{pattern: "GET " + repo + "/issues/{number}", who: byEngine, handle: s.issue},
		{pattern: "GET " + repo + "/issues/{number}/label-adders", who: byEngine, handle: s.labelAdders},
		{pattern: "POST " + repo + "/issues/{number}/labels", who: byEngine, handle: s.addLabels},
		{pattern: "DELETE " + repo + "/issues/{number}/labels/{label}", who: byEngine, handle: s.removeLabel},
		{pattern: "GET " + repo + "/issues/{number}/sub-issues", who: byEngine, handle: s.listSubIssues},
		{pattern: "POST " + repo + "/issues/{number}/sub-issues", who: both, handle: s.addSubIssue},
		{pattern: "GET " + repo + "/issues/{number}/blocked-by", who: byEngine, handle: s.listBlockedBy},
		{pattern: "POST " + repo + "/issues/{number}/blocked-by", who: both, handle: s.addBlockedBy},
		{pattern: "POST " + repo + "/issues/{number}/close", who: byEngine, handle: s.closeIssue},
		{pattern: "POST " + repo + "/issues/{number}/reopen", who: byEngine, handle: s.reopenIssue},
		{pattern: "GET /gateway/v1/review-threads/{thread}/comments", who: both, handle: s.reviewThreadComments},
		{pattern: "POST /gateway/v1/review-threads/{thread}/replies", who: both, handle: s.replyToReviewThread},
		{pattern: "POST /gateway/v1/review-threads/{thread}/resolve", who: both, handle: s.resolveReviewThread},
		{pattern: "PUT /gateway/v1/runs/{run}/grant", who: byEngine, handle: s.grantRun},
		{pattern: "DELETE /gateway/v1/runs/{run}/grant", who: byEngine, handle: s.endRun},
		{pattern: "GET /gateway/v1/login", who: byEngine, handle: s.login},
		{pattern: "POST /gateway/v1/login/current", who: byEngine, handle: s.currentLogin},
		{pattern: "GET /gateway/v1/login/identity", who: byEngine, handle: s.identityLogin},
		{pattern: "GET /gateway/v1/login/kept-identity", who: byEngine, handle: s.keptIdentityLogin},
		{pattern: "GET " + git + "/info/refs", service: "git-upload-pack", who: byRun | byRunner, handle: s.serveCopies},
		{pattern: "POST " + git + "/git-upload-pack", who: byRun | byRunner, handle: s.serveCopies},
		{pattern: "GET " + git + "/info/refs", service: "git-receive-pack", who: byRun, handle: s.serveCopies},
		{pattern: "POST " + git + "/git-receive-pack", who: byRun, handle: s.serveCopies},
	}
}

// routes are a server's endpoints by pattern, then by service.
type routes map[string]map[string]endpoint

// route is the endpoint mux matches r to, or false for none.
func (rs routes) route(mux *http.ServeMux, r *http.Request) (endpoint, bool) {
	_, pattern := mux.Handler(r)
	return pick(rs[pattern], r)
}

// pick is the endpoint of byService for the service r names, or the one for any service.
func pick(byService map[string]endpoint, r *http.Request) (endpoint, bool) {
	if e, ok := byService[r.URL.Query().Get("service")]; ok {
		return e, true
	}
	e, ok := byService[""]
	return e, ok
}

// serveEndpoints is the mux and routes of list, or an error naming the first endpoint that says no one may use it.
// Each endpoint answers 400 to a request whose owner or repo is no GitHub name: the github package puts both into its
// URLs as they are, so a "?" or "/" in one would reach another endpoint.
func (s *Server) serveEndpoints(list []endpoint) (*http.ServeMux, routes, error) {
	rs := routes{}
	for _, e := range list {
		if e.who == 0 {
			return nil, nil, fmt.Errorf("the gateway's endpoint %s (service %q) does not say who may use it",
				e.pattern, e.service)
		}
		if rs[e.pattern] == nil {
			rs[e.pattern] = map[string]endpoint{}
		}
		if _, ok := rs[e.pattern][e.service]; ok {
			return nil, nil, fmt.Errorf("the gateway's endpoint %s (service %q) is listed twice", e.pattern, e.service)
		}
		rs[e.pattern][e.service] = e
	}
	mux := http.NewServeMux()
	for pattern, byService := range rs {
		checkNames := strings.Contains(pattern, "{owner}")
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if checkNames && (!isGitHubName(r.PathValue("owner")) || !isGitHubName(r.PathValue("repo"))) {
				s.writeError(w, errorWire{Kind: kindBadRequest, Message: "the repository is not a GitHub owner/repo"})
				return
			}
			e, ok := pick(byService, r)
			if !ok {
				http.NotFound(w, r)
				return
			}
			e.handle(w, r)
		})
	}
	return mux, rs, nil
}
