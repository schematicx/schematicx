// Package gateway carries the engine's GitHub calls to the one program that holds GitHub's token: a Server that
// answers a fixed set of actions with a *github.Client, and a Client with the same methods that calls it.
package gateway

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/schematicx/schematicx/internal/github"
)

// Server answers the gateway's actions under /gateway/v1/ by calling GitHub with its client, for requests that carry
// its key as a bearer token.
type Server struct {
	github *github.Client
	key    string
	logger *slog.Logger
	mux    *http.ServeMux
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

// maxRequestBody bounds an action's request body; a pull request's body is far smaller.
const maxRequestBody = 1 << 20

// NewServer returns a gateway calling GitHub with gh, under a new random key that only Client hands out.
func NewServer(gh *github.Client, logger *slog.Logger) (*Server, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("make the gateway's key: %w", err)
	}
	s := &Server{github: gh, key: base64.RawURLEncoding.EncodeToString(b), logger: logger, mux: http.NewServeMux()}
	s.mux.HandleFunc("GET /gateway/v1/repos/{owner}/{repo}/pulls/{number}", s.pullRequest)
	s.mux.HandleFunc("GET /gateway/v1/repos/{owner}/{repo}/pulls", s.listOpenPullRequests)
	s.mux.HandleFunc("POST /gateway/v1/repos/{owner}/{repo}/pulls", s.openPullRequest)
	s.mux.HandleFunc("GET /gateway/v1/repos/{owner}/{repo}/commits/{sha}/checks", s.checks)
	s.mux.HandleFunc("GET /gateway/v1/repos/{owner}/{repo}/default-branch", s.defaultBranch)
	return s, nil
}

// Client returns a client of s served at baseURL, holding s's key, that sends with httpClient (nil means
// http.DefaultClient).
func (s *Server) Client(baseURL string, httpClient *http.Client) *Client {
	return &Client{BaseURL: strings.TrimSuffix(baseURL, "/"), key: s.key, HTTP: httpClient}
}

// ServeHTTP answers 401 to a request without s's key before anything reaches GitHub.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
	s.mux.ServeHTTP(w, r)
}

func repoOf(r *http.Request) string { return r.PathValue("owner") + "/" + r.PathValue("repo") }

func (s *Server) pullRequest(w http.ResponseWriter, r *http.Request) {
	number, err := strconv.Atoi(r.PathValue("number"))
	if err != nil {
		s.writeError(w, errorWire{Kind: kindBadRequest, Message: "the pull request's number is not a number"})
		return
	}
	pr, err := s.github.PullRequest(r.Context(), repoOf(r), number)
	s.answer(w, r, "pull request", pr, err)
}

func (s *Server) listOpenPullRequests(w http.ResponseWriter, r *http.Request) {
	pulls, err := s.github.ListOpenPullRequests(r.Context(), repoOf(r))
	s.answer(w, r, "list open pull requests", pulls, err)
}

func (s *Server) openPullRequest(w http.ResponseWriter, r *http.Request) {
	var body openPullRequestWire
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody)).Decode(&body); err != nil {
		s.writeError(w, errorWire{Kind: kindBadRequest, Message: "the body is not an OpenPullRequest action"})
		return
	}
	pr, err := s.github.OpenPullRequest(r.Context(), repoOf(r), body.Title, body.Head, body.Base, body.Body)
	s.answer(w, r, "open pull request", pr, err)
}

func (s *Server) checks(w http.ResponseWriter, r *http.Request) {
	checks, err := s.github.Checks(r.Context(), repoOf(r), r.PathValue("sha"))
	s.answer(w, r, "checks", checks, err)
}

func (s *Server) defaultBranch(w http.ResponseWriter, r *http.Request) {
	branch, err := s.github.DefaultBranch(r.Context(), repoOf(r))
	s.answer(w, r, "default branch", defaultBranchWire{DefaultBranch: branch}, err)
}

// answer writes value as JSON, or err as its kind; GitHub's text in err is neither answered nor logged.
func (s *Server) answer(w http.ResponseWriter, r *http.Request, action string, value any, err error) {
	if err != nil {
		wire := wireOf(err)
		s.logger.Warn("gateway action failed", "action", action, "repo", repoOf(r), "kind", wire.Kind,
			"code", wire.Code)
		s.writeError(w, wire)
		return
	}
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
