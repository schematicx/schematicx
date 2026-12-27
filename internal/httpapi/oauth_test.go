package httpapi_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/workitem"
)

const (
	pkceVerifier  = "a-pkce-verifier-of-at-least-forty-three-characters-0123"
	oauthRedirect = "http://127.0.0.1:43123/callback"
)

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

type httpReply struct {
	status int
	header http.Header
	body   string
}

func (r httpReply) decode(t *testing.T, into any) {
	t.Helper()
	if err := json.Unmarshal([]byte(r.body), into); err != nil {
		t.Fatalf("decode %s: %v", r.body, err)
	}
}

// oauthClient talks to the factory as Claude Code does: it never follows redirects and holds the owner's session
// cookie for the Allow page's API.
type oauthClient struct {
	t       *testing.T
	f       fixture
	session *http.Cookie
}

func newOAuthServer(t *testing.T) oauthClient {
	t.Helper()
	workItems := testWorkItems
	workItems.Definition = definition.Fixed(factory.Definition{Factories: []factory.Factory{
		{Key: "gizmo", Name: "Gizmo", Letter: "G"},
	}})
	f := newServerWith(t, workItems)
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: start,
		}, ticket.InProgress),
		Title:   "Label the button",
		Station: "implement", CreatedAt: start,
	})
	return oauthClient{t: t, f: f, session: sessionCookie(t, f.server)}
}

// in is the same client reporting to t, so a parallel subtest fails itself rather than its parent.
func (c oauthClient) in(t *testing.T) oauthClient {
	c.t = t
	return c
}

func (c oauthClient) do(method, target string, header http.Header, body string) httpReply {
	c.t.Helper()
	if strings.HasPrefix(target, "/") {
		target = c.f.server.URL + target
	}
	req, err := http.NewRequestWithContext(c.t.Context(), method, target, strings.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	for k, vs := range header {
		req.Header[k] = vs
	}
	client := *c.f.server.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, target, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatalf("read %s: %v", target, err)
	}
	return httpReply{status: resp.StatusCode, header: resp.Header, body: string(b)}
}

func (c oauthClient) register(redirectURI string) httpReply {
	c.t.Helper()
	body := `{"client_name":"Claude Code","redirect_uris":["` + redirectURI + `"],"token_endpoint_auth_method":"none"}`
	return c.do(http.MethodPost, "/oauth/register", http.Header{"Content-Type": {"application/json"}}, body)
}

func (c oauthClient) clientID() string {
	c.t.Helper()
	reply := c.register(oauthRedirect)
	if reply.status != http.StatusCreated {
		c.t.Fatalf("register = %d %s, want 201", reply.status, reply.body)
	}
	var client struct {
		ClientID string `json:"client_id"`
	}
	reply.decode(c.t, &client)
	return client.ClientID
}

func (c oauthClient) authorize(clientID, redirectURI, method string) httpReply {
	c.t.Helper()
	q := url.Values{
		"client_id": {clientID}, "redirect_uri": {redirectURI}, "response_type": {"code"},
		"code_challenge": {pkceChallenge(pkceVerifier)}, "code_challenge_method": {method}, "state": {"st-1"},
	}
	return c.do(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil, "")
}

// requestID authorizes clientID with PKCE S256 and returns the pending request's id from the Allow page redirect.
func (c oauthClient) requestID(clientID string) string {
	c.t.Helper()
	reply := c.authorize(clientID, oauthRedirect, "S256")
	id, ok := strings.CutPrefix(reply.header.Get("Location"), "/#allow/request=")
	if reply.status != http.StatusFound || !ok || id == "" {
		c.t.Fatalf("authorize = %d to %q, want 302 to /#allow/request=<id>", reply.status, reply.header.Get("Location"))
	}
	return id
}

// approve allows the request id for factory_status through the session API and returns the redirect's query.
func (c oauthClient) approve(id string) url.Values {
	c.t.Helper()
	reply := c.answer(id, `{"allow":true,"name":"My laptop","tools":["factory_status"],"days":30}`)
	if reply.status != http.StatusOK {
		c.t.Fatalf("approve = %d %s, want 200", reply.status, reply.body)
	}
	var answer struct {
		Redirect string `json:"redirect"`
	}
	reply.decode(c.t, &answer)
	u, err := url.Parse(answer.Redirect)
	if err != nil || u.Scheme+"://"+u.Host+u.Path != oauthRedirect {
		c.t.Fatalf("redirect = %q, want one to %s", answer.Redirect, oauthRedirect)
	}
	return u.Query()
}

