// Package gateway carries the engine's GitHub calls to the one program that holds GitHub's token: a Server that
// answers a fixed set of actions with a *github.Client, and a Client with the same methods that sends them as jobs the
// Server takes. The Server
// also keeps bare copies of the repos that runners fetch from and hand their commits in to over git's HTTP protocol,
// and pushes those commits to GitHub.
package gateway

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gatewayjobs"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/jira"
)

// Server answers the gateway's actions under /gateway/v1/, which the engine sends as jobs that Pull takes, by calling
// GitHub with its client, or with the client of the identity a job names, and serves its copies under GitPrefix on its
// listener, each to the callers its entry in endpoints lets in.
type Server struct {
	github     *github.Client
	identities map[string]*github.Client
	// jira reads the Jira site of the gateway's settings with its access; nil when they name none.
	jira *jira.Client
	// jiraSite is jira's site as jiraSiteName writes it.
	jiraSite string
	key      string
	logger   *slog.Logger
	mux      *http.ServeMux
	routes   routes
	copies   *Copies
	// mayMerge reports whether the gateway merges repo's pull requests; nil merges any repo's.
	mayMerge func(repo string) bool
	// jobGrace is Settings.JobGrace.
	jobGrace time.Duration
	// announced are the settings Pull announces to the engine before it takes jobs.
	announced gatewayjobs.Settings
}

// openPullRequestWire is the body of an OpenPullRequest action.
type openPullRequestWire struct {
	Title string `json:"title"`
	Head  string `json:"head"`
	Base  string `json:"base"`
	Body  string `json:"body"`
}

type defaultBranchWire struct {
	DefaultBranch string `json:"defaultBranch"`
}

type fileWire struct {
	Content string `json:"content"`
	Found   bool   `json:"found"`
}

type diffWire struct {
	Diff string `json:"diff"`
}

type treeWire struct {
	Tree string `json:"tree"`
}

type mergeWire struct {
	SHA string `json:"sha"`
}

type updateBranchWire struct {
	ExpectedHeadSHA string `json:"expectedHeadSHA"`
}

type textWire struct {
	Body string `json:"body"`
}

type createReviewWire struct {
	CommitID string                     `json:"commitID"`
	Event    string                     `json:"event"`
	Body     string                     `json:"body"`
	Comments []github.ReviewLineComment `json:"comments"`
}

type labelsWire struct {
	Labels []string `json:"labels"`
}

type createIssueWire struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

// issueIDWire names an issue by GitHub's id of it, as a sub-issue or a blocker.
type issueIDWire struct {
	ID int64 `json:"id"`
}

type closeIssueWire struct {
	Reason string `json:"reason"`
}

// runGrantWire is the body of a GrantRun action; the run's id is in the path.
type runGrantWire struct {
	Repo      string    `json:"repo"`
	ReadRepos []string  `json:"readRepos,omitempty"`
	Branch    string    `json:"branch"`
	PR        int       `json:"pr"`
	Issue     int       `json:"issue"`
	Tools     []string  `json:"tools"`
	Identity  string    `json:"identity"`
	Until     time.Time `json:"until"`
	// Renew makes it a RenewRun, which keeps a live grant and refuses a run whose grant ended.
	Renew bool `json:"renew,omitempty"`
}

// grantedWire answers a GrantRun action with the run's Authorization for git.
type grantedWire struct {
	Authorization string `json:"authorization"`
}

// readGrantWire is the body of a GrantRead action.
type readGrantWire struct {
	Repo string `json:"repo"`
	// Lifetime counts from the grant on the gateway's clock, which may differ from the engine's.
	Lifetime time.Duration `json:"lifetime"`
}

// readGrantedWire answers a GrantRead action with the grant's id and the Authorization for git of its key.
type readGrantedWire struct {
	ID            string `json:"id"`
	Authorization string `json:"authorization"`
}

// pushWire is the body of a Push action; the run's id is in the path.
type pushWire struct {
	Repo   string `json:"repo"`
	Ref    string `json:"ref"`
	Branch string `json:"branch"`
	Commit string `json:"commit"`
}

// doneWire is the answer to a write that answers nothing but that it was done.
type doneWire struct{}

// endAllWire is the body of ending every run's grant: the runs whose grants are kept.
type endAllWire struct {
	Keep []int64 `json:"keep"`
}

// exchangeTimeoutHeader carries the github.WithExchangeTimeout of the client's context, in milliseconds, to the
// gateway's calls to GitHub.
const exchangeTimeoutHeader = "X-Gateway-Exchange-Timeout-Ms"

