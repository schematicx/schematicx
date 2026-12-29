// Package mcpauthtest serves an MCP server that needs a bearer token together with the OAuth authorization server
// that issues it, as the MCP specification's authorization describes. It is for tests only.
package mcpauthtest

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Tool is the one tool the MCP server offers.
const Tool = "search"

// Answer is the text a call of Tool answers with.
const Answer = "found 3 notes"

// Options change how the servers answer.
type Options struct {
	// NoResourceMetadataHeader leaves resource_metadata out of the 401, so the metadata is found at its well-known
	// address only.
	NoResourceMetadataHeader bool
	// Scope is a scope the authorization server refuses an authorize request without, which the 401 asks for.
	Scope string
	// ScopeInMetadataOnly leaves the scope out of the 401, so only the resource metadata's scopes_supported lists it.
	ScopeInMetadataOnly bool
	// Resource is the resource the metadata names in place of the MCP server's own address.
	Resource string
	// Issuer is the issuer the authorization server's metadata names in place of its own address; "-" names none.
	Issuer string
}

// Call is a call of Tool the MCP server answered.
type Call struct {
	Authorization string
}

// Server is the MCP server at MCPURL and its authorization server at URL.
type Server struct {
	URL    string
	MCPURL string
	opts   Options

	mu            sync.Mutex
	registrations int
	clients       map[string]string
	codes         map[string]grant
	access        []string
	refresh       []string
	calls         []Call
	authorized    []string
	// expired are access tokens the MCP server refuses as run out, and spent refresh tokens already swapped.
	expired, spent map[string]bool
	expireAtCall   bool
	// refusal is the token endpoint's answer to every refresh, when it refuses them.
	refusal   *refusal
	refreshes int
}

type refusal struct {
	status int
	body   string
}

// grant is what an authorization code was issued for.
type grant struct {
	clientID, redirectURI, challenge, resource string
}

// New serves both until the test ends.
func New(t testing.TB, opts Options) *Server {
	t.Helper()
	s := &Server{
		opts: opts, clients: map[string]string{}, codes: map[string]grant{}, expired: map[string]bool{},
		spent: map[string]bool{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /mcp", s.mcp)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", s.protectedResource)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.authorizationServer)
	mux.HandleFunc("POST /register", s.register)
	mux.HandleFunc("GET /authorize", s.authorize)
	mux.HandleFunc("POST /token", s.token)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	s.URL = ts.URL
	s.MCPURL = ts.URL + "/mcp"
	return s
}

// Registrations is how many clients registered.
func (s *Server) Registrations() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.registrations
}

// Calls are the calls of Tool answered so far.
func (s *Server) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

// Authorizations are the Authorization headers of every request the MCP server got, "" for one without.
func (s *Server) Authorizations() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.authorized)
}

// Issued are the access and refresh tokens issued so far.
func (s *Server) Issued() (access, refresh []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.access), slices.Clone(s.refresh)
}

// Expire makes every access token issued so far run out, so the MCP server refuses it.
func (s *Server) Expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.access {
		s.expired[a] = true
	}
}

// ExpireAtNextCall makes every access token issued so far run out when the next call of Tool arrives, which is then
// refused.
func (s *Server) ExpireAtNextCall() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireAtCall = true
}

// RefuseRefresh makes the token endpoint refuse every refresh token from now on, as an invalid grant.
func (s *Server) RefuseRefresh() {
	s.RefuseRefreshWith(http.StatusBadRequest, `{"error":"invalid_grant"}`)
}

// RefuseRefreshWith makes the token endpoint answer every refresh from now on with status and body.
func (s *Server) RefuseRefreshWith(status int, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refusal = &refusal{status: status, body: body}
}

// Refreshes is how many refresh requests the token endpoint got, refused ones too.
func (s *Server) Refreshes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refreshes
}

// Approve is the browser approving the sign-in at authorizeURL: it gets the page and returns the address it is sent
// back to, which holds the code and the state.
func (s *Server) Approve(t testing.TB, authorizeURL string) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, authorizeURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("authorize = %d %s, want 302", resp.StatusCode, body)
	}
	return resp.Header.Get("Location")
}

func (s *Server) protectedResource(w http.ResponseWriter, _ *http.Request) {
	meta := map[string]any{"resource": s.resource(), "authorization_servers": []string{s.URL}}
	if s.opts.Scope != "" {
		meta["scopes_supported"] = []string{s.opts.Scope}
	}
	writeJSON(w, http.StatusOK, meta)
}

func (s *Server) resource() string {
	if s.opts.Resource != "" {
		return s.opts.Resource
	}
	return s.MCPURL
}

