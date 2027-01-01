package gateway

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// who is which callers may use an endpoint; its zero value lets none and stops the gateway at start.
type who uint8

const (
	// byEngine is the engine, with the gateway's key as a bearer token.
	byEngine who = 1 << iota
	// byRun is the engine acting in a run's name, with the gateway's key and the run's id in RunHeader.
	byRun
	// byRunGit is a run's git, with the run's id and its RunKey, which the agent holds.
	byRunGit
	// byRunner is the runner itself, with RunnerAuthorization, for the fetches no run makes.
	byRunner
	// byReader is a read grant that is no run's (Copies.GrantRead), which may fetch its one repo.
	byReader
)

func (w who) allows(caller who) bool { return w&caller != 0 }

// scope is what of a run's grant an endpoint's request must stay in, beyond its repo, for a run to use it with a tool.
type scope uint16

const (
	// onPR is a {number} that is the grant's PR or one the run opened or found on its branch.
	onPR scope = 1 << iota
	// onTicket is a {number} that is the grant's issue.
	onTicket
	// onListed is a {number} that is a sub-issue of the grant's issue the gateway listed for the run.
	onListed
	// onCreated is a {number} that is an issue the run created.
	onCreated
	// onHead is a body whose head is the grant's branch.
	onHead
	// onBranch is a query whose owner is the grant's repo's and whose branch is the grant's branch.
	onBranch
	// onThread is a {thread} the gateway answered the run among its PR's review threads.
	onThread
	// postsAs is a request that names the grant's identity, or none when the grant names none. A request of a scope
	// without it names no identity.
	postsAs
	// withCreatedID is a body whose id is GitHub's id of an issue the run created.
	withCreatedID
	// withListedID is a body whose id is GitHub's id of a sub-issue of the grant's issue the gateway listed for the run.
	withListedID
)

// numbers are the scopes that name a {number}; a request in any one of an access's stays in it.
const numbers = onPR | onTicket | onListed | onCreated

// access is a station tool that lets a run use an endpoint, and what of the grant its request must then stay in.
type access struct {
	tool  string
	scope scope
}

// anyOf lets each of tools use an endpoint within sc.
func anyOf(sc scope, tools ...string) []access {
	list := make([]access, len(tools))
	for i, tool := range tools {
		list[i] = access{tool: tool, scope: sc}
	}
	return list
}

// endpoint is one thing the gateway answers: its method and pattern as http.ServeMux takes them, the service git's
// info/refs names in its query ("" for any other endpoint), who may use it, and its handler. For a run, by are the
// station tools that cover it, one of which its grant must hold, each with what of the grant it must stay in.
type endpoint struct {
	pattern string
	service string
	who     who
	by      []access
	handle  http.HandlerFunc
}

// The station tools, as the engine names them, whose GitHub actions runs take through the gateway.
const (
	toolOpenPR         = "open_pr"
	toolPushBranch     = "push_branch"
	toolReadPR         = "read_pr"
	toolCommentPR      = "comment_pr"
	toolReviewPR       = "review_pr"
	toolAnswerThread   = "answer_thread"
	toolMergePR        = "merge_pr"
	toolListIssues     = "list_issues"
	toolSpawn          = "spawn"
	toolCreateSubissue = "create_subissue"
	toolListSubissues  = "list_subissues"
	toolStartSubissue  = "start_subissue"
	toolMergeSubissue  = "merge_subissue"
	toolSkipSubissue   = "skip_subissue"
)

// subissueTools are the tools that read the sub-issues of the work item's issue.
var subissueTools = []string{
	toolCreateSubissue, toolListSubissues, toolStartSubissue, toolMergeSubissue, toolSkipSubissue, toolSpawn,
}

