package github_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/github"
)

func TestWithExchangeTimeout_GivesEachExchangeOfOneReadItsOwnTimeout(t *testing.T) {
	// Given a fake GitHub that takes 600ms to answer each of abc's check runs and commit statuses
	mux := http.NewServeMux()
	slow := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			time.Sleep(600 * time.Millisecond)
			_, _ = w.Write([]byte(body))
		}
	}
	mux.HandleFunc("GET /repos/acme/widgets/commits/abc/check-runs", slow(`{"check_runs":[]}`))
	mux.HandleFunc("GET /repos/acme/widgets/commits/abc/status", slow(`{"statuses":[]}`))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When reading the checks of abc with each exchange limited to 1s
	_, err := client.Checks(github.WithExchangeTimeout(t.Context(), time.Second), "acme/widgets", "abc")
	// Then the read succeeds, though both exchanges together took longer than 1s
	if err != nil {
		t.Errorf("Checks = %v, want both exchanges answered", err)
	}
}

func TestWithExchangeTimeout_EndsAnExchangeThatTakesLongerThanItsTimeout(t *testing.T) {
	// Given a fake GitHub that never answers the read of pull request #5
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/pulls/5", func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When reading pull request #5 with each exchange limited to 50ms
	_, err := client.PullRequest(github.WithExchangeTimeout(t.Context(), 50*time.Millisecond), "acme/widgets", 5)

	// Then the read fails with the exchange's deadline
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("PullRequest = %v, want context.DeadlineExceeded", err)
	}
}

func TestExchange_KeepsTheTokenOutOfTheErrorWhenGitHubEchoesItInTheBody(t *testing.T) {
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			// Given a GitHub that answers the comment with code and a body echoing the Authorization header it was sent
			token := "echoed-token-71c4e2"
			mux := http.NewServeMux()
			mux.HandleFunc("POST /repos/acme/widgets/issues/5/comments", func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(code)
				_, _ = w.Write([]byte(`{"message":"refused Bearer ` + token + `"}`))
			})
			server := httptest.NewServer(mux)
			t.Cleanup(server.Close)
			client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken(token)}

			// When posting a comment on #5
			err := client.CreateComment(t.Context(), "acme/widgets", 5, "Hello")

			// Then the call fails, and its error does not hold the token
			if err == nil {
				t.Fatal("CreateComment succeeded, want an error")
			}
			if strings.Contains(err.Error(), token) {
				t.Errorf("err = %q, holds the token", err)
			}
		})
	}
}

func TestExchange_KeepsAJSONEscapedTokenOutOfTheErrorOfARefusal(t *testing.T) {
	// Given a GitHub that answers 403 with a body echoing the token with its underscores written as \u005f
	token := "ghs_escaped_token_5d2a"
	mux := http.NewServeMux()
	mux.HandleFunc("POST /repos/acme/widgets/issues/5/comments", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"refused Bearer ` + strings.ReplaceAll(token, "_", `\u005f`) + `"}`))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken(token)}

	// When posting a comment on #5
	err := client.CreateComment(t.Context(), "acme/widgets", 5, "Hello")

	// Then the call fails, and its error holds the token neither as written nor escaped
	if err == nil {
		t.Fatal("CreateComment succeeded, want an error")
	}
	if strings.Contains(err.Error(), "escaped") {
		t.Errorf("err = %q, holds the token", err)
	}
}

func TestExchange_KeepsAJSONEscapedTokenCrossingTheCutOfTheBodyOutOfTheError(t *testing.T) {
	// Given a GitHub that answers 403 with 500 bytes of text and then the token fully \u-escaped, crossing the cut
	token := "ghs_crossing_token_7e31"
	var escaped strings.Builder
	for _, r := range token {
		fmt.Fprintf(&escaped, `\u%04x`, r)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /repos/acme/widgets/issues/5/comments", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"` + strings.Repeat("x", 400) + escaped.String() + `"}`))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken(token)}

	// When posting a comment on #5
	err := client.CreateComment(t.Context(), "acme/widgets", 5, "Hello")

	// Then the error holds no escaped part of the token, nor the token
	if err == nil {
		t.Fatal("CreateComment succeeded, want an error")
	}
	if strings.Contains(err.Error(), `\u0067\u0068\u0073`) || strings.Contains(err.Error(), "crossing") {
		t.Errorf("err = %q, holds part of the token", err)
	}
}

