package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/connection"
	"github.com/schematicx/schematicx/internal/oversight"
)

const maxOAuthBody = 16 << 10

// origin is the server's own origin as the request names it; requireLocalHost has checked the Host.
func origin(r *http.Request) string {
	return "http://" + r.Host
}

// protectedResource handles GET /.well-known/oauth-protected-resource and its /mcp form: the RFC 9728 metadata of
// the factory MCP endpoint at /mcp.
func (a *api) protectedResource(w http.ResponseWriter, r *http.Request) {
	o := origin(r)
	a.writeJSON(w, r, http.StatusOK, map[string]any{
		"resource":                 o + "/mcp",
		"authorization_servers":    []string{o},
		"bearer_methods_supported": []string{"header"},
	})
}

// authorizationServer handles GET /.well-known/oauth-authorization-server: the RFC 8414 metadata of the factory's
// OAuth server, for public clients with PKCE S256.
func (a *api) authorizationServer(w http.ResponseWriter, r *http.Request) {
	o := origin(r)
	a.writeJSON(w, r, http.StatusOK, map[string]any{
		"issuer":                                o,
		"authorization_endpoint":                o + "/oauth/authorize",
		"token_endpoint":                        o + "/oauth/token",
		"registration_endpoint":                 o + "/oauth/register",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none"},
	})
}

func (a *api) writeOAuthError(w http.ResponseWriter, r *http.Request, status int, code, description string) {
	w.Header().Set("Cache-Control", "no-store")
	a.writeJSON(w, r, status, map[string]string{"error": code, "error_description": description})
}

// register handles POST /oauth/register, RFC 7591 dynamic registration of a public client: a JSON body with
// client_name and redirect_uris, each an http loopback URL. It answers 201 with the client_id; a redirect URI that is
// not loopback answers 400 invalid_redirect_uri, a client asking to authenticate at the token endpoint 400
// invalid_client_metadata.
func (a *api) register(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ClientName              string   `json:"client_name"`
		RedirectURIs            []string `json:"redirect_uris"`
		TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxOAuthBody)).Decode(&body); err != nil {
		a.writeOAuthError(w, r, http.StatusBadRequest, "invalid_client_metadata", "the body must be a JSON object")
		return
	}
	if body.TokenEndpointAuthMethod != "" && body.TokenEndpointAuthMethod != "none" {
		a.writeOAuthError(w, r, http.StatusBadRequest, "invalid_client_metadata",
			"only public clients are supported: token_endpoint_auth_method must be none")
		return
	}
	client, err := a.connections.Register(r.Context(), body.ClientName, body.RedirectURIs)
	if errors.Is(err, connection.ErrInvalidRedirectURI) {
		a.writeOAuthError(w, r, http.StatusBadRequest, "invalid_redirect_uri", err.Error())
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	a.writeJSON(w, r, http.StatusCreated, map[string]any{
		"client_id":                  client.ID,
		"client_id_issued_at":        a.now().Unix(),
		"client_name":                client.Name,
		"redirect_uris":              client.RedirectURIs,
		"token_endpoint_auth_method": "none",
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
	})
}

// authorize handles GET /oauth/authorize. A valid request (a registered client and redirect_uri, response_type code,
// a code_challenge with method S256 and a state) is stored pending and redirects the browser to the client's Allow page
// at /#allow/request=<id>. An invalid one redirects to the client with error and state, or answers a plain 400 when the
// client or redirect_uri cannot be trusted.
func (a *api) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id, err := a.connections.Authorize(r.Context(), connection.AuthorizeParams{
		ClientID: q.Get("client_id"), RedirectURI: q.Get("redirect_uri"), ResponseType: q.Get("response_type"),
		CodeChallenge: q.Get("code_challenge"), CodeChallengeMethod: q.Get("code_challenge_method"),
		State: q.Get("state"),
	})
	var authErr *connection.AuthorizeError
	switch {
	case errors.As(err, &authErr) && authErr.RedirectURI == "":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, "This sign-in request is not valid: "+authErr.Description+".\n")
	case errors.As(err, &authErr):
		http.Redirect(w, r, redirectWith(authErr.RedirectURI, url.Values{
			"error": {authErr.Code}, "error_description": {authErr.Description}, "state": {authErr.State},
		}), http.StatusFound)
	case err != nil:
		a.internalError(w, r, err)
	default:
		http.Redirect(w, r, "/#allow/request="+url.QueryEscape(id), http.StatusFound)
	}
}

