package mcpauth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// maxBody limits what is read of any answer.
const maxBody = 1 << 20

// Request is a sign-in to start.
type Request struct {
	// URL is the MCP server's address.
	URL string
	// RedirectURI is where the browser is sent back with the code.
	RedirectURI string
	// Prior is the access of an earlier sign-in, whose client is used again when it was registered at the same token
	// endpoint; zero when there is none.
	Prior Access
	// HTTP sends every request; nil for a client that follows no redirect.
	HTTP *http.Client
}

// SignIn is a started sign-in, waiting for the code the browser brings back. Its verifier never leaves it.
type SignIn struct {
	client       *http.Client
	authorizeURL string
	state        string
	verifier     string
	redirectURI  string
	resource     string
	serverURL    string
	reg          registration
}

// registration is a client registered at an authorization server for a redirect address.
type registration struct {
	clientID, clientSecret, tokenEndpoint, redirectURI string
}

// AuthorizeURL is the address the person opens in a browser to sign in.
func (s *SignIn) AuthorizeURL() string { return s.authorizeURL }

// State is the random value the browser brings back beside the code, telling this sign-in's answer from others.
func (s *SignIn) State() string { return s.state }

// Start finds the MCP server's authorization server, registers a client when Prior has none for it and the redirect
// address, and builds the authorize address with a PKCE S256 challenge, a random state, the server as resource, the
// redirect address and the scope the server asks for. It refuses plain http to any host but loopback, a server whose
// metadata names another server as its resource, and authorization server metadata of another issuer.
func Start(ctx context.Context, r Request) (*SignIn, error) {
	client := r.HTTP
	if client == nil {
		client = &http.Client{CheckRedirect: refuseRedirect, Timeout: 30 * time.Second}
	}
	server, err := checkURL("the MCP server's address", r.URL)
	if err != nil {
		return nil, err
	}
	if _, err := url.Parse(r.RedirectURI); err != nil || r.RedirectURI == "" {
		return nil, errors.New("the redirect address does not parse")
	}
	resource, challengeScope, err := findResource(ctx, client, server)
	if err != nil {
		return nil, err
	}
	if resource.Resource != "" && !sameResource(server, resource.Resource) {
		return nil, errors.New("the MCP server's metadata names another server as its resource")
	}
	meta, err := findAuthorizationServer(ctx, client, resource.AuthorizationServers)
	if err != nil {
		return nil, err
	}
	reg := registration{r.Prior.ClientID, r.Prior.ClientSecret, r.Prior.TokenEndpoint, r.Prior.RedirectURI}
	if reg.clientID == "" || reg.tokenEndpoint != meta.TokenEndpoint || reg.redirectURI != r.RedirectURI {
		if reg, err = register(ctx, client, meta, r.RedirectURI); err != nil {
			return nil, err
		}
	}
	verifier, state := rand.Text()+rand.Text(), rand.Text()+rand.Text()
	sum := sha256.Sum256([]byte(verifier))
	resourceID := resource.Resource
	if resourceID == "" {
		resourceID = r.URL
	}
	authorize, err := checkURL("the authorization endpoint", meta.AuthorizationEndpoint)
	if err != nil {
		return nil, err
	}
	q := authorize.Query()
	for k, v := range map[string]string{
		"response_type": "code", "client_id": reg.clientID, "redirect_uri": r.RedirectURI,
		"code_challenge": base64.RawURLEncoding.EncodeToString(sum[:]), "code_challenge_method": "S256",
		"state": state, "resource": resourceID,
	} {
		q.Set(k, v)
	}
	// The MCP specification's scope selection: the 401's scope, else every scope the resource metadata lists.
	scope := challengeScope
	if scope == "" {
		scope = strings.Join(resource.ScopesSupported, " ")
	}
	if scope != "" {
		q.Set("scope", scope)
	}
	authorize.RawQuery = q.Encode()
	return &SignIn{
		client: client, authorizeURL: authorize.String(), state: state, verifier: verifier,
		redirectURI: r.RedirectURI, resource: resourceID, serverURL: r.URL, reg: reg,
	}, nil
}

