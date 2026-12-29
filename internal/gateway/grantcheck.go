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

// notGranted is what run runID's live grant misses to cover r at e, "" when it covers it: one of e's tools, r's repo,
// the identity r names, and what of the grant e's scope keeps r in. It reads nothing from GitHub, and leaves r's body
// to be read again.
func (s *Server) notGranted(r *http.Request, e endpoint, runID int64) string {
	if s.copies == nil {
		return "a live grant: the gateway keeps no grants"
	}
	grant, ok := s.copies.grants.live(runID)
	if !ok {
		return "a live grant: the run has ended or was never granted"
	}
	if !slices.ContainsFunc(e.tools, func(tool string) bool { return slices.Contains(grant.Tools, tool) }) {
		return "the tool " + strings.Join(e.tools, " or ")
	}
	if repo := repoOf(r); repo != "" && !strings.EqualFold(repo, grant.Repo) {
		return "the repo " + repo
	}
	if name := r.Header.Get(identityHeader); name != "" && name != grant.Identity {
		return "the identity " + name
	}
	if e.scope&numbers != 0 {
		if missing := s.numberNotGranted(r, e.scope, runID, grant.PR, grant.Issue); missing != "" {
			return missing
		}
	}
	if e.scope&onThread != 0 {
		thread := r.PathValue("thread")
		if !s.copies.grants.knows(runID, func(reach *runReach) bool { return reach.threads[thread] }) {
			return "the review thread " + thread + ", which is none of its PR's threads it read"
		}
	}
	if e.scope&onBranch != 0 {
		if branch := r.URL.Query().Get("branch"); grant.Branch == "" || branch != grant.Branch {
			return "the branch " + branch
		}
	}
	if e.scope&onHead != 0 {
		if head := headOf(r); grant.Branch == "" || head != grant.Branch {
			return "the branch " + head
		}
	}
	return ""
}

// numberNotGranted is what the grant of run runID, with its pr and issue, misses to cover r's {number} in scope, ""
// when it covers it.
func (s *Server) numberNotGranted(r *http.Request, sc scope, runID int64, pr, issue int) string {
	number, err := strconv.Atoi(r.PathValue("number"))
	if err != nil {
		return "the number " + r.PathValue("number")
	}
	switch {
	case sc&onPR != 0 && pr != 0 && number == pr:
	case sc&onPR != 0 && s.copies.grants.knows(runID, func(reach *runReach) bool { return reach.prs[number] }):
	case sc&onTicket != 0 && issue != 0 && number == issue:
	case sc&onIssue != 0 && s.copies.grants.knows(runID, func(reach *runReach) bool { return reach.issues[number] }):
	case sc&onPR != 0:
		return fmt.Sprintf("the PR #%d", number)
	default:
		return fmt.Sprintf("the issue #%d", number)
	}
	return ""
}

// headOf is the head of r's OpenPullRequest body, "" when it has none, putting the body back to be read again.
func headOf(r *http.Request) string {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBody))
	r.Body = io.NopCloser(bytes.NewReader(body))
	var wire openPullRequestWire
	if err != nil || json.Unmarshal(body, &wire) != nil {
		return ""
	}
	return wire.Head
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
		s.copies.grants.learn(c.runID, add)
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
		return "a live grant: the run has ended or was never granted"
	}
	for _, name := range grant.Tools {
		granted, grantedTool, ok := factory.Tool{Name: name}.MCPServer()
		if ok && granted == server && (grantedTool == tool || grantedTool == "*") {
			return ""
		}
	}
	return "the tool " + server + "/" + tool
}
