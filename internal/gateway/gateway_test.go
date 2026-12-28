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
	"time"

	"github.com/google/go-cmp/cmp"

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

// pulls is what both a *github.Client and a *gateway.Client answer.
type pulls interface {
	PullRequest(ctx context.Context, repo string, number int) (github.PullRequest, error)
	Checks(ctx context.Context, repo, sha string) ([]github.Check, error)
	ListOpenPullRequests(ctx context.Context, repo string) ([]github.PullRequest, error)
	OpenPullRequest(ctx context.Context, repo, title, head, base, body string) (github.PullRequest, error)
	DefaultBranch(ctx context.Context, repo string) (string, error)
}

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
// opened PR from head taken are refused.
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
	mux.HandleFunc("GET /repos/acme/widgets/pulls", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "["+pullJSON+"]")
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
		_, _ = io.WriteString(w, `{"check_runs":[{"name":"test","status":"completed","conclusion":"failure"}]}`)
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
	mux.HandleFunc("/repos/acme/spent/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("Retry-After", "7")
		refuse(w, http.StatusForbidden)
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server, &requests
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

// recordingTransport sends with http.DefaultTransport and keeps every answer's body.
type recordingTransport struct{ bodies safeBuffer }

func (r *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req)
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
}

func kindOf(err error) *errorKind {
	if err == nil {
		return nil
	}
	kind := &errorKind{
		NoSuchPull: errors.Is(err, github.ErrNoSuchPullRequest), NoToken: errors.Is(err, github.ErrNoToken),
	}
	var limited *github.RateLimitError
	var unauthorized *github.UnauthorizedError
	var status *github.StatusError
	var unreadable *github.BodyReadError
	var unknown *gateway.OutcomeUnknownError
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
	served := httptest.NewServer(server)
	t.Cleanup(served.Close)
	return server.Client(served.URL, served.Client())
}

type gatewayCase struct {
	name     string
	tokenErr error
	call     func(ctx context.Context, p pulls) (any, error)
	want     any
	wantErr  *errorKind
}

var gatewayCases = []gatewayCase{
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

func TestGateway_RefusesARequestWithoutTheKeyBeforeReachingGitHub(t *testing.T) {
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
			client := throughGateway(t, githubClient(standin), &logs)

			// When reading pull request 5 with the authorization
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
				client.BaseURL+"/gateway/v1/repos/acme/widgets/pulls/5", nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.authorization != "" {
				req.Header.Set("Authorization", tc.authorization)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()

			// Then the gateway answers 401, GitHub is never asked, and the log does not hold the key that was sent
			if resp.StatusCode != http.StatusUnauthorized || requests.Load() != 0 {
				t.Errorf("status %d, %d requests to GitHub; want 401 and none", resp.StatusCode, requests.Load())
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
			var bodies recordingTransport
			client := throughGateway(t, direct, &logs)
			client.HTTP = &http.Client{Transport: &bodies}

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
	// Given a gateway whose answer to every request breaks off in the middle of its body
	var sent atomic.Int32
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sent.Add(1)
		w.Header().Set("Content-Length", "1000")
		_, _ = io.WriteString(w, `{"Number":5,"Ti`)
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(broken.Close)
	client := clientOf(t, broken)

	// When reading pull request 5
	_, err := client.PullRequest(t.Context(), "acme/widgets", 5)

	// Then the read is an unknown outcome, sent once
	var unknown *gateway.OutcomeUnknownError
	if !errors.As(err, &unknown) || sent.Load() != 1 {
		t.Errorf("PullRequest = %v after %d requests, want *gateway.OutcomeUnknownError after 1", err, sent.Load())
	}
}

func TestClient_SendsOnceWhenTheGatewayClosesTheConnectionWithoutAnAnswer(t *testing.T) {
	// Given a gateway that answers its first request and closes the connection of every later one unanswered
	var sent atomic.Int32
	closing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if sent.Add(1) == 1 {
			_, _ = io.WriteString(w, `{"Number":5}`)
			return
		}
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(closing.Close)
	client := clientOf(t, closing)

	// When reading pull request 5 twice
	_, first := client.PullRequest(t.Context(), "acme/widgets", 5)
	_, second := client.PullRequest(t.Context(), "acme/widgets", 5)

	// Then the second read is an unknown outcome, and the gateway got each read once
	var unknown *gateway.OutcomeUnknownError
	if first != nil || !errors.As(second, &unknown) || sent.Load() != 2 {
		t.Errorf("PullRequest = %v, %v after %d requests; want nil, *gateway.OutcomeUnknownError after 2", first,
			second, sent.Load())
	}
}

// clientOf is a gateway client, holding a key of its own, of the gateway served by server.
func clientOf(t *testing.T, server *httptest.Server) *gateway.Client {
	t.Helper()
	gw, err := gateway.NewServer(&github.Client{}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return gw.Client(server.URL, server.Client())
}

func githubClient(server *httptest.Server) *github.Client {
	return &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: envToken{token: "ghp_secret_token_1234"}}
}