// maxRequestBody bounds an action's request body; a review with its comments is far smaller.
const maxRequestBody = 1 << 20

// NewServer returns a gateway calling GitHub with gh, merging in any repo, under a new random key that only Client
// hands out.
func NewServer(gh *github.Client, logger *slog.Logger) (*Server, error) {
	return newServer(gh, nil, logger)
}

// newServer returns a gateway calling GitHub with gh, and with identities[name] for a request naming identity name.
func newServer(gh *github.Client, identities map[string]*github.Client, logger *slog.Logger) (*Server, error) {
	return newServerOf(gh, identities, logger, (*Server).endpoints)
}

// newServerOf is newServer answering the endpoints list gives, or an error when one does not say who may use it.
func newServerOf(gh *github.Client, identities map[string]*github.Client, logger *slog.Logger,
	list func(*Server) []endpoint,
) (*Server, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("make the gateway's key: %w", err)
	}
	s := &Server{github: gh, identities: identities, key: base64.RawURLEncoding.EncodeToString(b), logger: logger}
	mux, routes, err := s.serveEndpoints(list(s))
	if err != nil {
		return nil, err
	}
	s.mux, s.routes = mux, routes
	return s, nil
}

// isGitHubName reports whether segment can be a GitHub owner or repository name: letters, digits, "-", "_" and ".",
// and not a dot segment.
func isGitHubName(segment string) bool {
	if segment == "" || segment == "." || segment == ".." {
		return false
	}
	for _, c := range segment {
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if !letter && (c < '0' || c > '9') && c != '-' && c != '_' && c != '.' {
			return false
		}
	}
	return true
}

// Client returns a client of s holding s's key that sends each call as a job on jobs, a board of gateway jobs such as
// *gatewayjobs.Board, which s carries out as it Pulls them.
func (s *Server) Client(jobs http.RoundTripper) *Client {
	return NewClient(s.key, jobs)
}

// NewClient is the engine's client of a gateway whose jobs carry key, as Settings' EngineKey names it, putting each call
// on jobs.
func NewClient(key string, jobs http.RoundTripper) *Client {
	return &Client{key: key, jobs: jobs, logins: &identityLogins{}}
}

// GitPrefix is where the Server serves its copies of the repos, as Copies.Handler does, at
// <GitPrefix><owner>/<repo>.git/. A push there needs a granted run's key; a fetch needs one, the runner's own
// or a live read grant's for that repo. The gateway's own key opens neither.
const GitPrefix = "/git/"

// Copies are s's copies of the repos.
func (s *Server) Copies() *Copies { return s.copies }

// ServeHTTP is the gateway's listener. It answers 421 to a request whose Host is not localhost or a loopback address,
// and serves only the copies under GitPrefix, to a granted run's key, or for a fetch the runner's own or a live read
// grant's for that repo; anything else, the engine's calls under /gateway/v1/ among them, is refused with 403
// before it reaches a handler, since those come only as jobs Pull takes.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// A web page that rebinds its own name to this machine would otherwise read the repos through it.
	if !isLoopbackHost(r.Host) {
		s.logger.Warn("gateway refused a request", "method", r.Method, "path", r.URL.Path, "reason", "not a local host")
		http.Error(w, "the gateway answers only requests to localhost or a loopback address", http.StatusMisdirectedRequest)
		return
	}
	if !strings.HasPrefix(r.URL.Path, GitPrefix) {
		s.logger.Warn("gateway refused a request", "method", r.Method, "path", r.URL.Path,
			"reason", "not under "+GitPrefix+"; the engine's calls come only as jobs")
		http.Error(w, "the gateway serves only its copies of the repos here, under "+GitPrefix, http.StatusForbidden)
		return
	}
	c, reason := s.gitCallerOf(r)
	s.serveCaller(w, r, c, reason)
}

