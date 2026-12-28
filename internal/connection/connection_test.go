package connection_test

import (
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/sqlite/sqlitetest"

	"github.com/schematicx/schematicx/internal/access"
	"github.com/schematicx/schematicx/internal/connection"
	"github.com/schematicx/schematicx/internal/sqlite"
)

var start = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)

const (
	redirect = "http://127.0.0.1:43123/callback"
	verifier = "a-pkce-verifier-of-at-least-forty-three-characters-0123"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type fixture struct {
	path    string
	service *connection.Service
	clock   *clock
	client  connection.Client
}

func verifierChallenge() string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// newService serves connections on a migrated database, granting only factory_status, with one client registered
// for redirect.
func newService(t *testing.T) fixture {
	t.Helper()
	path := sqlitetest.Path(t)
	s, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	c := &clock{t: start}
	svc := connection.New(s, c.now, func(tool string) bool { return tool == "factory_status" })
	client, err := svc.Register(t.Context(), "Claude Code", []string{redirect})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	return fixture{path: path, service: svc, clock: c, client: client}
}

func (f fixture) authorize(t *testing.T, method string) (string, error) {
	t.Helper()
	return f.service.Authorize(t.Context(), connection.AuthorizeParams{
		ClientID: f.client.ID, RedirectURI: redirect, ResponseType: "code", CodeChallenge: verifierChallenge(),
		CodeChallengeMethod: method, State: "xyz",
	})
}

// approvedCode authorizes and approves a request for factory_status for days, returning the code.
func (f fixture) approvedCode(t *testing.T, days int) string {
	t.Helper()
	id, err := f.authorize(t, "S256")
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	answer, err := f.service.Approve(t.Context(), id, connection.Approval{Tools: []string{"factory_status"}, Days: days})
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	return answer.Code
}

func (f fixture) tokens(t *testing.T) connection.Tokens {
	t.Helper()
	tokens, err := f.service.Exchange(t.Context(), f.client.ID, f.approvedCode(t, 0), redirect, verifier)
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	return tokens
}

func TestValidRedirectURI_AcceptsOnlyHTTPLoopback(t *testing.T) {
	cases := []struct {
		uri  string
		want bool
	}{
		{"http://localhost:8080/callback", true},
		{"http://localhost/callback", true},
		{"http://127.0.0.1:1/", true},
		{"http://[::1]:9000/cb", true},
		{"https://localhost/callback", false},
		{"http://example.com/callback", false},
		{"http://localhost.example.com/callback", false},
		{"http://127.0.0.2/callback", false},
		{"http://user@localhost/callback", false},
		{"http://localhost/callback#frag", false},
		{"custom:/callback", false},
		{"", false},
	}
	for _, c := range cases {
		t.Run(c.uri, func(t *testing.T) {
			// Given a redirect URI

			// When checking it
			got := connection.ValidRedirectURI(c.uri)

			// Then only an http URL on a loopback host is accepted
			if got != c.want {
				t.Errorf("ValidRedirectURI(%q) = %v, want %v", c.uri, got, c.want)
			}
		})
	}
}

func TestRegister_RefusesANonLoopbackRedirectURI(t *testing.T) {
	// Given a service
	f := newService(t)

	// When registering a client that redirects to a public host
	_, err := f.service.Register(t.Context(), "Evil", []string{redirect, "https://evil.example.com/cb"})

	// Then the registration is refused
	if !errors.Is(err, connection.ErrInvalidRedirectURI) {
		t.Errorf("err = %v, want ErrInvalidRedirectURI", err)
	}
}

func TestAuthorize_RefusesARedirectURITheClientDidNotRegister(t *testing.T) {
	// Given a client registered for one loopback redirect URI
	f := newService(t)

	// When authorizing with another redirect URI
	_, err := f.service.Authorize(t.Context(), connection.AuthorizeParams{
		ClientID: f.client.ID, RedirectURI: "http://example.com/cb", ResponseType: "code",
		CodeChallenge: verifierChallenge(), CodeChallengeMethod: "S256", State: "xyz",
	})

	// Then it is refused without a redirect to send the error to
	var authErr *connection.AuthorizeError
	if !errors.As(err, &authErr) || authErr.RedirectURI != "" {
		t.Errorf("err = %#v, want an AuthorizeError without redirect URI", err)
	}
}

func TestAuthorize_RefusesAnyMethodButS256(t *testing.T) {
	for _, method := range []string{"plain", ""} {
		t.Run(method, func(t *testing.T) {
			// Given a registered client
			f := newService(t)

			// When authorizing with the PKCE method plain or none
			_, err := f.authorize(t, method)

			// Then the request is refused by redirect with invalid_request
			var authErr *connection.AuthorizeError
			if !errors.As(err, &authErr) || authErr.Code != "invalid_request" || authErr.RedirectURI != redirect {
				t.Errorf("err = %#v, want invalid_request to %s", err, redirect)
			}
		})
	}
}

func TestAuthorize_RefusesAMissingChallenge(t *testing.T) {
	// Given a registered client
	f := newService(t)

	// When authorizing with S256 but no code challenge
	_, err := f.service.Authorize(t.Context(), connection.AuthorizeParams{
		ClientID: f.client.ID, RedirectURI: redirect, ResponseType: "code", CodeChallengeMethod: "S256", State: "xyz",
	})

	// Then the request is refused
	var authErr *connection.AuthorizeError
	if !errors.As(err, &authErr) || authErr.Code != "invalid_request" {
		t.Errorf("err = %#v, want invalid_request", err)
	}
}

func TestExchange_RefusesACodeUsedBefore(t *testing.T) {
	// Given a code already traded for tokens
	f := newService(t)
	code := f.approvedCode(t, 0)
	if _, err := f.service.Exchange(t.Context(), f.client.ID, code, redirect, verifier); err != nil {
		t.Fatalf("first exchange: %v", err)
	}

	// When trading it again
	_, err := f.service.Exchange(t.Context(), f.client.ID, code, redirect, verifier)

	// Then it is refused
	if !errors.Is(err, connection.ErrInvalidGrant) {
		t.Errorf("err = %v, want ErrInvalidGrant", err)
	}
}

func TestExchange_RefusesAWrongVerifier(t *testing.T) {
	// Given an approved code
	f := newService(t)
	code := f.approvedCode(t, 0)

	// When trading it with a verifier that does not hash to the challenge
	_, err := f.service.Exchange(t.Context(), f.client.ID, code, redirect, strings.Repeat("x", 43))

	// Then it is refused
	if !errors.Is(err, connection.ErrInvalidGrant) {
		t.Errorf("err = %v, want ErrInvalidGrant", err)
	}
}

func TestExchange_RefusesACodeOlderThanTenMinutes(t *testing.T) {
	// Given an approved code
	f := newService(t)
	code := f.approvedCode(t, 0)

	// When trading it ten minutes later
	f.clock.advance(10 * time.Minute)
	_, err := f.service.Exchange(t.Context(), f.client.ID, code, redirect, verifier)

	// Then it is refused
	if !errors.Is(err, connection.ErrInvalidGrant) {
		t.Errorf("err = %v, want ErrInvalidGrant", err)
	}
}

func TestCheck_AcceptsTheAccessTokenWithinItsHour(t *testing.T) {
	// Given tokens just issued
	f := newService(t)
	tokens := f.tokens(t)

	// When checking the access token 59 minutes later
	f.clock.advance(59 * time.Minute)
	conn, err := f.service.Check(t.Context(), tokens.AccessToken)

	// Then it names the connection with its tools
	if err != nil || len(conn.Tools) != 1 || conn.Tools[0] != "factory_status" {
		t.Errorf("Check = %+v, %v; want the connection with factory_status", conn, err)
	}
}

func TestCheck_RefusesTheAccessTokenAfterAnHour(t *testing.T) {
	// Given tokens just issued
	f := newService(t)
	tokens := f.tokens(t)

	// When checking the access token an hour later
	f.clock.advance(time.Hour)
	_, err := f.service.Check(t.Context(), tokens.AccessToken)

	// Then it is refused
	if !errors.Is(err, connection.ErrInvalidToken) {
		t.Errorf("err = %v, want ErrInvalidToken", err)
	}
}

func TestCheck_RefusesARefreshToken(t *testing.T) {
	// Given tokens just issued
	f := newService(t)
	tokens := f.tokens(t)

	// When checking the refresh token as a bearer
	_, err := f.service.Check(t.Context(), tokens.RefreshToken)

	// Then it is refused
	if !errors.Is(err, connection.ErrInvalidToken) {
		t.Errorf("err = %v, want ErrInvalidToken", err)
	}
}

func TestRefresh_RefusesARefreshTokenAlreadyRotated(t *testing.T) {
	// Given a refresh token traded once for new tokens
	f := newService(t)
	tokens := f.tokens(t)
	if _, err := f.service.Refresh(t.Context(), f.client.ID, tokens.RefreshToken); err != nil {
		t.Fatalf("first refresh: %v", err)
	}

	// When trading it again
	_, err := f.service.Refresh(t.Context(), f.client.ID, tokens.RefreshToken)

	// Then it is refused
	if !errors.Is(err, connection.ErrInvalidGrant) {
		t.Errorf("err = %v, want ErrInvalidGrant", err)
	}
}

func TestRefresh_GivesAnAccessTokenThatWorksAfterTheOldOneExpired(t *testing.T) {
	// Given tokens issued two hours ago
	f := newService(t)
	tokens := f.tokens(t)
	f.clock.advance(2 * time.Hour)

	// When refreshing
	refreshed, err := f.service.Refresh(t.Context(), f.client.ID, tokens.RefreshToken)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}

	// Then the new access token is accepted
	if _, err := f.service.Check(t.Context(), refreshed.AccessToken); err != nil {
		t.Errorf("Check(new access token) = %v, want nil", err)
	}
}

