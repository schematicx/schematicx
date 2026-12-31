package gateway_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/github"
)

// envToken is a token from GITHUB_TOKEN, or err when err is set.
type envToken struct {
	token string
	err   error
}

func (e envToken) Token(ctx context.Context) (string, error) {
	token, _, err := e.SourcedToken(ctx)
	return token, err
}

func (e envToken) SourcedToken(context.Context) (string, string, error) {
	return e.token, github.SourceEnv, e.err
}

// pulls is what both a *github.Client and a *gateway.Client answer: every action of engine.Pulls and of
// github.IssueClient, and the list of open pull requests.
type pulls interface {
	engine.Pulls
	github.IssueClient
	ListOpenPullRequests(ctx context.Context, repo string) ([]github.PullRequest, error)
}

var (
	_ engine.Pulls       = (*github.Client)(nil)
	_ engine.Pulls       = (*gateway.Client)(nil)
	_ github.IssueClient = (*gateway.Client)(nil)
)

const pullJSON = `{"number":5,"html_url":"https://github.com/acme/widgets/pull/5","state":"open","title":"Probe",` +
	`"head":{"sha":"abc","ref":"factory/G-1"},"base":{"sha":"def"},"mergeable":true,"changed_files":2,` +
	`"user":{"login":"octo","type":"User"}}`

var mergeable = true

var wantPull = github.PullRequest{
	Number: 5, URL: "https://github.com/acme/widgets/pull/5", State: "open", Title: "Probe", HeadSHA: "abc",
	HeadRef: "factory/G-1", BaseSHA: "def", Mergeable: &mergeable, ChangedFiles: 2, Author: github.User{Login: "octo"},
}