// sameResource reports whether resource, the resource the server's metadata names, is server or a part of its origin
// above it, as a resource indicator for server must be (RFC 8707, RFC 9728).
func sameResource(server *url.URL, resource string) bool {
	u, err := url.Parse(resource)
	if err != nil || u.Fragment != "" || !strings.EqualFold(u.Scheme, server.Scheme) ||
		!strings.EqualFold(u.Host, server.Host) {
		return false
	}
	path := strings.TrimSuffix(u.EscapedPath(), "/")
	serverPath := strings.TrimSuffix(server.EscapedPath(), "/")
	return path == serverPath || strings.HasPrefix(serverPath, path+"/")
}

// Exchange swaps code for access at the token endpoint, sending the verifier. Its errors never hold the code.
func (s *SignIn) Exchange(ctx context.Context, code string) (Access, error) {
	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {s.redirectURI},
		"client_id": {s.reg.clientID}, "code_verifier": {s.verifier}, "resource": {s.resource},
	}
	return requestAccess(ctx, s.client, form, "the code", Access{
		ClientID: s.reg.clientID, ClientSecret: s.reg.clientSecret, TokenEndpoint: s.reg.tokenEndpoint,
		Resource: s.resource, ServerURL: s.serverURL, RedirectURI: s.reg.redirectURI,
	})
}

// refusalError is a token endpoint's answer other than 200. coded is whether it had an error code at all, also one of
// a form code leaves out.
type refusalError struct {
	what   string
	status int
	code   string
	coded  bool
}

func (e *refusalError) Error() string {
	if e.code == "" {
		return fmt.Sprintf("the token endpoint refused %s with status %d", e.what, e.status)
	}
	return fmt.Sprintf("the token endpoint refused %s with status %d (%s)", e.what, e.status, e.code)
}

// grantRefused reports an OAuth refusal of the grant or the client (RFC 6749 §5.2), not a failure that may pass.
func (e *refusalError) grantRefused() bool {
	switch e.status {
	case http.StatusBadRequest, http.StatusUnauthorized:
		switch e.code {
		case "invalid_grant", "invalid_client", "unauthorized_client":
			return true
		case "":
			return e.status == http.StatusUnauthorized && !e.coded
		}
	}
	return false
}

// requestAccess posts form to client's token endpoint, returning client with the tokens of the answer. A refresh
// token the answer lacks is left as client had it. Its errors never hold what form sends.
func requestAccess(ctx context.Context, httpClient *http.Client, form url.Values, what string, client Access) (Access,
	error,
) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, client.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return Access{}, errors.New("the token request could not be made")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if client.ClientSecret != "" {
		req.SetBasicAuth(url.QueryEscape(client.ClientID), url.QueryEscape(client.ClientSecret))
	}
	sent := time.Now()
	resp, err := httpClient.Do(req)
	if err != nil {
		// Without the cause, which quotes the request's address.
		return Access{}, errors.New("the token endpoint could not be reached")
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return Access{}, errors.New("the token endpoint's answer could not be read")
	}
	if resp.StatusCode != http.StatusOK {
		return Access{}, &refusalError{
			what: what, status: resp.StatusCode, code: oauthError(body), coded: hasOAuthError(body),
		}
	}
	var answer struct {
		AccessToken  string `json:"access_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int64  `json:"expires_in"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(body, &answer); err != nil || answer.AccessToken == "" {
		return Access{}, errors.New("the token endpoint answered without an access token")
	}
	if !strings.EqualFold(answer.TokenType, "bearer") {
		return Access{}, errors.New("the token endpoint answered with a token that is not a bearer token")
	}
	client.AccessToken, client.Expiry = answer.AccessToken, time.Time{}
	if answer.RefreshToken != "" {
		client.RefreshToken = answer.RefreshToken
	}
	if answer.ExpiresIn > 0 {
		client.Expiry = sent.Add(time.Duration(answer.ExpiresIn) * time.Second).UTC()
	}
	return client, nil
}

var errorCode = regexp.MustCompile(`^[a-z_]{1,64}$`)

// oauthErrorCode is the OAuth error code of a refusal, as " (code)", and "" when there is none of the plain form.
func oauthErrorCode(body []byte) string {
	if code := oauthError(body); code != "" {
		return " (" + code + ")"
	}
	return ""
}