// serveCaller serves r from caller c, or refuses it for reason when that is not empty or when r's endpoint does not
// let c in, before anything reaches GitHub or a copy: 403 under GitPrefix, where git would otherwise ask for a
// password, and the gateway's refusal of its key elsewhere.
func (s *Server) serveCaller(w http.ResponseWriter, r *http.Request, c caller, reason string) {
	e, found := s.routes.route(s.mux, r)
	switch {
	case reason != "":
	case !found:
		http.NotFound(w, r)
		return
	case !e.who.allows(c.who):
		reason = "a key of a caller the endpoint does not let in"
	}
	if reason != "" {
		s.logger.Warn("gateway refused a request", "method", r.Method, "path", r.URL.Path, "run", c.runID,
			"reason", reason)
		if strings.HasPrefix(r.URL.Path, GitPrefix) {
			http.Error(w, "the gateway refused the key: "+reason, http.StatusForbidden)
			return
		}
		s.writeError(w, errorWire{Kind: kindKeyRefused, Message: "the gateway's key is missing or wrong"})
		return
	}
	s.serveLetIn(w, r.WithContext(context.WithValue(r.Context(), callerKey{}, c)))
}

// serveLetIn serves r, whose caller ServeHTTP let in, under the exchange timeout and as the identity r names.
func (s *Server) serveLetIn(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, GitPrefix) {
		s.mux.ServeHTTP(w, r)
		return
	}
	if given := r.Header.Get(exchangeTimeoutHeader); given != "" {
		millis, err := strconv.ParseInt(given, 10, 64)
		if err != nil || millis <= 0 {
			s.writeError(w, errorWire{Kind: kindBadRequest, Message: "the exchange timeout is not a positive number"})
			return
		}
		r = r.WithContext(github.WithExchangeTimeout(r.Context(), time.Duration(millis)*time.Millisecond))
	}
	if name := r.Header.Get(identityHeader); name != "" {
		client, ok := s.identities[name]
		if !ok {
			s.logger.Warn("gateway refused a request", "method", r.Method, "path", r.URL.Path,
				"reason", "unknown identity", "identity", name)
			s.writeError(w, errorWire{Kind: kindUnknownIdentity, Identity: name})
			return
		}
		if login := r.Header.Get(identityLoginHeader); login != "" {
			client.PinIdentityLogin(login)
		}
		r = r.WithContext(context.WithValue(r.Context(), identityClientKey{}, client))
	}
	s.mux.ServeHTTP(w, r)
}

// caller is who sent a request, and for a run its id.
type caller struct {
	who   who
	runID int64
	// readID is the id of a read grant's key.
	readID string
}

type callerKey struct{}

// jobCallerOf is the caller of a job whose key r carries, or why it carries none that is right: the gateway's key as
// a bearer token, with a run's id in RunHeader for a call in the run's name.
func (s *Server) jobCallerOf(r *http.Request) (caller, string) {
	given, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return caller{}, "no key"
	}
	if subtle.ConstantTimeCompare([]byte(given), []byte(s.key)) != 1 {
		return caller{}, "wrong key"
	}
	named := r.Header.Get(RunHeader)
	if named == "" {
		return caller{who: byEngine}, ""
	}
	runID, err := strconv.ParseInt(named, 10, 64)
	if err != nil || runID <= 0 {
		return caller{}, "a run header that names no run"
	}
	return caller{who: byRun, runID: runID}, ""
}

// gitCallerOf is the caller of the listener whose key r carries, or why it carries none that is right: a run's id and
// its RunKey in RunHeader and RunKeyHeader or as Basic authorization, RunnerAuthorization, or a read grant's key. The
// gateway's own key is never one.
func (s *Server) gitCallerOf(r *http.Request) (caller, string) {
	id, key := r.Header.Get(RunHeader), r.Header.Get(RunKeyHeader)
	if user, password, ok := r.BasicAuth(); ok && id == "" {
		id, key = user, password
	}
	if id == "" && key == "" {
		return caller{}, "no key"
	}
	if s.copies == nil {
		return caller{}, "wrong key"
	}
	if id == runnerUser {
		if !hmac.Equal([]byte(key), []byte(s.copies.runnerKey())) {
			return caller{}, "wrong key"
		}
		return caller{who: byRunner}, ""
	}
	if strings.HasPrefix(id, readUserPrefix) {
		readID, ok := s.copies.readCaller(id, key)
		if !ok {
			return caller{}, "wrong key"
		}
		return caller{who: byReader, readID: readID}, ""
	}
	runID, err := strconv.ParseInt(id, 10, 64)
	switch {
	case err != nil || runID <= 0:
		return caller{}, "wrong key"
	case hmac.Equal([]byte(key), []byte(s.copies.RunKey(runID))):
		return caller{who: byRunGit, runID: runID}, ""
	}
	return caller{}, "wrong key"
}

// callerOfContext is the caller ServeHTTP let in, or false outside it.
func callerOfContext(r *http.Request) (caller, bool) {
	c, ok := r.Context().Value(callerKey{}).(caller)
	return c, ok
}