// standIn is a GitHub for acme/widgets, whose refusals echo the token in their bodies and headers: acme/locked
// answers 401, acme/busy 429 asking for 30s, acme/spent 403 with no requests left, and pull request 404 and an
// opened PR from head taken are refused. A merge or branch update of a head other than abc is refused as moved, and a
// merge of PR 6 as its base modified; a reply to review thread PRRT_gone answers GraphQL errors.
func standIn(t *testing.T, token string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	refuse := func(w http.ResponseWriter, code int) {
		w.Header().Set("X-Echo", "Bearer "+token)
		http.Error(w, `{"message":"refused Bearer `+token+`","encoded":"`+tokenBase64(token)+`"}`, code)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/pulls/5", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, pullJSON)
	})
	mux.HandleFunc("GET /repos/acme/widgets/pulls/404", func(w http.ResponseWriter, _ *http.Request) {
		refuse(w, http.StatusNotFound)
	})
	mux.HandleFunc("GET /repos/acme/widgets/pulls", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("head") {
		case "acme:none":
			_, _ = io.WriteString(w, "[]")
		default:
			_, _ = io.WriteString(w, "["+pullJSON+"]")
		}
	})
	mux.HandleFunc("GET /repos/acme/widgets/contents/docs/README.md", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("ref") != "main" {
			refuse(w, http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, "# Widgets\n")
	})
	mux.HandleFunc("GET /repos/acme/widgets/compare/{range}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("range") != "def...abc" {
			refuse(w, http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, wantDiff)
	})
	mux.HandleFunc("GET /repos/acme/widgets/git/commits/abc", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"tree":{"sha":"tree1"}}`)
	})
	mux.HandleFunc("GET /repos/acme/widgets/pulls/5/reviews", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `[{"id":7,"user":{"login":"octo","type":"User"},"body":"Fine","state":"APPROVED",`+
			`"html_url":"https://github.com/acme/widgets/pull/5#review-7","commit_id":"abc",`+
			`"submitted_at":"2026-12-01T10:00:00Z"}]`)
	})
	mux.HandleFunc("GET /repos/acme/widgets/issues/5/comments", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `[{"id":9,"user":{"login":"octo","type":"User"},"body":"Rename it",`+
			`"html_url":"https://github.com/acme/widgets/pull/5#issuecomment-9","created_at":"2026-12-01T11:00:00Z"}]`)
	})
	mux.HandleFunc("POST /repos/acme/widgets/pulls/5/reviews", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			CommitID string `json:"commit_id"`
			Event    string `json:"event"`
			Comments []struct {
				Path string `json:"path"`
				Line int    `json:"line"`
			} `json:"comments"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.CommitID != "abc" ||
			body.Event != "COMMENT" || len(body.Comments) != 1 || body.Comments[0].Path != "a.go" ||
			body.Comments[0].Line != 3 {
			refuse(w, http.StatusUnprocessableEntity)
			return
		}
		_, _ = io.WriteString(w, `{"id":9,"html_url":"https://github.com/acme/widgets/pull/5#review-9"}`)
	})
	mux.HandleFunc("GET /repos/acme/widgets/pulls/5/files", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `[{"filename":"a.go","previous_filename":"b.go"},{"filename":"c.go"}]`)
	})
	mux.HandleFunc("PUT /repos/acme/widgets/pulls/{number}/merge", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			SHA string `json:"sha"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch {
		case r.PathValue("number") == "6":
			http.Error(w, `{"message":"Base branch was modified. Review and try the merge again."}`,
				http.StatusMethodNotAllowed)
		case body.SHA != "abc":
			http.Error(w, `{"message":"Head branch was modified. Review and try the merge again."}`,
				http.StatusConflict)
		default:
			_, _ = io.WriteString(w, `{"merged":true,"message":"Pull Request successfully merged"}`)
		}
	})
	mux.HandleFunc("PUT /repos/acme/widgets/pulls/5/update-branch", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ExpectedHeadSHA string `json:"expected_head_sha"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ExpectedHeadSHA != "abc" {
			http.Error(w, `{"message":"expected head sha didn't match current head ref."}`,
				http.StatusUnprocessableEntity)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"message":"Updating pull request branch."}`)
	})
	mux.HandleFunc("POST /repos/acme/widgets/issues/5/comments", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"id":11}`)
	})
	mux.HandleFunc("POST /graphql", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Query     string
			Variables map[string]any
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			refuse(w, http.StatusBadRequest)
			return
		}
		switch {
		case strings.Contains(body.Query, "reviewThreads("):
			_, _ = io.WriteString(w, reviewThreadsJSON)
		case strings.Contains(body.Query, "node(id:"):
			_, _ = io.WriteString(w, `{"data":{"node":{"comments":{"pageInfo":{"hasNextPage":false,"endCursor":""},`+
				`"nodes":[{"id":"C1","author":{"__typename":"Bot","login":"coderabbitai"},"body":"Fix it"},`+
				`{"id":"C2","author":null,"body":"Done"}]}}}}`)
		case body.Variables["thread"] == "PRRT_gone":
			_, _ = io.WriteString(w, `{"errors":[{"message":"Could not resolve to a node with the global id"}]}`)
		default:
			_, _ = io.WriteString(w, `{"data":{}}`)
		}
	})
	mux.HandleFunc("POST /repos/acme/widgets/pulls", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Head string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Head == "taken" {
			refuse(w, http.StatusUnprocessableEntity)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, pullJSON)
	})
	mux.HandleFunc("GET /repos/acme/widgets/commits/abc/check-runs", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"check_runs":[{"id":1,"name":"test","head_sha":"abc","status":"completed",`+
			`"conclusion":"failure","app":{"slug":"ci-app"},"output":{"title":"1 failed","summary":"TestFoo"}}]}`)
	})
	mux.HandleFunc("GET /repos/acme/widgets/commits/abc/status", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"statuses":[{"context":"lint","state":"pending"}]}`)
	})
	mux.HandleFunc("GET /repos/acme/widgets", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"default_branch":"main"}`)
	})
	mux.HandleFunc("/repos/acme/locked/", func(w http.ResponseWriter, _ *http.Request) {
		refuse(w, http.StatusUnauthorized)
	})
	mux.HandleFunc("/repos/acme/busy/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "30")
		refuse(w, http.StatusTooManyRequests)
	})
	mux.HandleFunc("/repos/acme/sealed/", func(w http.ResponseWriter, _ *http.Request) {
		refuse(w, http.StatusForbidden)
	})
	mux.HandleFunc("/repos/acme/spent/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("Retry-After", "7")
		refuse(w, http.StatusForbidden)
	})
	issueHandlers(mux, refuse)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

const wantDiff = "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-old\n+new\n"

const reviewThreadsJSON = `{"data":{"repository":{"pullRequest":{"reviewThreads":{` +
	`"pageInfo":{"hasNextPage":false,"endCursor":""},"nodes":[` +
	`{"id":"PRRT_1","path":"a.go","line":3,"isResolved":false,"firstComment":{"nodes":[]},` +
	`"comments":{"totalCount":1,"pageInfo":{"hasPreviousPage":false},` +
	`"nodes":[{"id":"C1","author":{"__typename":"Bot","login":"coderabbitai"},"body":"Fix it"}]}},` +
	`{"id":"PRRT_2","path":"b.go","line":null,"isResolved":true,"firstComment":{"nodes":[]},` +
	`"comments":{"totalCount":1,"pageInfo":{"hasPreviousPage":false},` +
	`"nodes":[{"id":"C3","author":{"__typename":"User","login":"octo"},"body":"Why?"}]}}]}}}}}`

// fileAnswer is FileAt's two answers as one value.
type fileAnswer struct {
	Content string
	Found   bool
}

func tokenBase64(token string) string { return base64.StdEncoding.EncodeToString([]byte(token)) }

// safeBuffer is a buffer that a server's goroutines may write to while a test reads it.
type safeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// recordingTransport sends with next and keeps every answer's body.
type recordingTransport struct {
	next   http.RoundTripper
	bodies safeBuffer
}

// recorded is client sending its calls through a recordingTransport.
func recorded(client *gateway.Client) (*gateway.Client, *recordingTransport) {
	bodies := &recordingTransport{}
	return gateway.Through(client, func(jobs http.RoundTripper) http.RoundTripper {
		bodies.next = jobs
		return bodies
	}), bodies
}

func (r *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	_, _ = r.bodies.Write(body)
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, err
}

func (r *recordingTransport) String() string { return r.bodies.String() }

// errorKind is what callers tell an error by: its github or gateway type and the facts they read from it.
type errorKind struct {
	Type           string
	NoSuchPull     bool
	NoToken        bool
	Code           int
	Method         string
	Path           string
	Source         string
	Wait           time.Duration
	OutcomeUnknown bool
	TooManySubs    bool
	TooManyBlocks  bool
	Permission     string
}

func kindOf(err error) *errorKind {
	if err == nil {
		return nil
	}
	kind := &errorKind{
		NoSuchPull: errors.Is(err, github.ErrNoSuchPullRequest), NoToken: errors.Is(err, github.ErrNoToken),
		TooManySubs: errors.Is(err, github.ErrTooManySubIssues), TooManyBlocks: errors.Is(err, github.ErrTooManyBlockers),
	}
	var limited *github.RateLimitError
	var unauthorized *github.UnauthorizedError
	var status *github.StatusError
	var unreadable *github.BodyReadError
	var unknown *gateway.OutcomeUnknownError
	var permission *github.PermissionError
	if errors.As(err, &permission) {
		kind.Permission = permission.Permission
	}
	if errors.As(err, &status) {
		kind.Type, kind.Code, kind.Method, kind.Path = "status", status.Code, status.Method, status.Path
	}
	switch {
	case errors.As(err, &limited):
		kind.Type, kind.Wait = "rate limit", limited.Wait
	case errors.As(err, &unauthorized):
		kind.Type, kind.Source = "unauthorized", unauthorized.Source
	case errors.As(err, &unreadable):
		kind.Type = "unreadable"
	case errors.As(err, &unknown):
		kind.OutcomeUnknown = true
	}
	return kind
}

// throughGateway is a gateway.Client of a Server calling GitHub with direct, logging to logs.
func throughGateway(t *testing.T, direct *github.Client, logs io.Writer) *gateway.Client {
	t.Helper()
	server, err := gateway.NewServer(direct, slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return engineClient(t, server)
}

type gatewayCase struct {
	name     string
	tokenErr error
	call     func(ctx context.Context, p pulls) (any, error)
	want     any
	wantErr  *errorKind
}

var pullCases = []gatewayCase{
	{
		name: "PullRequest answers the pull request",
		call: func(ctx context.Context, p pulls) (any, error) { return p.PullRequest(ctx, "acme/widgets", 5) },
		want: wantPull,
	},
	{
		name: "PullRequest answers a 404 as no such pull request",
		call: func(ctx context.Context, p pulls) (any, error) { return p.PullRequest(ctx, "acme/widgets", 404) },
		want: github.PullRequest{},
		wantErr: &errorKind{
			Type: "status", NoSuchPull: true, Code: 404, Method: "GET", Path: "/repos/acme/widgets/pulls/404",
		},
	},
	{
		name: "Checks answers the check runs and statuses",
		call: func(ctx context.Context, p pulls) (any, error) { return p.Checks(ctx, "acme/widgets", "abc") },
		want: []github.Check{{Name: "test", Failed: true}, {Name: "lint", Pending: true}},
	},
	{
		name: "FailedChecks answers the failed check runs with their output",
		call: func(ctx context.Context, p pulls) (any, error) { return p.FailedChecks(ctx, "acme/widgets", "abc") },
		want: github.FailedCheckList{Checks: []github.CheckFailure{{Name: "test", Summary: "1 failed\n\nTestFoo"}}},
	},
	{
		name: "ListOpenPullRequests answers the open pull requests",
		call: func(ctx context.Context, p pulls) (any, error) { return p.ListOpenPullRequests(ctx, "acme/widgets") },
		want: []github.PullRequest{wantPull},
	},
	{
		name: "OpenPullRequest answers the opened pull request",
		call: func(ctx context.Context, p pulls) (any, error) {
			return p.OpenPullRequest(ctx, "acme/widgets", "Probe", "factory/G-1", "main", "Body")
		},
		want: wantPull,
	},
	{
		name: "OpenPullRequest answers a 422 as GitHub's refusal",
		call: func(ctx context.Context, p pulls) (any, error) {
			return p.OpenPullRequest(ctx, "acme/widgets", "Probe", "taken", "main", "Body")
		},
		want:    github.PullRequest{},
		wantErr: &errorKind{Type: "status", Code: 422, Method: "POST", Path: "/repos/acme/widgets/pulls"},
	},
	{
		name: "DefaultBranch answers the default branch",
		call: func(ctx context.Context, p pulls) (any, error) { return p.DefaultBranch(ctx, "acme/widgets") },
		want: "main",
	},
	{
		name: "FindPullRequest answers the branch's pull request",
		call: func(ctx context.Context, p pulls) (any, error) {
			return p.FindPullRequest(ctx, "acme/widgets", "acme", "factory/G-1")
		},
		want: &wantPull,
	},
	{
		name: "FindPullRequest answers nil for a branch without one",
		call: func(ctx context.Context, p pulls) (any, error) {
			return p.FindPullRequest(ctx, "acme/widgets", "acme", "none")
		},
		want: (*github.PullRequest)(nil),
	},
	{
		name: "FileAt answers the file's content",
		call: func(ctx context.Context, p pulls) (any, error) {
			content, found, err := p.FileAt(ctx, "acme/widgets", "docs/README.md", "main")
			return fileAnswer{content, found}, err
		},
		want: fileAnswer{Content: "# Widgets\n", Found: true},
	},
	{
		name: "FileAt answers not found for a ref without the file",
		call: func(ctx context.Context, p pulls) (any, error) {
			content, found, err := p.FileAt(ctx, "acme/widgets", "docs/README.md", "old")
			return fileAnswer{content, found}, err
		},
		want: fileAnswer{},
	},
	{
		name: "CompareDiff answers the diff",
		call: func(ctx context.Context, p pulls) (any, error) {
			return p.CompareDiff(ctx, "acme/widgets", "def", "abc")
		},
		want: wantDiff,
	},
	{
		name: "CommitTree answers the commit's tree",
		call: func(ctx context.Context, p pulls) (any, error) { return p.CommitTree(ctx, "acme/widgets", "abc") },
		want: "tree1",
	},
	{
		name: "ReviewThreads answers the threads from GraphQL",
		call: func(ctx context.Context, p pulls) (any, error) { return p.ReviewThreads(ctx, "acme/widgets", 5) },
		want: []github.ReviewThread{
			{
				ID: "PRRT_1", Path: "a.go", Line: 3,
				Comments: []github.ReviewComment{
					{ID: "C1", Author: "coderabbitai[bot]", AuthorIsBot: true, Body: "Fix it"},
				},
			},
			{
				ID: "PRRT_2", Path: "b.go", Resolved: true,
				Comments: []github.ReviewComment{{ID: "C3", Author: "octo", Body: "Why?"}},
			},
		},
	},
	{
		name: "ReviewThreadComments answers the thread's comments from GraphQL",
		call: func(ctx context.Context, p pulls) (any, error) { return p.ReviewThreadComments(ctx, "PRRT_1") },
		want: []github.ReviewComment{
			{ID: "C1", Author: "coderabbitai[bot]", AuthorIsBot: true, Body: "Fix it"}, {ID: "C2", Body: "Done"},
		},
	},
	{
		name: "Reviews answers the reviews",
		call: func(ctx context.Context, p pulls) (any, error) { return p.Reviews(ctx, "acme/widgets", 5) },
		want: []github.Review{{
			ID: 7, Author: "octo", Body: "Fine", URL: "https://github.com/acme/widgets/pull/5#review-7",
			State: "APPROVED", CommitID: "abc", SubmittedAt: "2026-12-01T10:00:00Z",
		}},
	},
	{
		name: "PullRequestFiles answers the files with a rename's old name",
		call: func(ctx context.Context, p pulls) (any, error) { return p.PullRequestFiles(ctx, "acme/widgets", 5) },
		want: []github.PullRequestFile{{Filename: "a.go", PreviousFilename: "b.go"}, {Filename: "c.go"}},
	},
	{
		name: "MergePullRequest answers the merge",
		call: func(ctx context.Context, p pulls) (any, error) {
			return p.MergePullRequest(ctx, "acme/widgets", 5, "abc")
		},
		want: github.MergeAnswer{Merged: true, Status: 200, Message: "Pull Request successfully merged"},
	},
	{
		name: "MergePullRequest answers a 405 as GitHub's refusal, not an error",
		call: func(ctx context.Context, p pulls) (any, error) {
			return p.MergePullRequest(ctx, "acme/widgets", 6, "abc")
		},
		want: github.MergeAnswer{Status: 405, Message: "Base branch was modified. Review and try the merge again."},
	},
	{
		name: "MergePullRequest answers a 409 as GitHub's refusal, not an error",
		call: func(ctx context.Context, p pulls) (any, error) {
			return p.MergePullRequest(ctx, "acme/widgets", 5, "moved")
		},
		want: github.MergeAnswer{Status: 409, Message: "Head branch was modified. Review and try the merge again."},
	},
	{
		name: "UpdatePullRequestBranch answers GitHub's 202",
		call: func(ctx context.Context, p pulls) (any, error) {
			return p.UpdatePullRequestBranch(ctx, "acme/widgets", 5, "abc")
		},
		want: github.UpdateAnswer{Status: 202, Message: "Updating pull request branch."},
	},
	{
		name: "UpdatePullRequestBranch answers a 422 as GitHub's refusal, not an error",
		call: func(ctx context.Context, p pulls) (any, error) {
			return p.UpdatePullRequestBranch(ctx, "acme/widgets", 5, "moved")
		},
		want: github.UpdateAnswer{Status: 422, Message: "expected head sha didn't match current head ref."},
	},
	{
		name: "CreateComment posts the comment",
		call: func(ctx context.Context, p pulls) (any, error) {
			return nil, p.CreateComment(ctx, "acme/widgets", 5, "Looks good")
		},
	},
	{
		name: "CreateComment answers a 401 as the token refused",
		call: func(ctx context.Context, p pulls) (any, error) {
			return nil, p.CreateComment(ctx, "acme/locked", 5, "Looks good")
		},
		wantErr: &errorKind{Type: "unauthorized", Source: github.SourceEnv},
	},
	{
		name: "ReplyToReviewThread posts the reply",
		call: func(ctx context.Context, p pulls) (any, error) {
			return nil, p.ReplyToReviewThread(ctx, "PRRT_1", "Fixed")
		},
	},
	{
		name: "ReplyToReviewThread answers GraphQL errors as an error",
		call: func(ctx context.Context, p pulls) (any, error) {
			return nil, p.ReplyToReviewThread(ctx, "PRRT_gone", "Fixed")
		},
		wantErr: &errorKind{},
	},
	{
		name: "ResolveReviewThread resolves the thread",
		call: func(ctx context.Context, p pulls) (any, error) { return nil, p.ResolveReviewThread(ctx, "PRRT_1") },
	},
	{
		name: "CreateReview answers the created review",
		call: func(ctx context.Context, p pulls) (any, error) {
			return p.CreateReview(ctx, "acme/widgets", 5, "abc", "COMMENT", "Two notes",
				[]github.ReviewLineComment{{Path: "a.go", Line: 3, Body: "Name this"}})
		},
		want: github.CreatedReview{ID: 9, URL: "https://github.com/acme/widgets/pull/5#review-9"},
	},
	{
		name: "CreateReview answers a 422 as GitHub's refusal",
		call: func(ctx context.Context, p pulls) (any, error) {
			return p.CreateReview(ctx, "acme/widgets", 5, "old", "COMMENT", "Two notes", nil)
		},
		want:    github.CreatedReview{},
		wantErr: &errorKind{Type: "status", Code: 422, Method: "POST", Path: "/repos/acme/widgets/pulls/5/reviews"},
	},
	{
		name: "a 429 on a write is the rate limit with its wait",
		call: func(ctx context.Context, p pulls) (any, error) {
			return nil, p.CreateComment(ctx, "acme/busy", 5, "Looks good")
		},
		wantErr: &errorKind{
			Type: "rate limit", Code: 429, Method: "POST", Path: "/repos/acme/busy/issues/5/comments",
			Wait: 30 * time.Second,
		},
	},
	{
		name: "a 429 on a merge is the rate limit with its wait, not GitHub's refusal",
		call: func(ctx context.Context, p pulls) (any, error) {
			return p.MergePullRequest(ctx, "acme/busy", 5, "abc")
		},
		want: github.MergeAnswer{},
		wantErr: &errorKind{
			Type: "rate limit", Code: 429, Method: "PUT", Path: "/repos/acme/busy/pulls/5/merge", Wait: 30 * time.Second,
		},
	},
	{
		name: "a 429 on a branch update is the rate limit with its wait, not GitHub's refusal",
		call: func(ctx context.Context, p pulls) (any, error) {
			return p.UpdatePullRequestBranch(ctx, "acme/busy", 5, "abc")
		},
		want: github.UpdateAnswer{},
		wantErr: &errorKind{
			Type: "rate limit", Code: 429, Method: "PUT", Path: "/repos/acme/busy/pulls/5/update-branch",
			Wait: 30 * time.Second,
		},
	},
	{
		name:    "a 401 is the token refused, with its source",
		call:    func(ctx context.Context, p pulls) (any, error) { return p.DefaultBranch(ctx, "acme/locked") },
		want:    "",
		wantErr: &errorKind{Type: "unauthorized", Source: github.SourceEnv},
	},
	{
		name: "a 429 is the rate limit with its wait",
		call: func(ctx context.Context, p pulls) (any, error) { return p.ListOpenPullRequests(ctx, "acme/busy") },
		want: []github.PullRequest(nil),
		wantErr: &errorKind{
			Type: "rate limit", Code: 429, Method: "GET", Path: "/repos/acme/busy/pulls", Wait: 30 * time.Second,
		},
	},
	{
		name: "a 403 with no requests left is the rate limit with its wait",
		call: func(ctx context.Context, p pulls) (any, error) { return p.Checks(ctx, "acme/spent", "abc") },
		want: []github.Check(nil),
		wantErr: &errorKind{
			Type: "rate limit", Code: 403, Method: "GET", Path: "/repos/acme/spent/commits/abc/check-runs",
			Wait: 7 * time.Second,
		},
	},
	{
		name: "a 403 on the check runs is the Checks: read permission missing",
		call: func(ctx context.Context, p pulls) (any, error) { return p.FailedChecks(ctx, "acme/sealed", "abc") },
		want: github.FailedCheckList{},
		wantErr: &errorKind{
			Type: "status", Code: 403, Method: "GET", Path: "/repos/acme/sealed/commits/abc/check-runs",
			Permission: "Checks: read",
		},
	},
	{
		name:     "no token is github.ErrNoToken",
		tokenErr: github.ErrNoToken,
		call:     func(ctx context.Context, p pulls) (any, error) { return p.PullRequest(ctx, "acme/widgets", 5) },
		want:     github.PullRequest{},
		wantErr:  &errorKind{NoToken: true},
	},
}

func TestGateway_AnswersEveryActionAsGitHubDoesDirectly(t *testing.T) {
	for _, tc := range gatewayCases {
		for _, through := range []string{"directly", "through the gateway"} {
			t.Run(tc.name+" "+through, func(t *testing.T) {
				// Given a stand-in GitHub, read directly or through a gateway
				server, _ := standIn(t, "ghp_secret_token_1234")
				direct := &github.Client{
					BaseURL: server.URL, HTTP: server.Client(),
					Tokens: envToken{token: "ghp_secret_token_1234", err: tc.tokenErr},
				}
				var p pulls = direct
				if through == "through the gateway" {
					p = throughGateway(t, direct, io.Discard)
				}

				// When calling the action
				got, err := tc.call(t.Context(), p)

				// Then the answer and the kind of error are the expected ones
				if diff := cmp.Diff(tc.want, got); diff != "" {
					t.Errorf("answer (-want +got):\n%s", diff)
				}
				if diff := cmp.Diff(tc.wantErr, kindOf(err)); diff != "" {
					t.Errorf("error %v (-want +got):\n%s", err, diff)
				}
			})
		}
	}
}

func TestGateway_RefusesAJobWithoutTheKeyBeforeReachingGitHub(t *testing.T) {
	for _, tc := range []struct {
		name          string
		authorization string
	}{
		{name: "no key"},
		{name: "a wrong key", authorization: "Bearer not-the-key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a gateway in front of a stand-in GitHub, logging to logs
			standin, requests := standIn(t, "ghp_secret_token_1234")
			var logs safeBuffer
			server, err := gateway.NewServer(githubClient(standin), slog.New(slog.NewTextHandler(&logs, nil)))
			if err != nil {
				t.Fatal(err)
			}

			// When it carries out the job of reading pull request 5 with the authorization
			header := http.Header{}
			if tc.authorization != "" {
				header.Set("Authorization", tc.authorization)
			}
			answer := gateway.ServeJob(server, http.MethodGet, "/gateway/v1/repos/acme/widgets/pulls/5", header)

			// Then the gateway answers 401, GitHub is never asked, and the log does not hold the key that was sent
			if answer.Status != http.StatusUnauthorized || requests.Load() != 0 {
				t.Errorf("status %d, %d requests to GitHub; want 401 and none", answer.Status, requests.Load())
			}
			if logs.String() == "" || strings.Contains(logs.String(), "not-the-key") {
				t.Errorf("log = %q, want a line about the refusal without the key", logs.String())
			}
		})
	}
}

func TestGateway_AnswersNoTextOfGitHubThatEchoesTheToken(t *testing.T) {
	const token = "ghp_secret_token_1234"
	for _, tc := range gatewayCases {
		if tc.wantErr == nil || tc.tokenErr != nil {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			// Given a gateway, logging to logs, in front of a stand-in GitHub whose refusals echo the token
			server, _ := standIn(t, token)
			direct := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: envToken{token: token}}
			var logs safeBuffer
			client, bodies := recorded(throughGateway(t, direct, &logs))

			// When calling the action through the gateway
			_, err := tc.call(t.Context(), client)

			// Then no form of the token is in the gateway's answer, the error's text or the log
			for _, text := range []string{bodies.String(), err.Error(), logs.String()} {
				for _, form := range []string{token, tokenBase64(token), "secret"} {
					if strings.Contains(text, form) {
						t.Errorf("%q holds %q", text, form)
					}
				}
			}
		})
	}
}

func TestClient_AnswersAnAnswerCutOffMidBodyAsAnUnknownOutcomeAndSendsOnce(t *testing.T) {
	// Given a board of jobs whose answer to every job breaks off in the middle of its body
	var sent atomic.Int32
	broken := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		sent.Add(1)
		body := io.MultiReader(strings.NewReader(`{"Number":5,"Ti`), iotest.ErrReader(io.ErrUnexpectedEOF))
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(body), Request: req},
			nil
	})
	client := clientOf(t, broken)

	// When reading pull request 5
	_, err := client.PullRequest(t.Context(), "acme/widgets", 5)

	// Then the read is an unknown outcome, sent once
	var unknown *gateway.OutcomeUnknownError
	if !errors.As(err, &unknown) || sent.Load() != 1 {
		t.Errorf("PullRequest = %v after %d requests, want *gateway.OutcomeUnknownError after 1", err, sent.Load())
	}
}