// oauthError is the OAuth error code of a refusal, and "" when there is none of the plain form; the rest of the body is
// never quoted, as the server chooses it.
func oauthError(body []byte) string {
	var refusal struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &refusal) != nil || !errorCode.MatchString(refusal.Error) {
		return ""
	}
	return refusal.Error
}

// hasOAuthError reports whether a refusal's body has an OAuth error code, of any form.
func hasOAuthError(body []byte) bool {
	var refusal struct {
		Error string `json:"error"`
	}
	return json.Unmarshal(body, &refusal) == nil && refusal.Error != ""
}

// resourceMetadata is a server's protected resource metadata (RFC 9728).
type resourceMetadata struct {
	Resource             string   `json:"resource"`
	AuthorizationServers []string `json:"authorization_servers"`
	ScopesSupported      []string `json:"scopes_supported"`
}

// findResource reads the resource metadata named by the server's 401, or else at its well-known addresses, and gives
// the scope that 401 asks for.
func findResource(ctx context.Context, client *http.Client, server *url.URL) (resourceMetadata, string, error) {
	var candidates []string
	named, scope, err := challenge(ctx, client, server)
	if err != nil {
		return resourceMetadata{}, "", err
	}
	if named != "" {
		candidates = append(candidates, named)
	}
	origin := server.Scheme + "://" + server.Host
	if path := strings.TrimSuffix(server.EscapedPath(), "/"); path != "" {
		candidates = append(candidates, origin+"/.well-known/oauth-protected-resource"+path)
	}
	candidates = append(candidates, origin+"/.well-known/oauth-protected-resource")
	for _, candidate := range candidates {
		var meta resourceMetadata
		found, err := getJSON(ctx, client, "the resource metadata", candidate, &meta)
		if err != nil {
			return resourceMetadata{}, "", err
		}
		if found && len(meta.AuthorizationServers) > 0 {
			return meta, scope, nil
		}
	}
	return resourceMetadata{}, "", errors.New("the MCP server names no authorization server; it may need no sign-in")
}

var (
	resourceMetadataParam = regexp.MustCompile(`resource_metadata="([^"]*)"`)
	scopeParam            = regexp.MustCompile(`(?:^|[\s,])scope="([^"]*)"`)
)

