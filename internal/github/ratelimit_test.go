package github_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/github"
)

func TestPullRequest_AnswersARateLimitAsARateLimitErrorWithItsWait(t *testing.T) {
	for _, tc := range []struct {
		name    string
		code    int
		headers map[string]string
		want    time.Duration
	}{
		{name: "a 429 with Retry-After", code: http.StatusTooManyRequests, headers: map[string]string{
			"Retry-After": "30",
		}, want: 30 * time.Second},
		{name: "a 429 without a wait", code: http.StatusTooManyRequests, want: 0},
		{name: "a 403 with Retry-After", code: http.StatusForbidden, headers: map[string]string{
			"Retry-After": "12",
		}, want: 12 * time.Second},
		{
			name: "a 403 with no requests left, Retry-After before the reset", code: http.StatusForbidden,
			headers: map[string]string{
				"X-RateLimit-Remaining": "0", "Retry-After": "5",
				"X-RateLimit-Reset": strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10),
			}, want: 5 * time.Second,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a GitHub that answers the read of pull request #5 with the rate limit's status and headers
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				for name, value := range tc.headers {
					w.Header().Set(name, value)
				}
				http.Error(w, `{"message":"API rate limit exceeded"}`, tc.code)
			}))
			t.Cleanup(server.Close)
			client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

			// When reading pull request #5
			_, err := client.PullRequest(t.Context(), "acme/widgets", 5)

			// Then the error is a rate limit asking for the wait, and still the status GitHub answered
			var limited *github.RateLimitError
			if !errors.As(err, &limited) || limited.Wait != tc.want {
				t.Fatalf("PullRequest = %v, want a *github.RateLimitError waiting %s", err, tc.want)
			}
			var status *github.StatusError
			if !errors.As(err, &status) || status.Code != tc.code {
				t.Errorf("PullRequest = %v, want a *github.StatusError of %d", err, tc.code)
			}
		})
	}
}

func TestPullRequest_TakesTheWaitOfARateLimitWithoutRetryAfterFromItsReset(t *testing.T) {
	// Given a GitHub that answers 403 with no requests left until a reset in an hour
	reset := time.Now().Add(time.Hour)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset.Unix(), 10))
		http.Error(w, `{"message":"API rate limit exceeded"}`, http.StatusForbidden)
	}))
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When reading pull request #5
	_, err := client.PullRequest(t.Context(), "acme/widgets", 5)

	// Then the wait lasts until the reset
	var limited *github.RateLimitError
	if !errors.As(err, &limited) || limited.Wait < 58*time.Minute || limited.Wait > time.Hour {
		t.Errorf("PullRequest = %v, want a *github.RateLimitError waiting about an hour", err)
	}
}

func TestPullRequest_AnswersA403WithRequestsLeftAsAStatusErrorOnly(t *testing.T) {
	// Given a GitHub that answers 403 while requests are left
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "4000")
		http.Error(w, `{"message":"Resource not accessible by integration"}`, http.StatusForbidden)
	}))
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When reading pull request #5
	_, err := client.PullRequest(t.Context(), "acme/widgets", 5)

	// Then the error is GitHub's 403 and no rate limit
	var limited *github.RateLimitError
	var status *github.StatusError
	if errors.As(err, &limited) || !errors.As(err, &status) || status.Code != http.StatusForbidden {
		t.Errorf("PullRequest = %v, want a *github.StatusError of 403 that is no *github.RateLimitError", err)
	}
}
