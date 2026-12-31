package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/schematicx/schematicx/internal/factory"
)

// noLiveGrant is what a run misses whose grant ended, or that was never granted.
const noLiveGrant = "a live grant: the run has ended or was never granted"

// notGranted is what run runID's live grant misses to cover r at e, "" when it covers it: its repo, then one of e's
// tools and what of the grant that tool keeps r in. It reads nothing from GitHub, and leaves r's body to be read again.
func (s *Server) notGranted(r *http.Request, e endpoint, runID int64) string {
	if s.copies == nil {
		return "a live grant: the gateway keeps no grants"
	}
	grant, ok := s.copies.grants.live(runID)
	if !ok {
		return noLiveGrant
	}
	if repo := repoOf(r); repo != "" && grant.Repo == "" {
		return "the repo " + repo + ": its work item has no repo yet"
	}
	if repo := repoOf(r); repo != "" && !strings.EqualFold(repo, grant.Repo) {
		return "the repo " + repo
	}
	var tools []string
	missing := ""
	for _, a := range e.by {
		tools = append(tools, a.tool)
		if !slices.Contains(grant.Tools, a.tool) {
			continue
		}
		m := s.scopeNotGranted(r, a.scope, grant)
		if m == "" {
			return ""
		}
		if missing == "" {
			missing = m
		}
	}
	if missing == "" {
		return "the tool " + strings.Join(tools, " or ")
	}
	return missing
}

// scopeNotGranted is what of grant r misses to stay in sc, "" when it stays in it.
func (s *Server) scopeNotGranted(r *http.Request, sc scope, grant factory.RunGrant) string {
	name := r.Header.Get(identityHeader)
	// Only a post goes out as the grant's identity; every other call keeps the main token.
	switch {
	case sc&postsAs == 0 && name != "":
		return "the identity " + name + ", which only its posts name"
	case name != "" && name != grant.Identity:
		return "the identity " + name
	case sc&postsAs != 0 && name != grant.Identity:
		return "the identity " + grant.Identity + " it posts as, which the request does not name"
	}
	if sc&numbers != 0 {
		if missing := s.numberNotGranted(r, sc, grant); missing != "" {
			return missing
		}
	}
	runID := grant.RunID
	if sc&onThread != 0 {
		thread := r.PathValue("thread")
		if !s.copies.grants.knows(runID, func(reach *runReach) bool { return reach.threads[thread] }) {
			return "the review thread " + thread + ", which is none of its PR's threads it read"
		}
	}
	if sc&onBranch != 0 {
		query := r.URL.Query()
		if owner, _, _ := strings.Cut(grant.Repo, "/"); !strings.EqualFold(query.Get("owner"), owner) {
			return "the owner " + query.Get("owner") + " of the branch"
		}
		if branch := query.Get("branch"); grant.Branch == "" || branch != grant.Branch {
			return "the branch " + branch
		}
	}
	if sc&onHead != 0 {
		if head := headOf(r); grant.Branch == "" || head != grant.Branch {
			return "the branch " + head
		}
	}
	if sc&withCreatedID != 0 {
		id := idOf(r)
		if !s.copies.grants.knows(runID, func(reach *runReach) bool { return reach.createdIDs[id] }) {
			return fmt.Sprintf("the issue of id %d, which it did not create", id)
		}
	}
	if sc&withListedID != 0 {
		id := idOf(r)
		if !s.copies.grants.knows(runID, func(reach *runReach) bool { return reach.listedIDs[id] }) {
			return fmt.Sprintf("the issue of id %d, which is none of its ticket's sub-issues it listed", id)
		}
	}
	return ""
}

// numberNotGranted is what grant misses to cover r's {number} in any of sc's numbers, "" when it covers it.
func (s *Server) numberNotGranted(r *http.Request, sc scope, grant factory.RunGrant) string {
	number, err := strconv.Atoi(r.PathValue("number"))
	if err != nil {
		return "the number " + r.PathValue("number")
	}
	knows := func(what func(*runReach) bool) bool { return s.copies.grants.knows(grant.RunID, what) }
	switch {
	case sc&onPR != 0 && grant.PR != 0 && number == grant.PR:
	case sc&onPR != 0 && knows(func(reach *runReach) bool { return reach.prs[number] }):
	case sc&onTicket != 0 && grant.Issue != 0 && number == grant.Issue:
	case sc&onListed != 0 && knows(func(reach *runReach) bool { return reach.listed[number] }):
	case sc&onCreated != 0 && knows(func(reach *runReach) bool { return reach.created[number] }):
	case sc&onPR != 0:
		return fmt.Sprintf("the PR #%d", number)
	default:
		return fmt.Sprintf("the issue #%d", number)
	}
	return ""
}