// roundTripFunc is a board of jobs answering each with itself.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// clientOf is a gateway client, holding a key of its own, that sends its calls on jobs.
func clientOf(t *testing.T, jobs http.RoundTripper) *gateway.Client {
	t.Helper()
	gw, err := gateway.NewServer(&github.Client{}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return gw.Client(jobs)
}

func githubClient(server *httptest.Server) *github.Client {
	return &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: envToken{token: "ghp_secret_token_1234"}}
}

func TestGateway_AnswersARefusalWithGitHubsMessageAsGitHubDoesDirectly(t *testing.T) {
	for _, through := range []string{"directly", "through the gateway"} {
		t.Run(through, func(t *testing.T) {
			// Given a stand-in GitHub that refuses a review of an old commit with a 422 whose message echoes the token,
			// read directly or through a gateway
			const token = "ghp_secret_token_1234"
			server, _ := standIn(t, token)
			direct := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: envToken{token: token}}
			var p pulls = direct
			if through == "through the gateway" {
				p = throughGateway(t, direct, io.Discard)
			}

			// When posting the review
			_, err := p.CreateReview(t.Context(), "acme/widgets", 5, "old", "COMMENT", "Two notes", nil)

			// Then the error quotes GitHub's message with the token taken out
			var status *github.StatusError
			if !errors.As(err, &status) || !strings.Contains(status.Detail, "refused Bearer [token]") {
				t.Errorf("CreateReview = %v, want a *github.StatusError quoting %q", err, "refused Bearer [token]")
			}
		})
	}
}