func TestExchange_KeepsTheTokenOutOfTheErrorWhenEscapesBeforeItPushItPastTheReadOfTheBody(t *testing.T) {
	// Given a GitHub that answers 403 with 116 escaped letters, five plain ones and then a 40-byte token
	token := "ghs_" + strings.Repeat("k", 36)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /repos/acme/widgets/issues/5/comments", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"` + strings.Repeat(`\u0061`, 116) + "abcde" + token + `"}`))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken(token)}

	// When posting a comment on #5
	err := client.CreateComment(t.Context(), "acme/widgets", 5, "Hello")

	// Then the error holds not even the token's first 8 bytes
	if err == nil {
		t.Fatal("CreateComment succeeded, want an error")
	}
	if strings.Contains(err.Error(), token[:8]) {
		t.Errorf("err = %q, holds part of the token", err)
	}
}

func TestExchange_KeepsNoPartOfTheTokenOutOfTheErrorWhenItCrossesTheCutOfTheBody(t *testing.T) {
	// Given a GitHub that answers 403 with 500 bytes of text and then the token, which crosses the body's 512-byte cut
	token := "crossing-token-9b1f36"
	mux := http.NewServeMux()
	mux.HandleFunc("POST /repos/acme/widgets/issues/5/comments", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(strings.Repeat("x", 500) + token + strings.Repeat("y", 100)))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken(token)}

	// When posting a comment on #5
	err := client.CreateComment(t.Context(), "acme/widgets", 5, "Hello")

	// Then the error holds not even the token's first 12 bytes
	if err == nil {
		t.Fatal("CreateComment succeeded, want an error")
	}
	if strings.Contains(err.Error(), token[:12]) {
		t.Errorf("err = %q, holds part of the token", err)
	}
}

func TestGraphQL_KeepsTheTokenOutOfTheErrorWhenAnAnswersErrorsEchoIt(t *testing.T) {
	token := "ghs_graphql_4e8a0d"
	answer := func(echo string) string { return `{"data":null,"errors":[{"message":"refused Bearer ` + echo + `"}]}` }
	answers := map[string]string{
		"literally":                            answer(token),
		"with JSON escapes":                    answer(`ghs\u005fgraphql\u005f4e8a0d`),
		"with JSON escapes and a second value": answer(`ghs\u005fgraphql\u005f4e8a0d`) + `{}`,
	}
	tests := []struct {
		name string
		call func(c *github.Client) error
	}{
		{name: "login", call: func(c *github.Client) error {
			_, err := c.Login(t.Context())
			return err
		}},
		{name: "thread reply", call: func(c *github.Client) error {
			return c.ReplyToReviewThread(t.Context(), "PRRT_1", "Fixed.")
		}},
	}
	for _, tt := range tests {
		for how, body := range answers {
			t.Run(tt.name+" "+how, func(t *testing.T) {
				// Given a GitHub that answers GraphQL 200 with an error message echoing the request's token
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					_, _ = w.Write([]byte(body))
				}))
				t.Cleanup(server.Close)
				client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken(token)}

				// When making the call
				err := tt.call(client)

				// Then it fails, and its error does not hold the token
				if err == nil {
					t.Fatal("call succeeded, want an error")
				}
				if strings.Contains(err.Error(), token) {
					t.Errorf("err = %q, holds the token", err)
				}
			})
		}
	}
}