// serveCopies serves the copies under GitPrefix.
func (s *Server) serveCopies(w http.ResponseWriter, r *http.Request) {
	if s.copies == nil {
		http.NotFound(w, r)
		return
	}
	http.StripPrefix(strings.TrimSuffix(GitPrefix, "/"), s.copies.handler()).ServeHTTP(w, r)
}

func repoOf(r *http.Request) string {
	if r.PathValue("owner") == "" {
		return ""
	}
	return r.PathValue("owner") + "/" + r.PathValue("repo")
}

// numberOf is the path's number, or false after answering that it is not one.
func (s *Server) numberOf(w http.ResponseWriter, r *http.Request) (int, bool) {
	number, err := strconv.Atoi(r.PathValue("number"))
	if err != nil {
		s.writeError(w, errorWire{Kind: kindBadRequest, Message: "the number is not a number"})
		return 0, false
	}
	return number, true
}

// decode reads the request's body into into, or answers false after answering that it is not the action's.
func (s *Server) decode(w http.ResponseWriter, r *http.Request, action string, into any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody)).Decode(into); err != nil {
		s.writeError(w, errorWire{Kind: kindBadRequest, Message: "the body is not a " + action + " action"})
		return false
	}
	return true
}

// runOf is the path's run id, or false after answering that it is none or that s keeps no copies to grant it.
func (s *Server) runOf(w http.ResponseWriter, r *http.Request) (int64, bool) {
	runID, err := strconv.ParseInt(r.PathValue("run"), 10, 64)
	if err != nil || runID <= 0 {
		s.writeError(w, errorWire{Kind: kindBadRequest, Message: "the run is not a run's id"})
		return 0, false
	}
	if s.copies == nil {
		s.writeError(w, errorWire{Kind: kindFailed, Message: "the gateway keeps no copies of the repos"})
		return 0, false
	}
	return runID, true
}

func (s *Server) grantRun(w http.ResponseWriter, r *http.Request) {
	runID, ok := s.runOf(w, r)
	var body runGrantWire
	if !ok || !s.decode(w, r, "GrantRun", &body) {
		return
	}
	grant := factory.RunGrant{
		RunID: runID, Repo: body.Repo, ReadRepos: body.ReadRepos, Branch: body.Branch, PR: body.PR, Issue: body.Issue, Tools: body.Tools,
		Identity: body.Identity, Until: body.Until,
	}
	give := s.copies.GrantRun
	if body.Renew {
		give = s.copies.RenewRun
	}
	if err := give(r.Context(), grant); err != nil {
		s.writeError(w, errorWire{Kind: kindBadRequest, Message: err.Error()})
		return
	}
	s.answerValue(w, "grant run", grantedWire{Authorization: s.copies.RunAuthorization(runID)})
}

func (s *Server) pushRun(w http.ResponseWriter, r *http.Request) {
	runID, ok := s.runOf(w, r)
	var body pushWire
	if !ok || !s.decode(w, r, "Push", &body) {
		return
	}
	err := s.copies.Push(r.Context(), body.Repo, runID, body.Ref, body.Branch, body.Commit)
	if err != nil {
		s.writeError(w, copyWireOf(err))
		return
	}
	s.answerValue(w, "push", doneWire{})
}

func (s *Server) allowsRunTool(w http.ResponseWriter, r *http.Request) {
	runID, ok := s.runOf(w, r)
	if !ok {
		return
	}
	server, tool := r.URL.Query().Get("server"), r.URL.Query().Get("tool")
	if missing := s.toolNotGranted(runID, server, tool); missing != "" {
		s.logger.Warn("gateway refused an MCP tool", "run", runID, "server", server, "tool", tool, "missing", missing)
		s.writeError(w, errorWire{
			Kind: kindNotGranted, Run: runID, Method: "MCP tool", Path: server + "/" + tool, Message: missing,
		})
		return
	}
	s.answerValue(w, "tool check", doneWire{})
}

func (s *Server) originHead(w http.ResponseWriter, r *http.Request) {
	if s.copies == nil {
		s.writeError(w, errorWire{Kind: kindFailed, Message: "the gateway keeps no copies of the repos"})
		return
	}
	branch, err := s.copies.DefaultBranch(r.Context(), repoOf(r))
	if err != nil {
		s.writeError(w, copyWireOf(err))
		return
	}
	s.answerValue(w, "origin's default branch", defaultBranchWire{DefaultBranch: branch})
}

