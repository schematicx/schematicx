package mcpauth_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/mcpauth"
	"github.com/schematicx/schematicx/internal/mcpauth/mcpauthtest"
)

func TestStart_RefusesMetadataNamingAnotherServerAsItsResource(t *testing.T) {
	// Given an MCP server whose metadata names a server of another origin as its resource
	server := mcpauthtest.New(t, mcpauthtest.Options{Resource: "https://other.example.com/mcp"})

	// When starting a sign-in to it
	_, err := mcpauth.Start(t.Context(), mcpauth.Request{URL: server.MCPURL, RedirectURI: redirect})

	// Then it is refused naming the resource, and no client registers
	if err == nil || !strings.Contains(err.Error(), "resource") || server.Registrations() != 0 {
		t.Errorf("start = %v with %d registrations, want a refusal naming the resource and none",
			err, server.Registrations())
	}
}

func TestStart_RefusesAuthorizationServerMetadataOfAnotherIssuer(t *testing.T) {
	for name, issuer := range map[string]string{"another issuer": "https://tenant.example.com", "no issuer": "-"} {
		t.Run(name, func(t *testing.T) {
			// Given an authorization server whose metadata names another issuer than the one the MCP server names
			server := mcpauthtest.New(t, mcpauthtest.Options{Issuer: issuer})

			// When starting a sign-in
			_, err := mcpauth.Start(t.Context(), mcpauth.Request{URL: server.MCPURL, RedirectURI: redirect})

			// Then it is refused naming the issuer, and no client registers
			if err == nil || !strings.Contains(err.Error(), "issuer") || server.Registrations() != 0 {
				t.Errorf("start = %v with %d registrations, want a refusal naming the issuer and none",
					err, server.Registrations())
			}
		})
	}
}

func TestStart_AsksForTheScopeTheServerNeeds(t *testing.T) {
	for name, opts := range map[string]mcpauthtest.Options{
		"named by the 401":            {Scope: "notes.read"},
		"listed by the metadata only": {Scope: "notes.read", ScopeInMetadataOnly: true},
	} {
		t.Run(name, func(t *testing.T) {
			// Given an authorization server that refuses an authorize request without the scope notes.read
			server := mcpauthtest.New(t, opts)

			// When starting a sign-in and the browser approving it
			signIn := start(t, server, mcpauth.Access{})
			code, _ := approvedCode(t, server, signIn)

			// Then the authorize request asked for notes.read and its code is given
			if code == "" {
				t.Errorf("no code came back for %s", signIn.AuthorizeURL())
			}
		})
	}
}

func TestStart_RegistersAgainWhenTheRedirectAddressChanged(t *testing.T) {
	// Given access from a sign-in whose client was registered for another redirect address
	server := mcpauthtest.New(t, mcpauthtest.Options{})
	first := start(t, server, mcpauth.Access{})
	code, _ := approvedCode(t, server, first)
	prior, err := first.Exchange(t.Context(), code)
	if err != nil {
		t.Fatal(err)
	}
	moved := "http://127.0.0.1:7999/mcp-sign-in/callback"

	// When starting another sign-in with it to the new address
	again, err := mcpauth.Start(t.Context(), mcpauth.Request{URL: server.MCPURL, RedirectURI: moved, Prior: prior})
	if err != nil {
		t.Fatal(err)
	}

	// Then a new client registers, and the browser is sent back to the new address
	back, err := url.Parse(server.Approve(t, again.AuthorizeURL()))
	if err != nil {
		t.Fatal(err)
	}
	if server.Registrations() != 2 || back.Host != "127.0.0.1:7999" {
		t.Errorf("%d registrations, sent back to %s; want 2 and 127.0.0.1:7999", server.Registrations(), back.Host)
	}
}

func TestToken_GivesNoAccessToAnotherAddressUnderTheSameName(t *testing.T) {
	// Given access stored for server notes from a sign-in at one address
	server := mcpauthtest.New(t, mcpauthtest.Options{})
	store, _, access := signedIn(t, server)

	// When the server of that name is at another address and its token is read
	token, err := store.Source("notes", "https://other.example.com/mcp").Token(t.Context())

	// Then no token is given and the error asks for a sign-in
	if token != "" || !errors.Is(err, mcpauth.ErrNotSignedIn) || strings.Contains(err.Error(), access.AccessToken) {
		t.Errorf("token = %q, %v; want none and ErrNotSignedIn", token, err)
	}
}

// signInNeeded reports whether err says that only a sign-in ends it.
func signInNeeded(err error) bool {
	var needed interface{ SignInNeeded() bool }
	return errors.As(err, &needed) && needed.SignInNeeded()
}

func TestRenew_ARefusedRefreshTokenNeedsASignIn(t *testing.T) {
	// Given stored access whose token and refresh token the server refuses
	server := mcpauthtest.New(t, mcpauthtest.Options{})
	store, _, old := signedIn(t, server)
	server.Expire()
	server.RefuseRefresh()

	// When renewing it
	_, err := store.Source("notes", server.MCPURL).Renew(t.Context(), old.AccessToken)

	// Then the error says only a sign-in ends it
	if !signInNeeded(err) || !errors.Is(err, mcpauth.ErrRenewalRefused) {
		t.Errorf("renew = %v, want an error that needs a sign-in", err)
	}
}

func TestRenew_ATokenEndpointThatFailsNeedsNoSignIn(t *testing.T) {
	// Given stored access past its expiry whose token endpoint answers 503
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(down.Close)
	store := mcpauth.NewStore(t.TempDir())
	if err := store.Save("notes", mcpauth.Access{
		AccessToken: "at-old", RefreshToken: "rt", ClientID: "c", TokenEndpoint: down.URL + "/token",
		ServerURL: "https://notes.example.com/mcp", Expiry: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}

	// When reading its token
	_, err := store.Source("notes", "https://notes.example.com/mcp").Token(t.Context())

	// Then it fails, but not as a refusal a sign-in ends
	if err == nil || signInNeeded(err) {
		t.Errorf("token = %v, want an error that needs no sign-in", err)
	}
}