func TestGraphQL_FailsWithoutTheTokenWhenTheAnswerBreaksOffAfterEchoingIt(t *testing.T) {
	// Given a GitHub whose GraphQL answer echoing the token is whole JSON but one byte shorter than its Content-Length
	token := "ghs_broken_9d2c71"
	answer := `{"data":null,"errors":[{"message":"refused Bearer ` + token + `"}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(answer)+1))
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken(token)}

	// When replying to a review thread
	err := client.ReplyToReviewThread(t.Context(), "PRRT_1", "Fixed.")

	// Then it fails, and its error does not hold the token
	if err == nil {
		t.Fatal("ReplyToReviewThread succeeded, want an error")
	}
	if strings.Contains(err.Error(), token) {
		t.Errorf("err = %q, holds the token", err)
	}
}

func TestExchange_KeepsTheTokenOutOfTheErrorWhenTheReasonPhraseEchoesIt(t *testing.T) {
	// Given a GitHub whose 403 to the login read has an empty body and a reason phrase echoing the request's token
	token := "ghs_reason_3f7b19"
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = http.ReadRequest(bufio.NewReader(conn))
		_, _ = io.WriteString(conn, "HTTP/1.1 403 Refused Bearer "+token+"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
	}()
	client := &github.Client{BaseURL: "http://" + listener.Addr().String(), Tokens: staticToken(token)}

	// When reading the token's login
	_, err = client.Login(t.Context())

	// Then it fails, and its error does not hold the token
	if err == nil {
		t.Fatal("Login succeeded, want an error")
	}
	if strings.Contains(err.Error(), token) {
		t.Errorf("err = %q, holds the token", err)
	}
}

func TestListOpenIssues_RefusesANextLinkHoldingTheTokenPercentEncodedWithoutNamingIt(t *testing.T) {
	for name, next := range map[string]string{
		"in its path": "/ghs%5Fpaged_5a90c3",
		"in its path, with a query that does not decode": "/ghs%5Fpaged_5a90c3?x=%zz",
	} {
		t.Run(name, func(t *testing.T) { refusesANextLinkHoldingTheToken(t, next) })
	}
}

func refusesANextLinkHoldingTheToken(t *testing.T, next string) {
	// Given a GitHub whose first page of issues links its next page through next, which holds the token
	// percent-encoded, and that answers that page 403
	token := "ghs_paged_5a90c3"
	var served *httptest.Server
	var nextAsked atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/issues", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Link", `<`+served.URL+next+`>; rel="next"`)
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		nextAsked.Store(true)
		w.WriteHeader(http.StatusForbidden)
	})
	served = httptest.NewServer(mux)
	t.Cleanup(served.Close)
	client := &github.Client{BaseURL: served.URL, HTTP: served.Client(), Tokens: staticToken(token)}

	// When listing the open issues
	_, err := client.ListOpenIssues(t.Context(), "acme/widgets", "factory:g")

	// Then it fails without asking for the next page, and its error does not hold the token
	if err == nil {
		t.Fatal("ListOpenIssues succeeded, want an error")
	}
	if nextAsked.Load() {
		t.Error("the next page was asked for, want it refused before sending")
	}
	if strings.Contains(err.Error(), token) {
		t.Errorf("err = %q, holds the token", err)
	}
}

func TestExchange_KeepsTheTokenOutOfATransportErrorQuotingARedirectThatEchoesIt(t *testing.T) {
	for name, location := range map[string]string{
		"as written":      "/ghs_redirect_71c4e2/%zz",
		"percent-encoded": "/ghs%5Fredirect_71c4e2/%zz",
	} {
		t.Run(name, func(t *testing.T) {
			// Given a GitHub that answers the login read 302 to a Location echoing the token that does not parse
			token := "ghs_redirect_71c4e2"
			listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = listener.Close() })
			go func() {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				defer func() { _ = conn.Close() }()
				_, _ = http.ReadRequest(bufio.NewReader(conn))
				_, _ = io.WriteString(conn, "HTTP/1.1 302 Found\r\nLocation: "+location+
					"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			}()
			client := &github.Client{BaseURL: "http://" + listener.Addr().String(), Tokens: staticToken(token)}

			// When reading the token's login
			_, err = client.Login(t.Context())

			// Then it fails as GitHub not being reached, and its error holds the token in no form
			var urlErr *url.Error
			if !errors.As(err, &urlErr) {
				t.Fatalf("err = %v, want a *url.Error", err)
			}
			for _, e := range unwrapChain(err) {
				if strings.Contains(e.Error(), token) || strings.Contains(e.Error(), "ghs%5Fredirect_71c4e2") {
					t.Errorf("error %q in the chain holds the token", e)
				}
			}
		})
	}
}

func TestExchange_KeepsTheTokenOutOfABodyReadErrorQuotingATrailerThatEchoesIt(t *testing.T) {
	// Given a GitHub that answers the login read 200 chunked, ending in a malformed trailer that echoes the token
	token := "ghs_trailer_2b8e57"
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = http.ReadRequest(bufio.NewReader(conn))
		_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\n"+
			"2\r\n{}\r\n0\r\n"+token+"\r\n\r\n")
	}()
	client := &github.Client{BaseURL: "http://" + listener.Addr().String(), Tokens: staticToken(token)}

	// When reading the token's login
	_, err = client.Login(t.Context())

	// Then it fails as a body that broke off, and no error in its chain holds the token
	var bodyErr *github.BodyReadError
	if !errors.As(err, &bodyErr) {
		t.Fatalf("err = %v, want a *github.BodyReadError", err)
	}
	for _, e := range unwrapChain(err) {
		if strings.Contains(e.Error(), token) {
			t.Errorf("error %q in the chain holds the token", e)
		}
	}
}

// unwrapChain is err and every error errors.Unwrap finds under it, one by one.
func unwrapChain(err error) []error {
	var chain []error
	for ; err != nil; err = errors.Unwrap(err) {
		chain = append(chain, err)
	}
	return chain
}