func (s *Server) endRun(w http.ResponseWriter, r *http.Request) {
	runID, ok := s.runOf(w, r)
	if !ok {
		return
	}
	if err := s.copies.EndRun(r.Context(), runID); err != nil {
		s.writeError(w, errorWire{Kind: kindFailed, Message: err.Error()})
		return
	}
	s.answerValue(w, "end run", doneWire{})
}

func (s *Server) grantRead(w http.ResponseWriter, r *http.Request) {
	if s.copies == nil {
		s.writeError(w, errorWire{Kind: kindFailed, Message: "the gateway keeps no copies of the repos"})
		return
	}
	var body readGrantWire
	if !s.decode(w, r, "GrantRead", &body) {
		return
	}
	id, authorization, err := s.copies.GrantRead(r.Context(), body.Repo, body.Lifetime)
	if err != nil {
		s.writeError(w, errorWire{Kind: kindBadRequest, Message: err.Error()})
		return
	}
	s.answerValue(w, "grant a read", readGrantedWire{ID: id, Authorization: authorization})
}

func (s *Server) endRead(w http.ResponseWriter, r *http.Request) {
	if s.copies == nil {
		s.writeError(w, errorWire{Kind: kindFailed, Message: "the gateway keeps no copies of the repos"})
		return
	}
	if err := s.copies.EndRead(r.Context(), r.PathValue("id")); err != nil {
		s.writeError(w, errorWire{Kind: kindFailed, Message: err.Error()})
		return
	}
	s.answerValue(w, "end a read", doneWire{})
}

func (s *Server) endAllRuns(w http.ResponseWriter, r *http.Request) {
	if s.copies == nil {
		s.writeError(w, errorWire{Kind: kindFailed, Message: "the gateway keeps no copies of the repos"})
		return
	}
	var body endAllWire
	if !s.decode(w, r, "end every run", &body) {
		return
	}
	if err := s.copies.EndAllRuns(r.Context(), body.Keep); err != nil {
		s.writeError(w, errorWire{Kind: kindFailed, Message: err.Error()})
		return
	}
	s.answerValue(w, "end every run", doneWire{})
}

func (s *Server) pullRequest(w http.ResponseWriter, r *http.Request) {
	number, ok := s.numberOf(w, r)
	if !ok {
		return
	}
	pr, err := s.githubOf(r).PullRequest(r.Context(), repoOf(r), number)
	s.answer(w, r, "pull request", pr, err)
}

func (s *Server) listOpenPullRequests(w http.ResponseWriter, r *http.Request) {
	pulls, err := s.githubOf(r).ListOpenPullRequests(r.Context(), repoOf(r))
	s.answer(w, r, "list open pull requests", pulls, err)
}

func (s *Server) openPullRequest(w http.ResponseWriter, r *http.Request) {
	var body openPullRequestWire
	if !s.decode(w, r, "OpenPullRequest", &body) {
		return
	}
	pr, err := s.githubOf(r).OpenPullRequest(r.Context(), repoOf(r), body.Title, body.Head, body.Base, body.Body)
	if err == nil {
		s.learn(r, func(reach *runReach) { reach.prs[pr.Number] = true })
	}
	s.answerWrite(w, r, "open pull request", pr, err)
}

func (s *Server) checks(w http.ResponseWriter, r *http.Request) {
	checks, err := s.githubOf(r).Checks(r.Context(), repoOf(r), r.PathValue("sha"))
	s.answer(w, r, "checks", checks, err)
}

func (s *Server) failedChecks(w http.ResponseWriter, r *http.Request) {
	failures, err := s.githubOf(r).FailedChecks(r.Context(), repoOf(r), r.PathValue("sha"))
	s.answer(w, r, "failed checks", failures, err)
}

func (s *Server) defaultBranch(w http.ResponseWriter, r *http.Request) {
	branch, err := s.githubOf(r).DefaultBranch(r.Context(), repoOf(r))
	s.answer(w, r, "default branch", defaultBranchWire{DefaultBranch: branch}, err)
}

func (s *Server) findPullRequest(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	pr, err := s.githubOf(r).FindPullRequest(r.Context(), repoOf(r), query.Get("owner"), query.Get("branch"))
	if err == nil && pr != nil {
		s.learn(r, func(reach *runReach) { reach.prs[pr.Number] = true })
	}
	s.answer(w, r, "find pull request", pr, err)
}

