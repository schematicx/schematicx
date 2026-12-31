package gateway_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/http/httputil"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/gatewayjobs"
	"github.com/schematicx/schematicx/internal/github"
)

type write struct {
	name string
	// path is the path at GitHub the write goes to.
	path string
	call func(ctx context.Context, c *gateway.Client) error
}

var writes = []write{
	{
		name: "a pull request",
		path: "/repos/acme/widgets/pulls",
		call: func(ctx context.Context, c *gateway.Client) error {
			_, err := c.OpenPullRequest(ctx, "acme/widgets", "Probe", "factory/G-1", "main", "Text")
			return err
		},
	},
	{
		name: "a merge",
		path: "/repos/acme/widgets/pulls/5/merge",
		call: func(ctx context.Context, c *gateway.Client) error {
			_, err := c.MergePullRequest(ctx, "acme/widgets", 5, "abc")
			return err
		},
	},
	{
		name: "a comment",
		path: "/repos/acme/widgets/issues/5/comments",
		call: func(ctx context.Context, c *gateway.Client) error {
			return c.CreateComment(ctx, "acme/widgets", 5, "Looks good")
		},
	},
	{
		name: "a comment on a ticket",
		path: "/repos/acme/widgets/issues/5/comments",
		call: func(ctx context.Context, c *gateway.Client) error {
			return github.IssueTracker{Client: c}.Comment(ctx, "acme/widgets#5", "Looks good")
		},
	},
	{
		name: "a new issue",
		path: "/repos/acme/widgets/issues",
		call: func(ctx context.Context, c *gateway.Client) error {
			_, err := c.CreateIssue(ctx, "acme/widgets", "New", "Text")
			return err
		},
	},
	{
		name: "a label",
		path: "/repos/acme/widgets/issues/7/labels",
		call: func(ctx context.Context, c *gateway.Client) error {
			return c.AddLabels(ctx, "acme/widgets", 7, "factory:build")
		},
	},
	{
		name: "a sub-issue",
		path: "/repos/acme/widgets/issues/7/sub_issues",
		call: func(ctx context.Context, c *gateway.Client) error {
			return c.AddSubIssue(ctx, "acme/widgets", 7, 80)
		},
	},
	{
		name: "a blocker",
		path: "/repos/acme/widgets/issues/8/dependencies/blocked_by",
		call: func(ctx context.Context, c *gateway.Client) error {
			return c.AddBlockedBy(ctx, "acme/widgets", 8, 100)
		},
	},
}