func (c oauthClient) answer(id, body string) httpReply {
	c.t.Helper()
	header := http.Header{"Content-Type": {"application/json"}, "Cookie": {c.session.Name + "=" + c.session.Value}}
	return c.do(http.MethodPost, "/api/oauth/requests/"+url.PathEscape(id), header, body)
}

func (c oauthClient) postToken(form url.Values) httpReply {
	c.t.Helper()
	header := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}
	return c.do(http.MethodPost, "/oauth/token", header, form.Encode())
}

type tokenReply struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Error        string `json:"error"`
}

func (c oauthClient) tokens(form url.Values) tokenReply {
	c.t.Helper()
	reply := c.postToken(form)
	if reply.status != http.StatusOK {
		c.t.Fatalf("token = %d %s, want 200", reply.status, reply.body)
	}
	var tokens tokenReply
	reply.decode(c.t, &tokens)
	if tokens.AccessToken == "" || tokens.RefreshToken == "" || tokens.TokenType != "Bearer" || tokens.ExpiresIn != 3600 {
		c.t.Fatalf("tokens = %+v, want Bearer access and refresh tokens for 3600 seconds", tokens)
	}
	return tokens
}

func codeForm(clientID, code string) url.Values {
	return url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {oauthRedirect},
		"client_id": {clientID}, "code_verifier": {pkceVerifier},
	}
}

func refreshForm(clientID, refreshToken string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}, "client_id": {clientID}}
}

// connect walks registration, authorization, approval and the code exchange, returning the client id and tokens.
func (c oauthClient) connect() (string, tokenReply) {
	c.t.Helper()
	clientID := c.clientID()
	code := c.approve(c.requestID(clientID)).Get("code")
	return clientID, c.tokens(codeForm(clientID, code))
}

func (c oauthClient) postMCP(path, bearer, body string) httpReply {
	c.t.Helper()
	header := http.Header{"Content-Type": {"application/json"}}
	if bearer != "" {
		header.Set("Authorization", "Bearer "+bearer)
	}
	return c.do(http.MethodPost, path, header, body)
}