func (s *Server) fileAt(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	content, found, err := s.githubOf(r).FileAt(r.Context(), repoOf(r), query.Get("path"), query.Get("ref"))
	s.answer(w, r, "file at", fileWire{Content: content, Found: found}, err)
}

func (s *Server) compareDiff(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	diff, err := s.githubOf(r).CompareDiff(r.Context(), repoOf(r), query.Get("base"), query.Get("head"))
	s.answer(w, r, "compare diff", diffWire{Diff: diff}, err)
}

func (s *Server) commitTree(w http.ResponseWriter, r *http.Request) {
	tree, err := s.githubOf(r).CommitTree(r.Context(), repoOf(r), r.PathValue("sha"))
	s.answer(w, r, "commit tree", treeWire{Tree: tree}, err)
}

func (s *Server) reviewThreads(w http.ResponseWriter, r *http.Request) {
	number, ok := s.numberOf(w, r)
	if !ok {
		return
	}
	threads, err := s.githubOf(r).ReviewThreads(r.Context(), repoOf(r), number)
	s.learn(r, func(reach *runReach) {
		for _, thread := range threads {
			reach.threads[thread.ID] = true
		}
	})
	s.answer(w, r, "review threads", threads, err)
}

func (s *Server) reviewThreadComments(w http.ResponseWriter, r *http.Request) {
	comments, err := s.githubOf(r).ReviewThreadComments(r.Context(), r.PathValue("thread"))
	s.answer(w, r, "review thread comments", comments, err)
}

func (s *Server) reviews(w http.ResponseWriter, r *http.Request) {
	number, ok := s.numberOf(w, r)
	if !ok {
		return
	}
	reviews, err := s.githubOf(r).Reviews(r.Context(), repoOf(r), number)
	s.answer(w, r, "reviews", reviews, err)
}

func (s *Server) conversation(w http.ResponseWriter, r *http.Request) {
	number, ok := s.numberOf(w, r)
	if !ok {
		return
	}
	comments, err := s.githubOf(r).PullRequestComments(r.Context(), repoOf(r), number)
	s.answer(w, r, "conversation comments", comments, err)
}

func (s *Server) pullRequestFiles(w http.ResponseWriter, r *http.Request) {
	number, ok := s.numberOf(w, r)
	if !ok {
		return
	}
	files, err := s.githubOf(r).PullRequestFiles(r.Context(), repoOf(r), number)
	s.answer(w, r, "pull request files", files, err)
}

func (s *Server) mergePullRequest(w http.ResponseWriter, r *http.Request) {
	number, ok := s.numberOf(w, r)
	var body mergeWire
	if !ok || !s.decode(w, r, "MergePullRequest", &body) {
		return
	}
	if s.mayMerge != nil && !s.mayMerge(repoOf(r)) {
		s.logger.Warn("gateway refused a merge", "repo", repoOf(r), "number", number, "reason", "not in may_merge")
		s.writeError(w, errorWire{Kind: kindMergeNotAllowed, Repo: repoOf(r)})
		return
	}
	merged, err := s.githubOf(r).MergePullRequest(r.Context(), repoOf(r), number, body.SHA)
	s.answerWrite(w, r, "merge pull request", merged, err)
}

func (s *Server) updatePullRequestBranch(w http.ResponseWriter, r *http.Request) {
	number, ok := s.numberOf(w, r)
	var body updateBranchWire
	if !ok || !s.decode(w, r, "UpdatePullRequestBranch", &body) {
		return
	}
	updated, err := s.githubOf(r).UpdatePullRequestBranch(r.Context(), repoOf(r), number, body.ExpectedHeadSHA)
	s.answerWrite(w, r, "update pull request branch", updated, err)
}

func (s *Server) createComment(w http.ResponseWriter, r *http.Request) {
	number, ok := s.numberOf(w, r)
	var body textWire
	if !ok || !s.decode(w, r, "CreateComment", &body) {
		return
	}
	err := s.githubOf(r).CreateComment(r.Context(), repoOf(r), number, body.Body)
	s.answerWrite(w, r, "create comment", doneWire{}, err)
}

func (s *Server) replyToReviewThread(w http.ResponseWriter, r *http.Request) {
	var body textWire
	if !s.decode(w, r, "ReplyToReviewThread", &body) {
		return
	}
	err := s.githubOf(r).ReplyToReviewThread(r.Context(), r.PathValue("thread"), body.Body)
	s.answerWrite(w, r, "reply to review thread", doneWire{}, err)
}