// redirectWith is uri with params added to its query; empty values are left out.
func redirectWith(uri string, params url.Values) string {
	u, err := url.Parse(uri)
	if err != nil {
		return uri
	}
	q := u.Query()
	for k, vs := range params {
		if len(vs) > 0 && vs[0] != "" {
			q.Set(k, vs[0])
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// token handles POST /oauth/token, form-encoded: grant_type authorization_code with code, redirect_uri, client_id and
// code_verifier, or refresh_token with refresh_token and client_id. It answers the access token, valid an hour, and a
// new refresh token; a refused grant answers 400 with an RFC 6749 error such as invalid_grant.
func (a *api) token(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxOAuthBody)
	if err := r.ParseForm(); err != nil {
		a.writeOAuthError(w, r, http.StatusBadRequest, "invalid_request", "the body must be form-encoded")
		return
	}
	form := r.PostForm
	var tokens connection.Tokens
	var err error
	switch form.Get("grant_type") {
	case "authorization_code":
		if form.Get("code") == "" || form.Get("client_id") == "" || form.Get("code_verifier") == "" {
			a.writeOAuthError(w, r, http.StatusBadRequest, "invalid_request",
				"code, client_id and code_verifier are required")
			return
		}
		tokens, err = a.connections.Exchange(r.Context(), form.Get("client_id"), form.Get("code"),
			form.Get("redirect_uri"), form.Get("code_verifier"))
	case "refresh_token":
		if form.Get("refresh_token") == "" || form.Get("client_id") == "" {
			a.writeOAuthError(w, r, http.StatusBadRequest, "invalid_request", "refresh_token and client_id are required")
			return
		}
		tokens, err = a.connections.Refresh(r.Context(), form.Get("client_id"), form.Get("refresh_token"))
	default:
		a.writeOAuthError(w, r, http.StatusBadRequest, "unsupported_grant_type",
			"grant_type must be authorization_code or refresh_token")
		return
	}
	if errors.Is(err, connection.ErrInvalidGrant) {
		a.writeOAuthError(w, r, http.StatusBadRequest, "invalid_grant", "the grant is invalid, used or expired")
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	a.writeJSON(w, r, http.StatusOK, map[string]any{
		"access_token":  tokens.AccessToken,
		"token_type":    "Bearer",
		"expires_in":    int64(tokens.ExpiresIn / time.Second),
		"refresh_token": tokens.RefreshToken,
	})
}

type oauthToolWire struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Writes      bool   `json:"writes"`
	Available   bool   `json:"available"`
}

// getOAuthRequest handles GET /api/oauth/requests/{id}: the pending authorization request for the Allow page, with
// the app's name, its redirect URI, whether it can still be answered, the default days a connection lasts and every
// factory tool with its description, whether it writes and whether it can be granted yet. An unknown id answers 404.
func (a *api) getOAuthRequest(w http.ResponseWriter, r *http.Request) {
	req, err := a.connections.Request(r.Context(), r.PathValue("id"))
	if errors.Is(err, connection.ErrNotFound) {
		a.writeError(w, r, http.StatusNotFound, "no such request")
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	catalogue := oversight.Tools()
	tools := make([]oauthToolWire, 0, len(catalogue))
	for _, t := range catalogue {
		tools = append(tools, oauthToolWire{
			Name: t.Name, Description: t.Description, Writes: t.Writes, Available: t.Available(),
		})
	}
	a.writeJSON(w, r, http.StatusOK, map[string]any{
		"appName":     req.ClientName,
		"redirectUri": req.RedirectURI,
		"valid":       req.Valid,
		"defaultDays": connection.DefaultDays,
		"maxDays":     connection.MaxDays,
		"tools":       tools,
	})
}

// answerOAuthRequest handles POST /api/oauth/requests/{id} with {"allow": true, "name", "tools", "days"} or
// {"allow": false}, and answers {"redirect": url}: the client's redirect URI with code and state, or with
// error=access_denied and state. An approval breaking a rule (no tools, a tool that cannot be granted, days outside
// 1..365) answers 400, an unknown id 404, and a request answered already or expired 410.
func (a *api) answerOAuthRequest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Allow *bool    `json:"allow"`
		Name  string   `json:"name"`
		Tools []string `json:"tools"`
		Days  int      `json:"days"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxOAuthBody)).Decode(&body); err != nil || body.Allow == nil {
		a.writeError(w, r, http.StatusBadRequest, "the body must be {\"allow\": true|false, …}")
		return
	}
	var answer connection.Answer
	var err error
	if *body.Allow {
		answer, err = a.connections.Approve(r.Context(), r.PathValue("id"),
			connection.Approval{Name: body.Name, Tools: body.Tools, Days: body.Days})
	} else {
		answer, err = a.connections.Deny(r.Context(), r.PathValue("id"))
	}
	var approvalErr *connection.ApprovalError
	switch {
	case errors.Is(err, connection.ErrNotFound):
		a.writeError(w, r, http.StatusNotFound, "no such request")
	case errors.Is(err, connection.ErrGone):
		a.writeError(w, r, http.StatusGone, "the request was answered already or has expired")
	case errors.As(err, &approvalErr):
		a.writeError(w, r, http.StatusBadRequest, approvalErr.Reason)
	case err != nil:
		a.internalError(w, r, err)
	default:
		a.writeJSON(w, r, http.StatusOK, map[string]string{"redirect": redirectWith(answer.RedirectURI, url.Values{
			"code": {answer.Code}, "error": {answer.Error}, "state": {answer.State},
		})})
	}
}

// factoryMCP handles POST /mcp, the factory's MCP endpoint for connections, as POST /mcp/{token} handles JSON-RPC.
// The bearer token comes only from the Authorization header; a missing, unknown or expired one answers 401 with a
// WWW-Authenticate header naming the protected-resource metadata. tools/list shows the connection's tools only.
func (a *api) factoryMCP(w http.ResponseWriter, r *http.Request) {
	scheme, bearer, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		bearer = ""
	}
	conn, err := a.connections.Check(r.Context(), strings.TrimSpace(bearer))
	if errors.Is(err, connection.ErrInvalidToken) {
		w.Header().Set("WWW-Authenticate",
			`Bearer resource_metadata="`+origin(r)+`/.well-known/oauth-protected-resource"`)
		a.writeError(w, r, http.StatusUnauthorized, "a valid bearer token is required")
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	a.serveMCP(w, r, a.oversight.For(conn.Name, conn.Tools))
}