func TestRefresh_RefusesOnceTheConnectionExpired(t *testing.T) {
	// Given tokens of a connection allowed for 1 day
	f := newService(t)
	tokens, err := f.service.Exchange(t.Context(), f.client.ID, f.approvedCode(t, 1), redirect, verifier)
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}

	// When refreshing a day later
	f.clock.advance(24 * time.Hour)
	_, err = f.service.Refresh(t.Context(), f.client.ID, tokens.RefreshToken)

	// Then it is refused
	if !errors.Is(err, connection.ErrInvalidGrant) {
		t.Errorf("err = %v, want ErrInvalidGrant", err)
	}
}

func TestApprove_AcceptsOnlyOneTo365Days(t *testing.T) {
	cases := []struct {
		days int
		ok   bool
	}{{-1, false}, {1, true}, {365, true}, {366, false}}
	for _, c := range cases {
		t.Run(strconv.Itoa(c.days), func(t *testing.T) {
			// Given a pending request
			f := newService(t)
			id, err := f.authorize(t, "S256")
			if err != nil {
				t.Fatalf("authorize: %v", err)
			}

			// When approving it for the days
			_, err = f.service.Approve(t.Context(), id, connection.Approval{Tools: []string{"factory_status"}, Days: c.days})

			// Then only 1 to 365 days are accepted
			var approvalErr *connection.ApprovalError
			if c.ok && err != nil || !c.ok && !errors.As(err, &approvalErr) {
				t.Errorf("days %d: err = %v, want ok %v", c.days, err, c.ok)
			}
		})
	}
}