func (s *Server) resolveReviewThread(w http.ResponseWriter, r *http.Request) {
	err := s.githubOf(r).ResolveReviewThread(r.Context(), r.PathValue("thread"))
	s.answerWrite(w, r, "resolve review thread", doneWire{}, err)
}

func (s *Server) createReview(w http.ResponseWriter, r *http.Request) {
	number, ok := s.numberOf(w, r)
	var body createReviewWire
	if !ok || !s.decode(w, r, "CreateReview", &body) {
		return
	}
	created, err := s.githubOf(r).CreateReview(r.Context(), repoOf(r), number, body.CommitID, body.Event, body.Body,
		body.Comments)
	s.answerWrite(w, r, "create review", created, err)
}

func (s *Server) listOpenIssues(w http.ResponseWriter, r *http.Request) {
	issues, err := s.githubOf(r).ListOpenIssues(r.Context(), repoOf(r), r.URL.Query().Get("label"))
	s.answer(w, r, "list open issues", issues, err)
}

func (s *Server) listIssues(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	limit, err := strconv.Atoi(query.Get("limit"))
	if err != nil {
		s.writeError(w, errorWire{Kind: kindBadRequest, Message: "the limit is not a number"})
		return
	}
	issues, err := s.githubOf(r).ListIssues(r.Context(), repoOf(r), query.Get("state"), query.Get("label"), limit)
	s.answer(w, r, "list issues", issues, err)
}

func (s *Server) newestEntries(w http.ResponseWriter, r *http.Request) {
	number, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil || number < 1 {
		s.writeError(w, errorWire{Kind: kindBadRequest, Message: "the page is not a number from 1"})
		return
	}
	page, err := s.githubOf(r).NewestEntries(r.Context(), repoOf(r), number)
	s.learnCreated(r, page.Entries)
	s.answer(w, r, "list newest entries", page, err)
}

// learnCreated adds to the reach of the run that sent r those issues among entries that were created as sub-tasks of its ticket by
// the main token's login, so a run can link one whose creation's answer was lost.
func (s *Server) learnCreated(r *http.Request, entries []github.Issue) {
	c, ok := callerOfContext(r)
	if !ok || c.who != byRun || s.copies == nil {
		return
	}
	grant, ok := s.copies.grants.live(c.runID)
	if !ok || grant.Issue == 0 {
		return
	}
	parent := github.TicketKey(grant.Repo, grant.Issue)
	issues := slices.DeleteFunc(slices.Clone(entries), func(issue github.Issue) bool {
		return issue.PullRequest || !github.MarkedSubTaskOf(issue.Body, parent)
	})
	if len(issues) == 0 {
		return
	}
	login, err := s.githubOf(r).Login(r.Context())
	if err != nil || login == "" {
		s.logger.Warn("gateway could not tell which issues a run created", "run", c.runID, "err", err)
		return
	}
	s.learn(r, func(reach *runReach) {
		for _, issue := range issues {
			if strings.EqualFold(issue.Author, login) {
				reach.created[issue.Number] = true
				reach.createdIDs[issue.ID] = true
			}
		}
	})
}

func (s *Server) createIssue(w http.ResponseWriter, r *http.Request) {
	var body createIssueWire
	if !s.decode(w, r, "CreateIssue", &body) {
		return
	}
	created, err := s.githubOf(r).CreateIssue(r.Context(), repoOf(r), body.Title, body.Body)
	if err == nil {
		s.learn(r, func(reach *runReach) {
			reach.created[created.Number] = true
			reach.createdIDs[created.ID] = true
		})
	}
	s.answerWrite(w, r, "create issue", created, err)
}

func (s *Server) issue(w http.ResponseWriter, r *http.Request) {
	number, ok := s.numberOf(w, r)
	if !ok {
		return
	}
	issue, err := s.githubOf(r).Issue(r.Context(), repoOf(r), number)
	s.answer(w, r, "issue", issue, err)
}

func (s *Server) labelAdders(w http.ResponseWriter, r *http.Request) {
	number, ok := s.numberOf(w, r)
	if !ok {
		return
	}
	adders, err := s.githubOf(r).LabelAdders(r.Context(), repoOf(r), number)
	s.answer(w, r, "label adders", adders, err)
}

func (s *Server) addLabels(w http.ResponseWriter, r *http.Request) {
	number, ok := s.numberOf(w, r)
	var body labelsWire
	if !ok || !s.decode(w, r, "AddLabels", &body) {
		return
	}
	err := s.githubOf(r).AddLabels(r.Context(), repoOf(r), number, body.Labels...)
	s.answerWrite(w, r, "add labels", doneWire{}, err)
}

