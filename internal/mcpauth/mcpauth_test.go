package mcpauth_test

import (
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/mcpauth"
	"github.com/schematicx/schematicx/internal/mcpauth/mcpauthtest"
)

const redirect = "http://127.0.0.1:7243/mcp-sign-in/callback"

func start(t *testing.T, server *mcpauthtest.Server, prior mcpauth.Access) *mcpauth.SignIn {
	t.Helper()
	signIn, err := mcpauth.Start(t.Context(), mcpauth.Request{URL: server.MCPURL, RedirectURI: redirect, Prior: prior})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	return signIn
}

// approvedCode is the code the browser is sent back with once it approved signIn, and the state beside it.
func approvedCode(t *testing.T, server *mcpauthtest.Server, signIn *mcpauth.SignIn) (code, state string) {
	t.Helper()
	back, err := url.Parse(server.Approve(t, signIn.AuthorizeURL()))
	if err != nil {
		t.Fatal(err)
	}
	return back.Query().Get("code"), back.Query().Get("state")
}

func TestStart_FindsTheAuthorizationServerFromThe401AndAsksForAnS256Code(t *testing.T) {
	// Given an MCP server whose 401 names its resource metadata
	server := mcpauthtest.New(t, mcpauthtest.Options{})

	// When starting a sign-in to it
	signIn := start(t, server, mcpauth.Access{})

	// Then the authorize address is the authorization server's, for a registered client, with an S256 challenge, the
	// sign-in's state, the MCP server as resource and the redirect address
	u, err := url.Parse(signIn.AuthorizeURL())
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if got := u.Scheme + "://" + u.Host + u.Path; got != server.URL+"/authorize" {
		t.Errorf("authorize address = %s, want %s/authorize", got, server.URL)
	}
	want := map[string]string{
		"response_type": "code", "code_challenge_method": "S256", "state": signIn.State(), "resource": server.MCPURL,
		"redirect_uri": redirect,
	}
	got := map[string]string{}
	for k := range want {
		got[k] = q.Get(k)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("authorize query (-want +got):\n%s", diff)
	}
	if q.Get("code_challenge") == "" || q.Get("client_id") == "" || server.Registrations() != 1 {
		t.Errorf("challenge %q, client %q, %d registrations; want a challenge and one registered client",
			q.Get("code_challenge"), q.Get("client_id"), server.Registrations())
	}
}

func TestStart_FindsTheResourceMetadataAtItsWellKnownAddressWithoutTheHeader(t *testing.T) {
	// Given an MCP server whose 401 does not name its resource metadata
	server := mcpauthtest.New(t, mcpauthtest.Options{NoResourceMetadataHeader: true})

	// When starting a sign-in to it
	signIn := start(t, server, mcpauth.Access{})

	// Then the authorize address is the authorization server's
	if !strings.HasPrefix(signIn.AuthorizeURL(), server.URL+"/authorize?") {
		t.Errorf("authorize address = %s, want one at %s/authorize", signIn.AuthorizeURL(), server.URL)
	}
}

func TestStart_GivesEachSignInItsOwnState(t *testing.T) {
	// Given an MCP server
	server := mcpauthtest.New(t, mcpauthtest.Options{})

	// When starting two sign-ins
	first, second := start(t, server, mcpauth.Access{}), start(t, server, mcpauth.Access{})

	// Then their states differ and are long enough not to be guessed
	if first.State() == second.State() || len(first.State()) < 32 {
		t.Errorf("states %q and %q, want two different ones of 32 characters or more", first.State(), second.State())
	}
}

func TestExchange_SwapsTheApprovedCodeWithTheVerifierForAccessThatReachesTheServer(t *testing.T) {
	// Given a sign-in the browser approved, whose authorization server checks the verifier against the S256 challenge
	server := mcpauthtest.New(t, mcpauthtest.Options{})
	signIn := start(t, server, mcpauth.Access{})
	code, state := approvedCode(t, server, signIn)

	// When swapping the code
	access, err := signIn.Exchange(t.Context(), code)
	// Then the access holds the issued tokens, the client and the token endpoint, and the state came back unchanged
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	issued, refresh := server.Issued()
	if len(issued) != 1 || access.AccessToken != issued[0] || access.RefreshToken != refresh[0] {
		t.Errorf("access tokens %q, %q; want the issued %v, %v", access.AccessToken, access.RefreshToken, issued, refresh)
	}
	if access.ClientID == "" || access.TokenEndpoint != server.URL+"/token" || access.Expiry.IsZero() {
		t.Errorf("access = %v, want a client, the token endpoint and an expiry", access)
	}
	if state != signIn.State() {
		t.Errorf("state sent back = %q, want %q", state, signIn.State())
	}
}