func TestApprove_LastsThirtyDaysByDefault(t *testing.T) {
	// Given tokens of a connection approved without days
	f := newService(t)
	tokens := f.tokens(t)

	// When checking the connection
	conn, err := f.service.Check(t.Context(), tokens.AccessToken)
	if err != nil {
		t.Fatalf("check: %v", err)
	}

	// Then it expires 30 days after approval
	if want := start.AddDate(0, 0, 30); !conn.ExpiresAt.Equal(want) {
		t.Errorf("ExpiresAt = %v, want %v", conn.ExpiresAt, want)
	}
}

func TestApprove_RefusesNoToolsOrAToolThatCannotBeGranted(t *testing.T) {
	for _, tools := range [][]string{nil, {"retry"}, {"factory_status", "no_such_tool"}} {
		t.Run(strings.Join(tools, ","), func(t *testing.T) {
			// Given a pending request
			f := newService(t)
			id, err := f.authorize(t, "S256")
			if err != nil {
				t.Fatalf("authorize: %v", err)
			}

			// When approving it with no tools or a tool that is not grantable
			_, err = f.service.Approve(t.Context(), id, connection.Approval{Tools: tools})

			// Then it is refused
			var approvalErr *connection.ApprovalError
			if !errors.As(err, &approvalErr) {
				t.Errorf("err = %v, want an ApprovalError", err)
			}
		})
	}
}

func TestApprove_RefusesARequestAnsweredBefore(t *testing.T) {
	// Given a request denied already
	f := newService(t)
	id, err := f.authorize(t, "S256")
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if _, err := f.service.Deny(t.Context(), id); err != nil {
		t.Fatalf("deny: %v", err)
	}

	// When approving it
	_, err = f.service.Approve(t.Context(), id, connection.Approval{Tools: []string{"factory_status"}})

	// Then it is gone
	if !errors.Is(err, connection.ErrGone) {
		t.Errorf("err = %v, want ErrGone", err)
	}
}

