package gateway_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

func TestGateway_AnswersNoMessageOfGitHubThatHoldsTheTokenInAnotherForm(t *testing.T) {
	const token = "ghp_secret_token_1234"
	for _, tc := range []struct{ name, body string }{
		{"base64 in the message", `{"message":"refused ` + tokenBase64(token) + `"}`},
		{"base64 in an error's message", `{"message":"Unprocessable","errors":[{"message":"` + tokenBase64(token) + `"}]}`},
		{"an underscore escaped twice", `{"message":"refused ghp\\u005fsecret\\u005ftoken\\u005f1234"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a gateway, logging to logs, in front of a stand-in GitHub whose refusal holds the token in that form
			server := refusingReviews(t, tc.body)
			direct := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: envToken{token: token}}
			var logs safeBuffer
			var bodies recordingTransport
			client := throughGateway(t, direct, &logs)
			client.HTTP = &http.Client{Transport: &bodies}

			// When posting a review through the gateway
			_, err := client.CreateReview(t.Context(), "acme/widgets", 5, "old", "COMMENT", "Two notes", nil)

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
