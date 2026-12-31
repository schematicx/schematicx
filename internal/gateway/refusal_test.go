package gateway_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/github"
)

// refusingReviews is a stand-in GitHub that refuses every request with a 422 whose body is body.
func refusingReviews(t *testing.T, body string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestGateway_AnswersNoTokenThatGitHubsRefusalOfAWriteHolds(t *testing.T) {
	const token = "ghp_secret_token_1234"
	body := `{"message":"refused Bearer ` + token + `","errors":[{"message":"for ` + token + `"}]}`
	for _, tc := range []struct {
		name string
		call func(ctx context.Context, client *gateway.Client) (any, error)
	}{
		{"a review", func(ctx context.Context, client *gateway.Client) (any, error) {
			return client.CreateReview(ctx, "acme/widgets", 5, "old", "COMMENT", "Two notes", nil)
		}},
		{"a merge", func(ctx context.Context, client *gateway.Client) (any, error) {
			return client.MergePullRequest(ctx, "acme/widgets", 5, "abc")
		}},
		{"a branch update", func(ctx context.Context, client *gateway.Client) (any, error) {
			return client.UpdatePullRequestBranch(ctx, "acme/widgets", 5, "abc")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a gateway, logging to logs, in front of a stand-in GitHub whose refusals quote the token
			server := refusingReviews(t, body)
			direct := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: envToken{token: token}}
			var logs safeBuffer
			client, bodies := recorded(throughGateway(t, direct, &logs))

			// When sending the write through the gateway
			answer, err := tc.call(t.Context(), client)

			// Then the token is in neither the gateway's answer, what the client gives, nor the log
			for _, text := range []string{bodies.String(), fmt.Sprint(answer, err), logs.String()} {
				if strings.Contains(text, token) {
					t.Errorf("%q holds the token", text)
				}
			}
		})
	}
}

func TestGateway_QuotesGitHubsMessageOfARefusedReviewWhoseBodyIsLongOrQuoted(t *testing.T) {
	long := `{"message":"Pull request review thread line must be part of the diff","errors":[` +
		strings.Repeat(`{"resource":"PullRequestReviewComment","code":"invalid","field":"line"},`, 20) +
		`{"resource":"PullRequestReviewComment","code":"invalid","field":"line"}]}`
	for _, tc := range []struct{ name, body, want string }{
		{"long", long, "Pull request review thread line must be part of the diff"},
		{"quoted", `{"message":"File \"a.go\" is not in the diff"}`, `File \"a.go\" is not in the diff`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a gateway in front of a stand-in GitHub refusing a review with that 422
			server := refusingReviews(t, tc.body)
			direct := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: envToken{token: "ghp_x_12345678"}}
			client := throughGateway(t, direct, io.Discard)

			// When posting the review through the gateway
			_, err := client.CreateReview(t.Context(), "acme/widgets", 5, "old", "COMMENT", "Two notes", nil)

			// Then the error quotes GitHub's message
			var status *github.StatusError
			if !errors.As(err, &status) || !strings.Contains(status.Detail, tc.want) {
				t.Errorf("CreateReview = %v, want a *github.StatusError quoting %q", err, tc.want)
			}
		})
	}
}

func TestGateway_RefusesAMergeInARepoOutsideItsMayMergeBeforeAnythingReachesGitHub(t *testing.T) {
	// Given a gateway that may merge only in acme/widgets, in front of a stand-in GitHub counting its requests
	var requests atomic.Int32
	standIn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(w, `{"merged":true,"sha":"merged"}`)
	}))
	t.Cleanup(standIn.Close)
	server, err := gateway.New(gateway.Tokens{GitHubURL: standIn.URL, Main: staticTokenSource("t")},
		gateway.Settings{MayMerge: []string{"acme/widgets"}}, noCopies(t), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	client := engineClient(t, server)

	// When the engine merges a pull request of acme/gadgets
	_, err = client.MergePullRequest(t.Context(), "acme/gadgets", 5, "abc")

	// Then the gateway refuses it naming the repo, and nothing reached GitHub
	var refused *gateway.MergeNotAllowedError
	if !errors.As(err, &refused) || refused.Repo != "acme/gadgets" {
		t.Errorf("MergePullRequest = %v, want a *gateway.MergeNotAllowedError naming acme/gadgets", err)
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("GitHub got %d requests, want none", n)
	}
}

func TestGateway_MergesInARepoItsMayMergeListsInAnyCase(t *testing.T) {
	// Given a gateway that may merge in acme/widgets, in front of a stand-in GitHub that merges
	standIn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"merged":true,"sha":"merged"}`)
	}))
	t.Cleanup(standIn.Close)
	server, err := gateway.New(gateway.Tokens{GitHubURL: standIn.URL, Main: staticTokenSource("t")},
		gateway.Settings{MayMerge: []string{"acme/widgets"}}, noCopies(t), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	client := engineClient(t, server)

	// When the engine merges a pull request of Acme/Widgets
	answer, err := client.MergePullRequest(t.Context(), "Acme/Widgets", 5, "abc")

	// Then GitHub merged it
	if err != nil || !answer.Merged {
		t.Errorf("MergePullRequest = %+v, %v; want merged", answer, err)
	}
}