func TestTokens_AreStoredOnlyHashed(t *testing.T) {
	// Given a request id, a code and both tokens handed out
	f := newService(t)
	id, err := f.authorize(t, "S256")
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	answer, err := f.service.Approve(t.Context(), id, connection.Approval{Tools: []string{"factory_status"}})
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	tokens, err := f.service.Exchange(t.Context(), f.client.ID, answer.Code, redirect, verifier)
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}

	// When reading every row of the request, code and token tables
	db, err := sql.Open("sqlite", f.path)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer func() { _ = db.Close() }()
	var stored strings.Builder
	queries := []string{
		"SELECT json_group_array(json_array(id_hash, state, code_challenge)) FROM oauth_requests",
		"SELECT json_group_array(json_array(code_hash, code_challenge)) FROM oauth_codes",
		"SELECT json_group_array(token_hash) FROM connection_tokens",
	}
	for _, q := range queries {
		var rows string
		if err := db.QueryRowContext(t.Context(), q).Scan(&rows); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		stored.WriteString(rows)
	}

	// Then the hashes are there and none of the plain values is
	if !strings.Contains(stored.String(), access.Hash(tokens.AccessToken)) {
		t.Fatalf("the access token's hash is not stored; rows %s", stored.String())
	}
	for name, plain := range map[string]string{
		"request id": id, "code": answer.Code, "access token": tokens.AccessToken, "refresh token": tokens.RefreshToken,
	} {
		if strings.Contains(stored.String(), plain) {
			t.Errorf("the %s is stored in plain", name)
		}
	}
}

func (f fixture) authorizeAt(t *testing.T, redirectURI string) (string, error) {
	t.Helper()
	return f.service.Authorize(t.Context(), connection.AuthorizeParams{
		ClientID: f.client.ID, RedirectURI: redirectURI, ResponseType: "code", CodeChallenge: verifierChallenge(),
		CodeChallengeMethod: "S256", State: "xyz",
	})
}

func TestAuthorize_AcceptsTheRegisteredLoopbackURIOnAnyPort(t *testing.T) {
	// Given a client registered for http://127.0.0.1:43123/callback
	f := newService(t)

	// When authorizing with the same URI on port 51234 and allowing the request
	id, err := f.authorizeAt(t, "http://127.0.0.1:51234/callback")
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	answer, err := f.service.Approve(t.Context(), id, connection.Approval{Tools: []string{"factory_status"}})
	if err != nil {
		t.Fatalf("approve: %v", err)
	}

	// Then the answer redirects to port 51234
	if answer.RedirectURI != "http://127.0.0.1:51234/callback" {
		t.Errorf("redirect = %q, want http://127.0.0.1:51234/callback", answer.RedirectURI)
	}
}

func TestAuthorize_AcceptsARegisteredLocalhostURIOnAnyPort(t *testing.T) {
	// Given a client registered for http://localhost:3000/callback
	f := newService(t)
	client, err := f.service.Register(t.Context(), "Claude Code", []string{"http://localhost:3000/callback"})
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	// When authorizing with the same URI on port 51234
	_, err = f.service.Authorize(t.Context(), connection.AuthorizeParams{
		ClientID: client.ID, RedirectURI: "http://localhost:51234/callback", ResponseType: "code",
		CodeChallenge: verifierChallenge(), CodeChallengeMethod: "S256", State: "xyz",
	})
	// Then the request is accepted
	if err != nil {
		t.Errorf("authorize: %v, want a pending request", err)
	}
}

func TestAuthorize_RefusesALoopbackURIThatDiffersInMoreThanThePort(t *testing.T) {
	cases := []string{
		"http://127.0.0.1:51234/other",
		"http://127.0.0.1:51234/callback?extra=1",
		"http://[::1]:43123/callback",
		"http://localhost:43123/callback",
		"https://127.0.0.1:43123/callback",
		"http://example.com:43123/callback",
	}
	for _, uri := range cases {
		t.Run(uri, func(t *testing.T) {
			// Given a client registered for http://127.0.0.1:43123/callback
			f := newService(t)

			// When authorizing with a redirect URI that differs in scheme, host, path or query
			_, err := f.authorizeAt(t, uri)

			// Then it is refused with invalid_request and no redirect to send the error to
			var authErr *connection.AuthorizeError
			if !errors.As(err, &authErr) || authErr.Code != "invalid_request" || authErr.RedirectURI != "" {
				t.Errorf("err = %#v, want an invalid_request AuthorizeError without redirect URI", err)
			}
		})
	}
}

func TestExchange_RefusesARedirectURIOnAnotherPortThanTheAuthorizeRequest(t *testing.T) {
	// Given a code approved for a request sent with port 51234
	f := newService(t)
	id, err := f.authorizeAt(t, "http://127.0.0.1:51234/callback")
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	answer, err := f.service.Approve(t.Context(), id, connection.Approval{Tools: []string{"factory_status"}})
	if err != nil {
		t.Fatalf("approve: %v", err)
	}

	// When exchanging it with the registered port 43123
	_, err = f.service.Exchange(t.Context(), f.client.ID, answer.Code, redirect, verifier)

	// Then the exchange is refused
	if !errors.Is(err, connection.ErrInvalidGrant) {
		t.Errorf("err = %v, want ErrInvalidGrant", err)
	}
}