// callTool calls the tool name on POST /mcp with bearer and returns its result.
func (c oauthClient) callTool(bearer, name string) callResult {
	c.t.Helper()
	reply := c.postMCP("/mcp", bearer,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":{}}}`)
	if reply.status != http.StatusOK {
		c.t.Fatalf("tools/call %s = %d %s, want 200", name, reply.status, reply.body)
	}
	var rpc rpcReply
	reply.decode(c.t, &rpc)
	var result callResult
	if err := json.Unmarshal(rpc.Result, &result); err != nil || len(result.Content) != 1 {
		c.t.Fatalf("tools/call %s answered %s, want one content", name, reply.body)
	}
	return result
}

func TestFactoryMCP_AClientConnectsWithOAuthAndCallsFactoryStatus(t *testing.T) {
	t.Parallel()

	// Given a factory gizmo with one running work item, and the owner signed in
	c := newOAuthServer(t)
	origin := c.f.server.URL

	// When a client posts to /mcp without a token
	unauthorized := c.postMCP("/mcp", "", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`)

	// Then it answers 401 naming the protected-resource metadata, which names the authorization server
	wantChallenge := `Bearer resource_metadata="` + origin + `/.well-known/oauth-protected-resource"`
	if unauthorized.status != http.StatusUnauthorized || unauthorized.header.Get("WWW-Authenticate") != wantChallenge {
		t.Fatalf("POST /mcp = %d with %q, want 401 with %q", unauthorized.status,
			unauthorized.header.Get("WWW-Authenticate"), wantChallenge)
	}
	var resource struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
	}
	c.do(http.MethodGet, origin+"/.well-known/oauth-protected-resource", nil, "").decode(t, &resource)
	if resource.Resource != origin+"/mcp" || len(resource.AuthorizationServers) != 1 ||
		resource.AuthorizationServers[0] != origin {
		t.Fatalf("protected resource = %+v, want %s/mcp served by %s", resource, origin, origin)
	}
	var server struct {
		AuthorizationEndpoint string   `json:"authorization_endpoint"`
		TokenEndpoint         string   `json:"token_endpoint"`
		RegistrationEndpoint  string   `json:"registration_endpoint"`
		CodeChallengeMethods  []string `json:"code_challenge_methods_supported"`
	}
	c.do(http.MethodGet, origin+"/.well-known/oauth-authorization-server", nil, "").decode(t, &server)
	if server.AuthorizationEndpoint != origin+"/oauth/authorize" || server.TokenEndpoint != origin+"/oauth/token" ||
		server.RegistrationEndpoint != origin+"/oauth/register" || len(server.CodeChallengeMethods) != 1 ||
		server.CodeChallengeMethods[0] != "S256" {
		t.Fatalf("authorization server = %+v", server)
	}

	// When it registers, authorizes with PKCE S256, is approved and trades the code for tokens
	clientID := c.clientID()
	answer := c.approve(c.requestID(clientID))
	if answer.Get("state") != "st-1" {
		t.Fatalf("state = %q, want st-1", answer.Get("state"))
	}
	tokens := c.tokens(codeForm(clientID, answer.Get("code")))

	// Then factory_status answers gizmo's counts
	first := c.callTool(tokens.AccessToken, "factory_status")
	if first.IsError || !strings.Contains(first.Content[0].Text, `"key":"gizmo"`) ||
		!strings.Contains(first.Content[0].Text, `"running":1`) {
		t.Fatalf("factory_status = %+v, want gizmo with one running", first)
	}

	// When it refreshes its tokens after the access token expired
	c.f.clock.advance(2 * time.Hour)
	refreshed := c.tokens(refreshForm(clientID, tokens.RefreshToken))

	// Then the new access token calls factory_status again
	if again := c.callTool(refreshed.AccessToken, "factory_status"); again.IsError {
		t.Errorf("factory_status after refresh = %+v, want a result", again)
	}
}

func TestFactoryMCP_RefusesAnAccessTokenAfterAnHour(t *testing.T) {
	t.Parallel()

	// Given a connected client
	c := newOAuthServer(t)
	_, tokens := c.connect()

	// When it calls /mcp an hour later
	c.f.clock.advance(time.Hour)
	reply := c.postMCP("/mcp", tokens.AccessToken, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)

	// Then it answers 401
	if reply.status != http.StatusUnauthorized {
		t.Errorf("POST /mcp = %d, want 401", reply.status)
	}
}

func TestOAuthToken_RefusesARefreshTokenAlreadyRefreshedAway(t *testing.T) {
	t.Parallel()

	// Given a connected client that refreshed its tokens once
	c := newOAuthServer(t)
	clientID, tokens := c.connect()
	c.tokens(refreshForm(clientID, tokens.RefreshToken))

	// When it refreshes with the old refresh token
	reply := c.postToken(refreshForm(clientID, tokens.RefreshToken))

	// Then it answers invalid_grant
	var body tokenReply
	reply.decode(t, &body)
	if reply.status != http.StatusBadRequest || body.Error != "invalid_grant" {
		t.Errorf("token = %d %s, want 400 invalid_grant", reply.status, reply.body)
	}
}

func TestOAuthToken_RefusesACodeUsedBefore(t *testing.T) {
	t.Parallel()

	// Given a code already traded for tokens
	c := newOAuthServer(t)
	clientID := c.clientID()
	code := c.approve(c.requestID(clientID)).Get("code")
	c.tokens(codeForm(clientID, code))

	// When trading it again
	reply := c.postToken(codeForm(clientID, code))

	// Then it answers invalid_grant
	var body tokenReply
	reply.decode(t, &body)
	if reply.status != http.StatusBadRequest || body.Error != "invalid_grant" {
		t.Errorf("token = %d %s, want 400 invalid_grant", reply.status, reply.body)
	}
}

func TestOAuthAuthorize_RefusesThePlainMethodByRedirect(t *testing.T) {
	t.Parallel()

	// Given a registered client
	c := newOAuthServer(t)
	clientID := c.clientID()

	// When it authorizes with the PKCE method plain
	reply := c.authorize(clientID, oauthRedirect, "plain")

	// Then the browser goes back to the client with invalid_request and the state
	u, err := url.Parse(reply.header.Get("Location"))
	if reply.status != http.StatusFound || err != nil || u.Query().Get("error") != "invalid_request" ||
		u.Query().Get("state") != "st-1" {
		t.Errorf("authorize = %d to %q, want 302 with error=invalid_request", reply.status, reply.header.Get("Location"))
	}
}

func TestFactoryMCP_RefusesAToolTheConnectionWasNotGiven(t *testing.T) {
	t.Parallel()

	// Given a client connected with factory_status only
	c := newOAuthServer(t)
	_, tokens := c.connect()

	// When it calls retry
	result := c.callTool(tokens.AccessToken, "retry")

	// Then the call answers a tool error saying the connection was not given it
	if !result.IsError || !strings.Contains(result.Content[0].Text, "not given") {
		t.Errorf("retry = %+v, want a not-given tool error", result)
	}
}

func TestFactoryMCP_ListsOnlyTheConnectionsTools(t *testing.T) {
	t.Parallel()

	// Given a client connected with factory_status only
	c := newOAuthServer(t)
	_, tokens := c.connect()

	// When it lists its tools
	reply := c.postMCP("/mcp", tokens.AccessToken, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)

	// Then only factory_status is listed
	var rpc rpcReply
	reply.decode(t, &rpc)
	var list struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(rpc.Result, &list); err != nil || len(list.Tools) != 1 ||
		list.Tools[0].Name != "factory_status" {
		t.Errorf("tools/list = %s, want factory_status only", reply.body)
	}
}

func TestFactoryMCP_RefusesARunToken(t *testing.T) {
	t.Parallel()

	// Given a running run with its MCP token
	f := newMCPServer(t)
	c := oauthClient{t: t, f: f}

	// When the run's token is used as a bearer on /mcp
	reply := c.postMCP("/mcp", mcpToken, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)

	// Then it answers 401
	if reply.status != http.StatusUnauthorized {
		t.Errorf("POST /mcp = %d, want 401", reply.status)
	}
}

func TestRunMCP_DoesNotAcceptAConnectionToken(t *testing.T) {
	t.Parallel()

	// Given a connected client
	c := newOAuthServer(t)
	_, tokens := c.connect()

	// When its access token is used as a run's token
	reply := c.postMCP("/mcp/"+tokens.AccessToken, "", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)

	// Then no run is found
	if reply.status != http.StatusNotFound {
		t.Errorf("POST /mcp/{token} = %d, want 404", reply.status)
	}
}

func TestFactoryMCP_AnswersGetWith405(t *testing.T) {
	t.Parallel()

	// Given the router
	c := newOAuthServer(t)

	// When a client GETs /mcp
	reply := c.do(http.MethodGet, "/mcp", nil, "")

	// Then it answers 405 allowing POST
	if reply.status != http.StatusMethodNotAllowed || reply.header.Get("Allow") != http.MethodPost {
		t.Errorf("GET /mcp = %d allowing %q, want 405 allowing POST", reply.status, reply.header.Get("Allow"))
	}
}

func TestOAuthRegister_RefusesANonLoopbackRedirectURI(t *testing.T) {
	t.Parallel()

	// Given the router
	c := newOAuthServer(t)

	// When a client registers a redirect URI on a public host
	reply := c.register("https://evil.example.com/callback")

	// Then it answers 400 invalid_redirect_uri
	var body tokenReply
	reply.decode(t, &body)
	if reply.status != http.StatusBadRequest || body.Error != "invalid_redirect_uri" {
		t.Errorf("register = %d %s, want 400 invalid_redirect_uri", reply.status, reply.body)
	}
}

func TestOAuthAuthorize_RefusesANonLoopbackRedirectURIWithoutRedirecting(t *testing.T) {
	t.Parallel()

	// Given a registered client
	c := newOAuthServer(t)
	clientID := c.clientID()

	// When it authorizes with a redirect URI on a public host
	reply := c.authorize(clientID, "https://evil.example.com/callback", "S256")

	// Then it answers a plain 400 and sends the browser nowhere
	if reply.status != http.StatusBadRequest || reply.header.Get("Location") != "" {
		t.Errorf("authorize = %d to %q, want 400 without Location", reply.status, reply.header.Get("Location"))
	}
}

func TestOAuthRequests_AnswerAnAnsweredRequestWith410(t *testing.T) {
	t.Parallel()

	// Given a request the owner denied
	c := newOAuthServer(t)
	id := c.requestID(c.clientID())
	denied := c.answer(id, `{"allow":false}`)
	var answer struct {
		Redirect string `json:"redirect"`
	}
	denied.decode(t, &answer)
	if denied.status != http.StatusOK || !strings.Contains(answer.Redirect, "error=access_denied") {
		t.Fatalf("deny = %d %s, want 200 with error=access_denied", denied.status, denied.body)
	}

	// When answering it again
	reply := c.answer(id, `{"allow":true,"tools":["factory_status"]}`)

	// Then it answers 410
	if reply.status != http.StatusGone {
		t.Errorf("answer = %d, want 410", reply.status)
	}
}

func TestOAuthRequests_ShowTheRequestToTheSignedInOwner(t *testing.T) {
	t.Parallel()

	// Given a pending request
	c := newOAuthServer(t)
	id := c.requestID(c.clientID())

	// When the Allow page reads it
	header := http.Header{"Cookie": {c.session.Name + "=" + c.session.Value}}
	reply := c.do(http.MethodGet, "/api/oauth/requests/"+url.PathEscape(id), header, "")

	// Then it shows the app, its redirect URI, that it is valid, the default days and the tools
	var body struct {
		AppName     string `json:"appName"`
		RedirectURI string `json:"redirectUri"`
		Valid       bool   `json:"valid"`
		DefaultDays int    `json:"defaultDays"`
		Tools       []struct {
			Name      string `json:"name"`
			Available bool   `json:"available"`
		} `json:"tools"`
	}
	reply.decode(t, &body)
	if reply.status != http.StatusOK || body.AppName != "Claude Code" || body.RedirectURI != oauthRedirect ||
		!body.Valid || body.DefaultDays != 30 || len(body.Tools) != 14 || body.Tools[0].Name != "factory_status" ||
		!body.Tools[0].Available {
		t.Errorf("request = %d %s", reply.status, reply.body)
	}
}

func TestOAuthRequests_NeedASession(t *testing.T) {
	t.Parallel()

	// Given a pending request
	c := newOAuthServer(t)
	id := c.requestID(c.clientID())

	// When it is answered without a session
	reply := c.do(http.MethodPost, "/api/oauth/requests/"+url.PathEscape(id),
		http.Header{"Content-Type": {"application/json"}}, `{"allow":true,"tools":["factory_status"]}`)

	// Then it answers 401
	if reply.status != http.StatusUnauthorized {
		t.Errorf("answer = %d, want 401", reply.status)
	}
}

func TestOAuthAuthorize_AcceptsTheRegisteredLoopbackURIOnAnotherPort(t *testing.T) {
	t.Parallel()

	// Given a client registered for http://127.0.0.1:43123/callback
	c := newOAuthServer(t)
	clientID := c.clientID()

	// When it authorizes with the same URI on port 51234 and the owner allows it
	reply := c.authorize(clientID, "http://127.0.0.1:51234/callback", "S256")
	id, ok := strings.CutPrefix(reply.header.Get("Location"), "/#allow/request=")
	if reply.status != http.StatusFound || !ok || id == "" {
		t.Fatalf("authorize = %d to %q, want 302 to /#allow/request=<id>", reply.status, reply.header.Get("Location"))
	}
	allowed := c.answer(id, `{"allow":true,"name":"My laptop","tools":["factory_status"],"days":30}`)

	// Then the Allow answer redirects to port 51234
	var answer struct {
		Redirect string `json:"redirect"`
	}
	allowed.decode(t, &answer)
	if allowed.status != http.StatusOK || !strings.HasPrefix(answer.Redirect, "http://127.0.0.1:51234/callback?") {
		t.Errorf("allow = %d %s, want 200 with a redirect to http://127.0.0.1:51234/callback", allowed.status, allowed.body)
	}
}