// challenge is the resource_metadata and the scope of the WWW-Authenticate of the server's 401 to an initialize, ""
// for each it lacks or when the server answers otherwise.
func challenge(ctx context.Context, client *http.Client, server *url.URL) (metadata, scope string, err error) {
	body := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18",` +
		`"capabilities":{},"clientInfo":{"name":"schematicx","version":"1"}}}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.String(), bytes.NewReader(body))
	if err != nil {
		return "", "", errors.New("the request to the MCP server could not be made")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := client.Do(req)
	if err != nil {
		return "", "", errors.New("the MCP server could not be reached")
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		return "", "", nil
	}
	for _, h := range resp.Header.Values("WWW-Authenticate") {
		if m := scopeParam.FindStringSubmatch(h); m != nil && scope == "" {
			scope = m[1]
		}
		if m := resourceMetadataParam.FindStringSubmatch(h); m != nil && metadata == "" {
			if _, err := checkURL("the resource metadata address", m[1]); err != nil {
				return "", "", err
			}
			metadata = m[1]
		}
	}
	return metadata, scope, nil
}

// serverMetadata is an authorization server's metadata (RFC 8414).
type serverMetadata struct {
	Issuer                        string   `json:"issuer"`
	AuthorizationEndpoint         string   `json:"authorization_endpoint"`
	TokenEndpoint                 string   `json:"token_endpoint"`
	RegistrationEndpoint          string   `json:"registration_endpoint"`
	CodeChallengeMethodsSupported []string `json:"code_challenge_methods_supported"`
}

// findAuthorizationServer reads the metadata of the first of issuers, at the addresses RFC 8414 and OpenID Connect
// give it, refusing metadata whose issuer is not that one (RFC 8414 §3.3).
func findAuthorizationServer(ctx context.Context, client *http.Client, issuers []string) (serverMetadata, error) {
	issuer, err := checkURL("the authorization server's address", issuers[0])
	if err != nil {
		return serverMetadata{}, err
	}
	origin := issuer.Scheme + "://" + issuer.Host
	path := strings.TrimSuffix(issuer.EscapedPath(), "/")
	candidates := []string{
		origin + "/.well-known/oauth-authorization-server" + path,
		origin + "/.well-known/openid-configuration" + path,
	}
	if path != "" {
		candidates = append(candidates, origin+path+"/.well-known/openid-configuration")
	}
	for _, candidate := range candidates {
		var meta serverMetadata
		found, err := getJSON(ctx, client, "the authorization server's metadata", candidate, &meta)
		if err != nil {
			return serverMetadata{}, err
		}
		if !found {
			continue
		}
		if meta.Issuer != issuers[0] {
			return serverMetadata{}, errors.New("the authorization server's metadata names another issuer, or none")
		}
		if !slices.Contains(meta.CodeChallengeMethodsSupported, "S256") {
			return serverMetadata{}, errors.New("the authorization server does not say it supports PKCE S256")
		}
		if meta.AuthorizationEndpoint == "" || meta.TokenEndpoint == "" {
			return serverMetadata{}, errors.New("the authorization server's metadata lacks an authorize or token endpoint")
		}
		if _, err := checkURL("the token endpoint", meta.TokenEndpoint); err != nil {
			return serverMetadata{}, err
		}
		return meta, nil
	}
	return serverMetadata{}, errors.New("the authorization server's metadata was not found")
}

// register registers a client for redirectURI at the authorization server (RFC 7591).
func register(ctx context.Context, client *http.Client, meta serverMetadata, redirectURI string) (registration, error) {
	if meta.RegistrationEndpoint == "" {
		return registration{}, errors.New("the authorization server lets no client register, and none is known for it")
	}
	if _, err := checkURL("the registration endpoint", meta.RegistrationEndpoint); err != nil {
		return registration{}, err
	}
	body, err := json.Marshal(map[string]any{
		"client_name": "schematicx", "redirect_uris": []string{redirectURI},
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
		"token_endpoint_auth_method": "none",
	})
	if err != nil {
		return registration{}, fmt.Errorf("encode the registration: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, meta.RegistrationEndpoint, bytes.NewReader(body))
	if err != nil {
		return registration{}, errors.New("the registration request could not be made")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return registration{}, errors.New("the registration endpoint could not be reached")
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return registration{}, errors.New("the registration endpoint's answer could not be read")
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return registration{}, fmt.Errorf("the registration endpoint refused the client with status %d%s",
			resp.StatusCode, oauthErrorCode(answer))
	}
	var registered struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if err := json.Unmarshal(answer, &registered); err != nil || registered.ClientID == "" {
		return registration{}, errors.New("the registration endpoint answered without a client id")
	}
	return registration{registered.ClientID, registered.ClientSecret, meta.TokenEndpoint, redirectURI}, nil
}

// getJSON reads the JSON at raw into into, reporting false when there is none there.
func getJSON(ctx context.Context, client *http.Client, what, raw string, into any) (bool, error) {
	if _, err := checkURL(what, raw); err != nil {
		return false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return false, fmt.Errorf("the request for %s could not be made", what)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return false, fmt.Errorf("%s could not be reached", what)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false, nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(into); err != nil {
		return false, fmt.Errorf("%s is not JSON", what)
	}
	return true, nil
}

// checkURL parses raw, wanting https, or http to loopback. Its errors leave raw out, as it may hold a password.
func checkURL(what, raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	switch {
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "":
		return nil, fmt.Errorf("%s is not an http or https address", what)
	case u.User != nil:
		return nil, fmt.Errorf("%s holds a user or password", what)
	case u.Scheme == "http" && !isLoopback(u.Hostname()):
		return nil, fmt.Errorf("%s is plain http to a host off loopback; use https", what)
	}
	return u, nil
}

// Exact case: Go's transport bypasses HTTP_PROXY only for lower-case localhost, so other spellings may cross a proxy.
func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// refuseRedirect keeps the code, the verifier and the client's secret from going to an address nobody chose.
func refuseRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}