// cuttingStandIn is a GitHub that takes every request in and breaks its connection without an answer, counting them.
func cuttingStandIn(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		requests.Add(1)
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

// countingStandIn is standIn counting the requests to path.
func countingStandIn(t *testing.T, path string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	inner, _ := standIn(t, "ghp_echoed_token_5678")
	target, err := url.Parse(inner.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == path {
			requests.Add(1)
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

// losingTaker takes jobs with next and loses every answer the gateway hands in, calling lost each time.
type losingTaker struct {
	next gateway.JobTaker
	lost func()
}

func (l losingTaker) Announce(ctx context.Context, settings gatewayjobs.Settings) error {
	return l.next.Announce(ctx, settings)
}

func (l losingTaker) Take(ctx context.Context) (gatewayjobs.Job, bool, error) {
	return l.next.Take(ctx)
}

func (l losingTaker) Wanted(ctx context.Context, job gatewayjobs.Job) (bool, error) {
	return l.next.Wanted(ctx, job)
}

func (l losingTaker) Answer(context.Context, gatewayjobs.Job, gatewayjobs.Answer) (bool, error) {
	l.lost()
	return false, errors.New("answer lost")
}

func TestGateway_AnswersAWriteWhoseAnswerFromGitHubIsLostAsAnUnknownOutcomeSentOnce(t *testing.T) {
	for _, tc := range writes {
		t.Run(tc.name, func(t *testing.T) {
			// Given a gateway in front of a GitHub that takes the write in and breaks the connection unanswered
			standin, requests := cuttingStandIn(t)
			client := throughGateway(t, githubClient(standin), io.Discard)

			// When sending the write through the gateway
			err := tc.call(t.Context(), client)

			// Then it is an unknown outcome, and GitHub got it once
			var unknown *gateway.OutcomeUnknownError
			if !errors.As(err, &unknown) || requests.Load() != 1 {
				t.Errorf("%s = %v after %d requests to GitHub, want *gateway.OutcomeUnknownError after 1", tc.name, err,
					requests.Load())
			}
		})
	}
}

func TestClient_AnswersAWriteWhoseAnswerFromTheGatewayIsLostAsAnUnknownOutcomeSentOnce(t *testing.T) {
	for _, tc := range writes {
		t.Run(tc.name, func(t *testing.T) {
			// Given a gateway in front of a GitHub that carries the write out, taking its jobs with a taker that loses
			// every answer it hands in, and an engine that stops waiting once an answer is lost
			standin, requests := countingStandIn(t, tc.path)
			gw, err := gateway.NewServer(githubClient(standin), slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			client, served, _ := jobBoard(t, gw)
			ctx, stopWaiting := context.WithCancel(t.Context())
			defer stopWaiting()
			pull(t, gw, losingTaker{next: takerAt(served, served.URL), lost: stopWaiting})

			// When sending the write as a job
			err = tc.call(ctx, client)

			// Then it is an unknown outcome, and GitHub got it once
			var unknown *gateway.OutcomeUnknownError
			if !errors.As(err, &unknown) || requests.Load() != 1 {
				t.Errorf("%s = %v after %d requests to GitHub, want *gateway.OutcomeUnknownError after 1", tc.name, err,
					requests.Load())
			}
		})
	}
}

func TestGateway_AnswersAWriteGitHubDoesNotAnswerWithinTheExchangeTimeoutAsAnUnknownDeadline(t *testing.T) {
	// Given a gateway in front of a GitHub that takes a merge in and never answers it
	var requests atomic.Int32
	stalling := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		// The server notices the closed connection only once the body is read.
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	t.Cleanup(stalling.Close)
	client := throughGateway(t, githubClient(stalling), io.Discard)

	// When merging through the gateway under an exchange timeout
	ctx := github.WithExchangeTimeout(t.Context(), 50*time.Millisecond)
	_, err := client.MergePullRequest(ctx, "acme/widgets", 5, "abc")

	// Then it is an unknown outcome that is also a deadline exceeded, and GitHub got it once
	var unknown *gateway.OutcomeUnknownError
	if !errors.As(err, &unknown) || !errors.Is(err, context.DeadlineExceeded) || requests.Load() != 1 {
		t.Errorf("MergePullRequest = %v after %d requests to GitHub, want *gateway.OutcomeUnknownError and "+
			"context.DeadlineExceeded after 1", err, requests.Load())
	}
}

func TestGateway_AnswersAWriteThatNeverReachedGitHubAsUnreachableNotAsAnUnknownOutcome(t *testing.T) {
	// Given a gateway in front of a GitHub that refuses every connection
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	client := throughGateway(t, githubClient(closed), io.Discard)

	// When merging through the gateway
	_, err := client.MergePullRequest(t.Context(), "acme/widgets", 5, "abc")

	// Then GitHub is unreachable and the outcome is not unknown
	var unknown *gateway.OutcomeUnknownError
	var unreachable *url.Error
	if errors.As(err, &unknown) || !errors.As(err, &unreachable) {
		t.Errorf("MergePullRequest = %v, want a *url.Error that is no *gateway.OutcomeUnknownError", err)
	}
}

// sentBeforeWroteRequest is a transport that, like HTTP/2's, has GitHub get the whole request on a connection and then
// loses the answer before it reports the write done.
type sentBeforeWroteRequest struct {
	github http.Handler
}

func (s sentBeforeWroteRequest) RoundTrip(req *http.Request) (*http.Response, error) {
	if trace := httptrace.ContextClientTrace(req.Context()); trace != nil && trace.GotConn != nil {
		trace.GotConn(httptrace.GotConnInfo{})
	}
	s.github.ServeHTTP(httptest.NewRecorder(), req)
	return nil, errors.New("connection lost")
}

func TestGateway_AnswersAWriteGitHubGotBeforeItsWriteWasReportedAsAnUnknownOutcome(t *testing.T) {
	// Given a gateway in front of a GitHub that merges, over a transport that loses the answer after a connection was had
	// and before it reports the request written
	var requests atomic.Int32
	merges := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"sha":"merged"}`))
	})
	direct := &github.Client{
		BaseURL: "http://github.invalid", HTTP: &http.Client{Transport: sentBeforeWroteRequest{github: merges}},
		Tokens: envToken{token: "ghp_secret_token_1234"},
	}
	client := throughGateway(t, direct, io.Discard)

	// When merging through the gateway
	_, err := client.MergePullRequest(t.Context(), "acme/widgets", 5, "abc")

	// Then the outcome is unknown, and GitHub got the merge once
	var unknown *gateway.OutcomeUnknownError
	if !errors.As(err, &unknown) || requests.Load() != 1 {
		t.Errorf("MergePullRequest = %v after %d requests to GitHub, want *gateway.OutcomeUnknownError and 1 request",
			err, requests.Load())
	}
}

func TestGateway_AnswersAMergeGitHubAnswersWithABodyItCannotDecodeAsAnUnknownOutcome(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{name: "malformed JSON", body: `{"merged":`},
		{name: "JSON of the wrong type", body: `["merged"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a gateway in front of a GitHub that carries out a merge and answers 200 with a body of tc.name
			standin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(standin.Close)
			client := throughGateway(t, githubClient(standin), io.Discard)

			// When merging pull request 5 through the gateway
			_, err := client.MergePullRequest(t.Context(), "acme/widgets", 5, "abc")

			// Then the merge is an unknown outcome
			var unknown *gateway.OutcomeUnknownError
			if !errors.As(err, &unknown) {
				t.Errorf("MergePullRequest = %v, want *gateway.OutcomeUnknownError", err)
			}
		})
	}
}
