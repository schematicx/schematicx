// Package gateway carries the engine's GitHub calls to the one program that holds GitHub's token: a Server that
// answers a fixed set of actions with a *github.Client, and a Client with the same methods that calls it. The Server
// also keeps bare copies of the repos that runners fetch from and hand their commits in to over git's HTTP protocol,
// and pushes those commits to GitHub.
package gateway

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// Server answers the gateway's actions under /gateway/v1/ by calling GitHub with its client, or with the client of the
// identity a request names, for requests that carry its key as a bearer token.
type Server struct {
	github     *github.Client
	identities map[string]*github.Client
	key        string
	logger     *slog.Logger
	mux        *http.ServeMux
	copies     *Copies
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
	Repo     string    `json:"repo"`
	Branch   string    `json:"branch"`
	PR       int       `json:"pr"`
	Tools    []string  `json:"tools"`
	Identity string    `json:"identity"`
	Until    time.Time `json:"until"`
}

// doneWire is the answer to a write that answers nothing but that it was done.
type doneWire struct{}

// exchangeTimeoutHeader carries the github.WithExchangeTimeout of the client's context, in milliseconds, to the
// gateway's calls to GitHub.
const exchangeTimeoutHeader = "X-Gateway-Exchange-Timeout-Ms"

// maxRequestBody bounds an action's request body; a review with its comments is far smaller.
const maxRequestBody = 1 << 20

// NewServer returns a gateway calling GitHub with gh, under a new random key that only Client hands out.
func NewServer(gh *github.Client, logger *slog.Logger) (*Server, error) {
	return newServer(gh, nil, logger)
}

// newServer returns a gateway calling GitHub with gh, and with identities[name] for a request naming identity name.
func newServer(gh *github.Client, identities map[string]*github.Client, logger *slog.Logger) (*Server, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("make the gateway's key: %w", err)
	}
	s := &Server{
		github: gh, identities: identities, key: base64.RawURLEncoding.EncodeToString(b), logger: logger,
		mux: http.NewServeMux(),
	}
	s.handle("GET /gateway/v1/repos/{owner}/{repo}/pulls/{number}", s.pullRequest)
	s.handle("GET /gateway/v1/repos/{owner}/{repo}/pulls", s.listOpenPullRequests)
	s.handle("POST /gateway/v1/repos/{owner}/{repo}/pulls", s.openPullRequest)
	s.handle("GET /gateway/v1/repos/{owner}/{repo}/commits/{sha}/checks", s.checks)
	s.handle("GET /gateway/v1/repos/{owner}/{repo}/default-branch", s.defaultBranch)
	s.handle("GET /gateway/v1/repos/{owner}/{repo}/branch-pull", s.findPullRequest)
	s.handle("GET /gateway/v1/repos/{owner}/{repo}/file", s.fileAt)
	s.handle("GET /gateway/v1/repos/{owner}/{repo}/compare", s.compareDiff)
	s.handle("GET /gateway/v1/repos/{owner}/{repo}/commits/{sha}/tree", s.commitTree)
	s.handle("GET /gateway/v1/repos/{owner}/{repo}/pulls/{number}/review-threads", s.reviewThreads)
	s.handle("GET /gateway/v1/repos/{owner}/{repo}/pulls/{number}/reviews", s.reviews)
	s.handle("POST /gateway/v1/repos/{owner}/{repo}/pulls/{number}/reviews", s.createReview)
	s.handle("GET /gateway/v1/repos/{owner}/{repo}/pulls/{number}/files", s.pullRequestFiles)
	s.handle("PUT /gateway/v1/repos/{owner}/{repo}/pulls/{number}/merge", s.mergePullRequest)
	s.handle("PUT /gateway/v1/repos/{owner}/{repo}/pulls/{number}/update-branch", s.updatePullRequestBranch)
	s.handle("POST /gateway/v1/repos/{owner}/{repo}/issues/{number}/comments", s.createComment)
	s.handle("GET /gateway/v1/repos/{owner}/{repo}/open-issues", s.listOpenIssues)
	s.handle("GET /gateway/v1/repos/{owner}/{repo}/issues", s.listIssues)
	s.handle("POST /gateway/v1/repos/{owner}/{repo}/issues", s.createIssue)
	s.handle("GET /gateway/v1/repos/{owner}/{repo}/issues/{number}", s.issue)
	s.handle("GET /gateway/v1/repos/{owner}/{repo}/issues/{number}/label-adders", s.labelAdders)
	s.handle("POST /gateway/v1/repos/{owner}/{repo}/issues/{number}/labels", s.addLabels)
	s.handle("DELETE /gateway/v1/repos/{owner}/{repo}/issues/{number}/labels/{label}", s.removeLabel)
	s.handle("GET /gateway/v1/repos/{owner}/{repo}/issues/{number}/sub-issues", s.listSubIssues)
	s.handle("POST /gateway/v1/repos/{owner}/{repo}/issues/{number}/sub-issues", s.addSubIssue)
	s.handle("GET /gateway/v1/repos/{owner}/{repo}/issues/{number}/blocked-by", s.listBlockedBy)
	s.handle("POST /gateway/v1/repos/{owner}/{repo}/issues/{number}/blocked-by", s.addBlockedBy)
	s.handle("POST /gateway/v1/repos/{owner}/{repo}/issues/{number}/close", s.closeIssue)
	s.handle("POST /gateway/v1/repos/{owner}/{repo}/issues/{number}/reopen", s.reopenIssue)
	s.handle("GET /gateway/v1/review-threads/{thread}/comments", s.reviewThreadComments)
	s.handle("POST /gateway/v1/review-threads/{thread}/replies", s.replyToReviewThread)
	s.handle("POST /gateway/v1/review-threads/{thread}/resolve", s.resolveReviewThread)
	s.handle("PUT /gateway/v1/runs/{run}/grant", s.grantRun)
	s.handle("DELETE /gateway/v1/runs/{run}/grant", s.endRun)
	s.handle("GET /gateway/v1/login", s.login)
	s.handle("POST /gateway/v1/login/current", s.currentLogin)
	s.handle("GET /gateway/v1/login/identity", s.identityLogin)
	s.handle("GET /gateway/v1/login/kept-identity", s.keptIdentityLogin)
	return s, nil
}