// endpoints are every endpoint the gateway answers. The engine alone reads tickets, issues, Jira and PRs for scheduling and
// waiting, sets labels, closes and reopens issues, reads logins and grants runs; what a run's tools do is open to runs
// too, in a run's name, each within the tools and scope its grant covers, and git's copies to a run's git key alone,
// but for the fetches of the runner's own key and of read grants.
func (s *Server) endpoints() []endpoint {
	const repo = "/gateway/v1/repos/{owner}/{repo}"
	const git = GitPrefix + "{owner}/{repo}"
	both := byEngine | byRun
	prReaders := anyOf(onPR, toolReadPR, toolCommentPR, toolReviewPR, toolAnswerThread, toolMergePR)
	return []endpoint{
		{pattern: "GET " + repo + "/pulls/{number}", who: both, by: prReaders, handle: s.pullRequest},
		{pattern: "GET " + repo + "/pulls", who: byEngine, handle: s.listOpenPullRequests},
		{
			pattern: "POST " + repo + "/pulls", who: both, by: anyOf(onHead, toolOpenPR),
			handle: s.openPullRequest,
		},
		{pattern: "GET " + repo + "/commits/{sha}/checks", who: byEngine, handle: s.checks},
		{
			pattern: "GET " + repo + "/commits/{sha}/failed-checks", who: both, by: anyOf(0, toolReadPR),
			handle: s.failedChecks,
		},
		{pattern: "GET " + repo + "/default-branch", who: both, by: anyOf(0, toolMergePR), handle: s.defaultBranch},
		{pattern: "GET " + repo + "/origin-head", who: byEngine, handle: s.originHead},
		{
			pattern: "GET " + repo + "/branch-pull", who: both, by: anyOf(onBranch, toolOpenPR, toolPushBranch),
			handle: s.findPullRequest,
		},
		{pattern: "GET " + repo + "/file", who: both, by: anyOf(0, toolMergePR), handle: s.fileAt},
		{
			pattern: "GET " + repo + "/compare", who: both, by: anyOf(0, toolReadPR, toolReviewPR),
			handle: s.compareDiff,
		},
		{pattern: "GET " + repo + "/commits/{sha}/tree", who: byEngine, handle: s.commitTree},
		{
			pattern: "GET " + repo + "/pulls/{number}/review-threads", who: both,
			by: anyOf(onPR, toolReadPR, toolAnswerThread), handle: s.reviewThreads,
		},
		{
			pattern: "GET " + repo + "/pulls/{number}/reviews", who: both,
			by: anyOf(onPR, toolReadPR, toolReviewPR, toolMergePR), handle: s.reviews,
		},
		{
			pattern: "GET " + repo + "/pulls/{number}/conversation", who: both,
			by: anyOf(onPR, toolReadPR, toolCommentPR), handle: s.conversation,
		},
		{
			pattern: "POST " + repo + "/pulls/{number}/reviews", who: both, by: anyOf(onPR|postsAs, toolReviewPR),
			handle: s.createReview,
		},
		{
			pattern: "GET " + repo + "/pulls/{number}/files", who: both, by: anyOf(onPR, toolMergePR),
			handle: s.pullRequestFiles,
		},
		{
			pattern: "PUT " + repo + "/pulls/{number}/merge", who: both, by: anyOf(onPR, toolMergePR),
			handle: s.mergePullRequest,
		},
		{
			pattern: "PUT " + repo + "/pulls/{number}/update-branch", who: both, by: anyOf(onPR, toolMergePR),
			handle: s.updatePullRequestBranch,
		},
		{
			pattern: "POST " + repo + "/issues/{number}/comments", who: both,
			by: slices.Concat(anyOf(onPR|postsAs, toolCommentPR), anyOf(onListed, toolSkipSubissue)), handle: s.createComment,
		},
		{pattern: "GET " + repo + "/open-issues", who: byEngine, handle: s.listOpenIssues},
		{
			pattern: "GET " + repo + "/issues", who: both, by: anyOf(0, toolListIssues),
			handle: s.listIssues,
		},
		{
			pattern: "GET " + repo + "/newest-entries", who: both, by: anyOf(0, toolCreateSubissue),
			handle: s.newestEntries,
		},
		{
			pattern: "POST " + repo + "/issues", who: both, by: anyOf(0, toolCreateSubissue),
			handle: s.createIssue,
		},
		{pattern: "GET " + repo + "/issues/{number}", who: byEngine, handle: s.issue},
		{pattern: "GET " + repo + "/issues/{number}/label-adders", who: byEngine, handle: s.labelAdders},
		{pattern: "POST " + repo + "/issues/{number}/labels", who: byEngine, handle: s.addLabels},
		{pattern: "DELETE " + repo + "/issues/{number}/labels/{label}", who: byEngine, handle: s.removeLabel},
		{
			pattern: "GET " + repo + "/issues/{number}/sub-issues", who: both, by: anyOf(onTicket, subissueTools...),
			handle: s.listSubIssues,
		},
		{
			pattern: "POST " + repo + "/issues/{number}/sub-issues", who: both,
			by: anyOf(onTicket|withCreatedID, toolCreateSubissue), handle: s.addSubIssue,
		},
		{
			pattern: "GET " + repo + "/issues/{number}/blocked-by", who: both,
			by: anyOf(onListed, toolListSubissues, toolStartSubissue), handle: s.listBlockedBy,
		},
		{
			pattern: "POST " + repo + "/issues/{number}/blocked-by", who: both,
			by: anyOf(onCreated|withListedID, toolCreateSubissue), handle: s.addBlockedBy,
		},
		{pattern: "POST " + repo + "/issues/{number}/close", who: byEngine, handle: s.closeIssue},
		{pattern: "POST " + repo + "/issues/{number}/reopen", who: byEngine, handle: s.reopenIssue},
		{
			pattern: "GET /gateway/v1/review-threads/{thread}/comments", who: both,
			by: anyOf(onThread, toolAnswerThread), handle: s.reviewThreadComments,
		},
		{
			pattern: "POST /gateway/v1/review-threads/{thread}/replies", who: both,
			by: anyOf(onThread|postsAs, toolAnswerThread), handle: s.replyToReviewThread,
		},
		{
			pattern: "POST /gateway/v1/review-threads/{thread}/resolve", who: both,
			by: anyOf(onThread|postsAs, toolAnswerThread), handle: s.resolveReviewThread,
		},
		{pattern: "PUT /gateway/v1/runs/{run}/grant", who: byEngine, handle: s.grantRun},
		{pattern: "DELETE /gateway/v1/runs/{run}/grant", who: byEngine, handle: s.endRun},
		{pattern: "DELETE /gateway/v1/runs/grants", who: byEngine, handle: s.endAllRuns},
		{pattern: "PUT /gateway/v1/reads", who: byEngine, handle: s.grantRead},
		{pattern: "DELETE /gateway/v1/reads/{id}", who: byEngine, handle: s.endRead},
		{pattern: "POST /gateway/v1/runs/{run}/push", who: byEngine, handle: s.pushRun},
		{pattern: "GET /gateway/v1/runs/{run}/tool", who: byEngine, handle: s.allowsRunTool},
		{pattern: "GET /gateway/v1/login", who: byEngine, handle: s.login},
		{pattern: "POST /gateway/v1/login/current", who: byEngine, handle: s.currentLogin},
		{pattern: "GET /gateway/v1/login/identity", who: byEngine, handle: s.identityLogin},
		{pattern: "GET /gateway/v1/login/kept-identity", who: byEngine, handle: s.keptIdentityLogin},
		{pattern: "GET " + jiraPrefix + "/search", who: byEngine, handle: s.jiraSearch},
		{pattern: "GET " + jiraPrefix + "/issues/{key}", who: byEngine, handle: s.jiraIssue},
		{pattern: "GET " + jiraPrefix + "/issues/{key}/changelog", who: byEngine, handle: s.jiraChangelog},
		{pattern: "GET " + jiraPrefix + "/issues/{key}/transitions", who: byEngine, handle: s.jiraTransitions},
		{pattern: "POST " + jiraPrefix + "/issues/{key}/transitions", who: byEngine, handle: s.jiraTransition},
		{pattern: "GET " + jiraPrefix + "/issues/{key}/comments", who: byEngine, handle: s.jiraComments},
		{pattern: "POST " + jiraPrefix + "/issues/{key}/comments", who: byEngine, handle: s.jiraComment},
		{pattern: "GET " + jiraPrefix + "/myself", who: byEngine, handle: s.jiraMyself},
		{pattern: "GET " + jiraPrefix + "/projects/{project}/issuetypes", who: byEngine, handle: s.jiraIssueTypes},
		{pattern: "POST " + jiraPrefix + "/issues", who: byEngine, handle: s.jiraCreateIssue},
		{pattern: "POST " + jiraPrefix + "/issues/{key}/blockers", who: byEngine, handle: s.jiraAddBlocker},
		{
			pattern: "GET " + git + "/info/refs", service: "git-upload-pack", who: byRunGit | byRunner | byReader,
			handle: s.serveCopies,
		},
		{pattern: "POST " + git + "/git-upload-pack", who: byRunGit | byRunner | byReader, handle: s.serveCopies},
		{pattern: "GET " + git + "/info/refs", service: "git-receive-pack", who: byRunGit, handle: s.serveCopies},
		{pattern: "POST " + git + "/git-receive-pack", who: byRunGit, handle: s.serveCopies},
	}
}