func TestExchange_RefusesAWrongCodeWithAnErrorThatHoldsNoCode(t *testing.T) {
	// Given a sign-in the browser approved
	server := mcpauthtest.New(t, mcpauthtest.Options{})
	signIn := start(t, server, mcpauth.Access{})
	code, _ := approvedCode(t, server, signIn)
	wrong := code + "-wrong"

	// When swapping a wrong code
	_, err := signIn.Exchange(t.Context(), wrong)

	// Then it is refused with the endpoint's error code, holding neither code
	if err == nil {
		t.Fatal("exchange succeeded, want an error")
	}
	if !strings.Contains(err.Error(), "invalid_grant") || strings.Contains(err.Error(), code) {
		t.Errorf("error = %v, want invalid_grant without the code", err)
	}
}

func TestStart_ReusesTheClientOfAnEarlierSignInToTheSameTokenEndpoint(t *testing.T) {
	// Given access from an earlier sign-in to the server
	server := mcpauthtest.New(t, mcpauthtest.Options{})
	first := start(t, server, mcpauth.Access{})
	code, _ := approvedCode(t, server, first)
	prior, err := first.Exchange(t.Context(), code)
	if err != nil {
		t.Fatal(err)
	}

	// When starting another sign-in with it
	again := start(t, server, prior)

	// Then no other client registers and the address names the earlier one
	u, err := url.Parse(again.AuthorizeURL())
	if err != nil {
		t.Fatal(err)
	}
	if server.Registrations() != 1 || u.Query().Get("client_id") != prior.ClientID {
		t.Errorf("%d registrations, client %q; want 1 and %q", server.Registrations(), u.Query().Get("client_id"),
			prior.ClientID)
	}
}

func TestStart_RefusesPlainHTTPToAHostOffLoopback(t *testing.T) {
	// Given an MCP server at a plain http address off loopback
	request := mcpauth.Request{URL: "http://mcp.example.com/mcp", RedirectURI: redirect}

	// When starting a sign-in to it
	_, err := mcpauth.Start(t.Context(), request)

	// Then it is refused naming plain http
	if err == nil || !strings.Contains(err.Error(), "plain http") {
		t.Errorf("start = %v, want an error naming plain http", err)
	}
}

func TestStore_KeepsTheAccessInAFileOnlyTheOwnerReadsInAFolderOnlyTheOwnerOpens(t *testing.T) {
	// Given a home
	home := t.TempDir()
	store := mcpauth.NewStore(home)
	access := mcpauth.Access{
		AccessToken: "at-1", RefreshToken: "rt-1", ClientID: "c", TokenEndpoint: "https://a/token",
		ServerURL: "https://notes.example.com/mcp",
	}

	// When saving access for server notes
	if err := store.Save("notes", access); err != nil {
		t.Fatalf("save: %v", err)
	}

	// Then the file is 0600 in a 0700 folder, and the server's access source gives its token
	file, err := os.Stat(filepath.Join(home, "mcp-access", "notes.json"))
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.Stat(filepath.Join(home, "mcp-access"))
	if err != nil {
		t.Fatal(err)
	}
	if file.Mode().Perm() != 0o600 || dir.Mode().Perm() != 0o700 {
		t.Errorf("file mode %v, folder mode %v; want 0600 and 0700", file.Mode().Perm(), dir.Mode().Perm())
	}
	if token, err := store.Source("notes", access.ServerURL).Token(t.Context()); err != nil || token != "at-1" {
		t.Errorf("token = %q, %v; want at-1", token, err)
	}
}

func TestStore_ReplacesTheAccessOfAServerSignedInToAgain(t *testing.T) {
	// Given access saved for server notes
	store := mcpauth.NewStore(t.TempDir())
	if err := store.Save("notes", mcpauth.Access{AccessToken: "old"}); err != nil {
		t.Fatal(err)
	}

	// When saving new access for it
	if err := store.Save("notes", mcpauth.Access{AccessToken: "new"}); err != nil {
		t.Fatal(err)
	}

	// Then the new access is loaded
	if got, err := store.Load("notes"); err != nil || got.AccessToken != "new" {
		t.Errorf("load = %v, %v; want the new access", got, err)
	}
}

func TestStore_TellsAServerNeverSignedInTo(t *testing.T) {
	// Given a home with no access saved
	store := mcpauth.NewStore(t.TempDir())

	// When reading the token of server notes
	_, err := store.Source("notes", "https://notes.example.com/mcp").Token(t.Context())

	// Then the error is ErrNotSignedIn, which is also fs.ErrNotExist
	if !errors.Is(err, mcpauth.ErrNotSignedIn) || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("token error = %v, want ErrNotSignedIn", err)
	}
}

func TestAccess_PrintsNoToken(t *testing.T) {
	// Given access with tokens
	access := mcpauth.Access{AccessToken: "at-secret", RefreshToken: "rt-secret", ClientSecret: "cs-secret"}

	// When printing it as a log or an error would
	printed := access.String()

	// Then no secret is in it
	if strings.Contains(printed, "secret") {
		t.Errorf("printed %q, holds a secret", printed)
	}
}