// handle serves pattern with h, after answering 400 to a request whose owner or repo is no GitHub name: the github
// package puts both into its URLs as they are, so a "?" or "/" in one would reach another endpoint.
func (s *Server) handle(pattern string, h http.HandlerFunc) {
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(pattern, "{owner}") && (!isGitHubName(r.PathValue("owner")) ||
			!isGitHubName(r.PathValue("repo"))) {
			s.writeError(w, errorWire{Kind: kindBadRequest, Message: "the repository is not a GitHub owner/repo"})
			return
		}
		h(w, r)
	})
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

// Client returns a client of s served at baseURL, holding s's key, that sends with httpClient (nil means
// http.DefaultClient).
func (s *Server) Client(baseURL string, httpClient *http.Client) *Client {
	return &Client{BaseURL: strings.TrimSuffix(baseURL, "/"), key: s.key, HTTP: httpClient}
}

// GitPrefix is where the Server serves its copies of the repos, as Copies.Handler does, at
// <GitPrefix><owner>/<repo>.git/. A fetch or push there needs a granted run's key, or a fetch the runner's own,
// never the gateway's.
const GitPrefix = "/git/"

// Copies are s's copies of the repos.
func (s *Server) Copies() *Copies { return s.copies }

// ServeHTTP answers 421 to a request whose Host is not localhost or a loopback address, serves the copies under
// GitPrefix, and answers 401 to any other request without s's key before anything reaches GitHub.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// A web page that rebinds its own name to this machine would otherwise read the repos through it.
	if !isLoopbackHost(r.Host) {
		s.logger.Warn("gateway refused a request", "method", r.Method, "path", r.URL.Path, "reason", "not a local host")
		http.Error(w, "the gateway answers only requests to localhost or a loopback address", http.StatusMisdirectedRequest)
		return
	}
	if strings.HasPrefix(r.URL.Path, GitPrefix) {
		if s.copies == nil {
			http.NotFound(w, r)
			return
		}
		http.StripPrefix(strings.TrimSuffix(GitPrefix, "/"), s.copies.Handler()).ServeHTTP(w, r)
		return
	}
	given, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || subtle.ConstantTimeCompare([]byte(given), []byte(s.key)) != 1 {
		reason := "wrong key"
		if !ok {
			reason = "no key"
		}
		s.logger.Warn("gateway refused a request", "method", r.Method, "path", r.URL.Path, "reason", reason)
		s.writeError(w, errorWire{Kind: kindKeyRefused, Message: "the gateway's key is missing or wrong"})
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
		r = r.WithContext(context.WithValue(r.Context(), identityClientKey{}, client))
	}
	s.mux.ServeHTTP(w, r)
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
		RunID: runID, Repo: body.Repo, Branch: body.Branch, PR: body.PR, Tools: body.Tools, Identity: body.Identity,
		Until: body.Until,
	}
	if err := s.copies.GrantRun(r.Context(), grant); err != nil {
		s.writeError(w, errorWire{Kind: kindBadRequest, Message: err.Error()})
		return
	}
	s.answerValue(w, "grant run", doneWire{})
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
	s.answerWrite(w, r, "open pull request", pr, err)
}

func (s *Server) checks(w http.ResponseWriter, r *http.Request) {
	checks, err := s.githubOf(r).Checks(r.Context(), repoOf(r), r.PathValue("sha"))
	s.answer(w, r, "checks", checks, err)
}

func (s *Server) defaultBranch(w http.ResponseWriter, r *http.Request) {
	branch, err := s.githubOf(r).DefaultBranch(r.Context(), repoOf(r))
	s.answer(w, r, "default branch", defaultBranchWire{DefaultBranch: branch}, err)
}

func (s *Server) findPullRequest(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	pr, err := s.githubOf(r).FindPullRequest(r.Context(), repoOf(r), query.Get("owner"), query.Get("branch"))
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

func (s *Server) createIssue(w http.ResponseWriter, r *http.Request) {
	var body createIssueWire
	if !s.decode(w, r, "CreateIssue", &body) {
		return
	}
	created, err := s.githubOf(r).CreateIssue(r.Context(), repoOf(r), body.Title, body.Body)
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