// isGit reports whether pattern is one of git's copies, which check a run's grant themselves.
func isGit(pattern string) bool {
	_, path, _ := strings.Cut(pattern, " ")
	return strings.HasPrefix(path, GitPrefix)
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

// serveEndpoints is the mux and routes of list, or an error naming the first endpoint that says no one may use it, or
// that lets runs act on GitHub without naming a tool that covers it. Each endpoint answers 400 to a request whose
// owner or repo is no GitHub name: the github package puts both into its URLs as they are, so a "?" or "/" in one
// would reach another endpoint. A run's request that its grant does not cover is refused there, before its handler.
func (s *Server) serveEndpoints(list []endpoint) (*http.ServeMux, routes, error) {
	rs := routes{}
	for _, e := range list {
		if e.who == 0 {
			return nil, nil, fmt.Errorf("the gateway's endpoint %s (service %q) does not say who may use it",
				e.pattern, e.service)
		}
		if e.who.allows(byRun) && !isGit(e.pattern) && len(e.by) == 0 {
			return nil, nil, fmt.Errorf("the gateway's endpoint %s lets runs in but names no tool that covers it",
				e.pattern)
		}
		if isGit(e.pattern) && e.who.allows(byEngine|byRun) || !isGit(e.pattern) && e.who.allows(byRunGit|byRunner|byReader) {
			return nil, nil, fmt.Errorf("the gateway's endpoint %s lets in a key of the other side: git's copies take "+
				"a run's git key, the runner's or a read key, the API the engine's or a run's", e.pattern)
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
			if c, ok := callerOfContext(r); ok && c.who == byRun && !isGit(e.pattern) {
				if s.copies != nil && s.copies.grants.unknown(c.runID) {
					s.refuseUnknownRun(w, r, c.runID)
					return
				}
				if missing := s.notGranted(r, e, c.runID); missing != "" {
					s.refuseRun(w, r, c.runID, missing)
					return
				}
			}
			e.handle(w, r)
		})
	}
	return mux, rs, nil
}