func (s *Server) authorizationServer(w http.ResponseWriter, _ *http.Request) {
	meta := map[string]any{
		"issuer": s.URL, "authorization_endpoint": s.URL + "/authorize", "token_endpoint": s.URL + "/token",
		"registration_endpoint": s.URL + "/register", "response_types_supported": []string{"code"},
		"code_challenge_methods_supported": []string{"S256"},
	}
	switch s.opts.Issuer {
	case "":
	case "-":
		delete(meta, "issuer")
	default:
		meta["issuer"] = s.opts.Issuer
	}
	writeJSON(w, http.StatusOK, meta)
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RedirectURIs []string `json:"redirect_uris"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.RedirectURIs) != 1 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_redirect_uri"})
		return
	}
	s.mu.Lock()
	s.registrations++
	id := "client-" + rand.Text()
	s.clients[id] = req.RedirectURIs[0]
	s.mu.Unlock()
	writeJSON(w, http.StatusCreated, map[string]any{"client_id": id, "redirect_uris": req.RedirectURIs})
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	s.mu.Lock()
	redirect, known := s.clients[q.Get("client_id")]
	s.mu.Unlock()
	switch {
	case !known || redirect != q.Get("redirect_uri"):
		http.Error(w, "unknown client or redirect", http.StatusBadRequest)
		return
	case q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" ||
		q.Get("code_challenge") == "" || q.Get("state") == "" || q.Get("resource") != s.resource():
		http.Error(w, "not a PKCE S256 code request for this resource", http.StatusBadRequest)
		return
	case s.opts.Scope != "" && q.Get("scope") != s.opts.Scope:
		http.Error(w, "the request lacks the scope the server needs", http.StatusBadRequest)
		return
	}
	code := "code-" + rand.Text()
	s.mu.Lock()
	s.codes[code] = grant{
		clientID: q.Get("client_id"), redirectURI: redirect, challenge: q.Get("code_challenge"),
		resource: q.Get("resource"),
	}
	s.mu.Unlock()
	back, err := url.Parse(redirect)
	if err != nil {
		http.Error(w, "bad redirect", http.StatusBadRequest)
		return
	}
	back.RawQuery = url.Values{"code": {code}, "state": {q.Get("state")}}.Encode()
	http.Redirect(w, r, back.String(), http.StatusFound)
}

// token swaps a code for access once, checking the verifier against the code's S256 challenge, or a refresh token for
// new access, issuing a new refresh token in its place.
func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	f := r.PostForm
	if f.Get("grant_type") == "refresh_token" {
		s.refreshToken(w, f)
		return
	}
	s.mu.Lock()
	g, ok := s.codes[f.Get("code")]
	delete(s.codes, f.Get("code"))
	s.mu.Unlock()
	sum := sha256.Sum256([]byte(f.Get("code_verifier")))
	if f.Get("grant_type") != "authorization_code" || !ok || g.clientID != f.Get("client_id") ||
		g.redirectURI != f.Get("redirect_uri") || g.resource != f.Get("resource") ||
		base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		return
	}
	s.issue(w)
}

func (s *Server) refreshToken(w http.ResponseWriter, f url.Values) {
	s.mu.Lock()
	s.refreshes++
	_, known := s.clients[f.Get("client_id")]
	token := f.Get("refresh_token")
	refused := s.refusal
	ok := refused == nil && known && slices.Contains(s.refresh, token) && !s.spent[token] &&
		f.Get("resource") == s.MCPURL
	if ok {
		s.spent[token] = true
	}
	s.mu.Unlock()
	if refused != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(refused.status)
		_, _ = w.Write([]byte(refused.body))
		return
	}
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		return
	}
	s.issue(w)
}

func (s *Server) issue(w http.ResponseWriter) {
	access, refresh := "access-"+rand.Text(), "refresh-"+rand.Text()
	s.mu.Lock()
	s.access = append(s.access, access)
	s.refresh = append(s.refresh, refresh)
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": access, "token_type": "Bearer", "expires_in": 3600, "refresh_token": refresh,
	})
}

func (s *Server) mcp(w http.ResponseWriter, r *http.Request) {
	authorization := r.Header.Get("Authorization")
	s.mu.Lock()
	s.authorized = append(s.authorized, authorization)
	token := strings.TrimPrefix(authorization, "Bearer ")
	allowed := slices.Contains(s.access, token) && !s.expired[token]
	s.mu.Unlock()
	if !allowed {
		challenge := `Bearer error="invalid_token"`
		if !s.opts.NoResourceMetadataHeader {
			challenge += `, resource_metadata="` + s.URL + `/.well-known/oauth-protected-resource/mcp"`
		}
		if s.opts.Scope != "" && !s.opts.ScopeInMetadataOnly {
			challenge += `, scope="` + s.opts.Scope + `"`
		}
		w.Header().Set("WWW-Authenticate", challenge)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if req.ID == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var result any
	switch req.Method {
	case "initialize":
		result = map[string]any{
			"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
			"serverInfo": map[string]any{"name": "notes", "version": "1"},
		}
	case "tools/list":
		result = map[string]any{"tools": []map[string]any{{"name": Tool, "inputSchema": map[string]any{"type": "object"}}}}
	case "tools/call":
		s.mu.Lock()
		if s.expireAtCall {
			s.expireAtCall = false
			for _, a := range s.access {
				s.expired[a] = true
			}
			s.mu.Unlock()
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		s.calls = append(s.calls, Call{Authorization: authorization})
		s.mu.Unlock()
		result = map[string]any{"content": []map[string]any{{"type": "text", "text": Answer}}}
	default:
		writeJSON(w, http.StatusOK, map[string]any{
			"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "unknown method"},
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