func (s *Server) removeLabel(w http.ResponseWriter, r *http.Request) {
	number, ok := s.numberOf(w, r)
	if !ok {
		return
	}
	err := s.githubOf(r).RemoveLabel(r.Context(), repoOf(r), number, r.PathValue("label"))
	s.answerWrite(w, r, "remove label", doneWire{}, err)
}

func (s *Server) listSubIssues(w http.ResponseWriter, r *http.Request) {
	number, ok := s.numberOf(w, r)
	if !ok {
		return
	}
	subs, err := s.githubOf(r).ListSubIssues(r.Context(), repoOf(r), number)
	s.learn(r, func(reach *runReach) {
		for _, sub := range subs {
			reach.listedIDs[sub.ID] = true
			if strings.EqualFold(sub.Repo, repoOf(r)) {
				reach.listed[sub.Number] = true
			}
		}
	})
	s.answer(w, r, "list sub-issues", subs, err)
}

func (s *Server) addSubIssue(w http.ResponseWriter, r *http.Request) {
	number, ok := s.numberOf(w, r)
	var body issueIDWire
	if !ok || !s.decode(w, r, "AddSubIssue", &body) {
		return
	}
	err := s.githubOf(r).AddSubIssue(r.Context(), repoOf(r), number, body.ID)
	s.answerWrite(w, r, "add sub-issue", doneWire{}, err)
}

func (s *Server) listBlockedBy(w http.ResponseWriter, r *http.Request) {
	number, ok := s.numberOf(w, r)
	if !ok {
		return
	}
	blockers, err := s.githubOf(r).ListBlockedBy(r.Context(), repoOf(r), number)
	s.answer(w, r, "list blocked by", blockers, err)
}

func (s *Server) addBlockedBy(w http.ResponseWriter, r *http.Request) {
	number, ok := s.numberOf(w, r)
	var body issueIDWire
	if !ok || !s.decode(w, r, "AddBlockedBy", &body) {
		return
	}
	err := s.githubOf(r).AddBlockedBy(r.Context(), repoOf(r), number, body.ID)
	s.answerWrite(w, r, "add blocked by", doneWire{}, err)
}

func (s *Server) closeIssue(w http.ResponseWriter, r *http.Request) {
	number, ok := s.numberOf(w, r)
	var body closeIssueWire
	if !ok || !s.decode(w, r, "CloseIssue", &body) {
		return
	}
	err := s.githubOf(r).CloseIssue(r.Context(), repoOf(r), number, body.Reason)
	s.answerWrite(w, r, "close issue", doneWire{}, err)
}

func (s *Server) reopenIssue(w http.ResponseWriter, r *http.Request) {
	number, ok := s.numberOf(w, r)
	if !ok {
		return
	}
	err := s.githubOf(r).ReopenIssue(r.Context(), repoOf(r), number)
	s.answerWrite(w, r, "reopen issue", doneWire{}, err)
}

// answer writes value as JSON, or err as its kind with only GitHub's messages, taken from err; none are logged.
func (s *Server) answer(w http.ResponseWriter, r *http.Request, action string, value any, err error) {
	if err != nil {
		s.fail(w, r, action, wireOf(err))
		return
	}
	s.answerValue(w, action, value)
}

// answerWrite is answer for a write, whose lost answer from GitHub is an unknown outcome.
func (s *Server) answerWrite(w http.ResponseWriter, r *http.Request, action string, value any, err error) {
	if err != nil {
		s.fail(w, r, action, writeWireOf(err))
		return
	}
	s.answerValue(w, action, value)
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, action string, wire errorWire) {
	s.logger.Warn("gateway action failed", "action", action, "repo", repoOf(r), "kind", wire.Kind, "code", wire.Code)
	s.writeError(w, wire)
}

func (s *Server) answerValue(w http.ResponseWriter, action string, value any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		s.logger.Warn("gateway answer not written", "action", action, "err", err)
	}
}

func (s *Server) writeError(w http.ResponseWriter, wire errorWire) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(wire.httpStatus())
	if err := json.NewEncoder(w).Encode(wire); err != nil {
		s.logger.Warn("gateway error not written", "kind", wire.Kind, "err", err)
	}
}

// isLoopbackHost reports whether a request's Host, with or without its port, is localhost or a loopback IP.
func isLoopbackHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