// idOf is the id of r's issueIDWire body, 0 when it has none, putting the body back to be read again.
func idOf(r *http.Request) int64 {
	var wire issueIDWire
	if !peekBody(r, &wire) {
		return 0
	}
	return wire.ID
}

// headOf is the head of r's OpenPullRequest body, "" when it has none, putting the body back to be read again.
func headOf(r *http.Request) string {
	var wire openPullRequestWire
	if !peekBody(r, &wire) {
		return ""
	}
	return wire.Head
}

// peekBody decodes r's JSON body into into, reporting whether it could, and puts the body back to be read again.
func peekBody(r *http.Request, into any) bool {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBody))
	r.Body = io.NopCloser(bytes.NewReader(body))
	return err == nil && json.Unmarshal(body, into) == nil
}

// refuseRun answers that run runID's grant misses missing to cover r, and logs it; nothing of r reached GitHub.
func (s *Server) refuseRun(w http.ResponseWriter, r *http.Request, runID int64, missing string) {
	s.logger.Warn("gateway refused an action", "run", runID, "method", r.Method, "path", r.URL.Path,
		"missing", missing)
	s.writeError(w, errorWire{Kind: kindNotGranted, Run: runID, Method: r.Method, Path: r.URL.Path, Message: missing})
}

// refuseUnknownRun answers that the gateway holds no grant for run runID and knows of no end of it, and logs it;
// nothing of r reached GitHub.
func (s *Server) refuseUnknownRun(w http.ResponseWriter, r *http.Request, runID int64) {
	s.logger.Warn("gateway refused an action of an unknown run", "run", runID, "method", r.Method, "path", r.URL.Path)
	s.writeError(w, errorWire{Kind: kindUnknownRun, Run: runID, Method: r.Method, Path: r.URL.Path})
}

// learn adds to the reach of the run that sent r with add; a request of the engine adds nothing.
func (s *Server) learn(r *http.Request, add func(*runReach)) {
	if c, ok := callerOfContext(r); ok && c.who == byRun && s.copies != nil {
		if err := s.copies.grants.learn(c.runID, add); err != nil {
			s.logger.Error("gateway could not keep what a run learnt", "run", c.runID, "path", r.URL.Path, "err", err)
		}
	}
}

// NotGrantedError is the gateway refusing a run's action that its grant does not cover; nothing of it reached GitHub.
type NotGrantedError struct {
	Run          int64
	Method, Path string
	// Missing is what the grant lacks: the tool, the repo, the identity, the PR, the issue, the thread or the branch.
	Missing string
}

func (e *NotGrantedError) Error() string {
	return fmt.Sprintf("the gateway refused %s %s for run %d: its grant does not cover %s", e.Method, e.Path, e.Run,
		e.Missing)
}

// AllowsTool is nil when run runID's live grant names the tool of the MCP server, as <server>/<tool> or <server>/*,
// and otherwise an error naming the run, server and tool, which it logs.
func (s *Server) AllowsTool(runID int64, server, tool string) error {
	missing := s.toolNotGranted(runID, server, tool)
	if missing == "" {
		return nil
	}
	s.logger.Warn("gateway refused an MCP tool", "run", runID, "server", server, "tool", tool, "missing", missing)
	return fmt.Errorf("the gateway refused the tool %s of the MCP server %s for run %d: its grant does not cover %s",
		tool, server, runID, missing)
}

// toolNotGranted is what run runID's live grant misses to cover the tool of the MCP server, "" when it covers it.
func (s *Server) toolNotGranted(runID int64, server, tool string) string {
	if s.copies == nil {
		return "a live grant: the gateway keeps no grants"
	}
	grant, ok := s.copies.grants.live(runID)
	if !ok {
		return noLiveGrant
	}
	for _, name := range grant.Tools {
		granted, grantedTool, ok := factory.Tool{Name: name}.MCPServer()
		if ok && granted == server && (grantedTool == tool || grantedTool == "*") {
			return ""
		}
	}
	return "the tool " + server + "/" + tool
}
