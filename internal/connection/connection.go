// Package connection signs MCP clients such as Claude Code in to the factory with OAuth 2.1: it registers public
// clients, holds their authorization requests until the owner answers them, trades codes (PKCE S256 only) for tokens
// and checks the bearer tokens of connections, each granted a set of tools until its expiry.
package connection

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/schematicx/schematicx/internal/access"
)

// Lifetimes and bounds of what a connection is made of.
const (
	RequestLifetime = 10 * time.Minute
	CodeLifetime    = 10 * time.Minute
	AccessLifetime  = time.Hour
	DefaultDays     = 30
	MaxDays         = 365
	maxNameRunes    = 100
)

// Token kinds.
const (
	KindAccess  = "access"
	KindRefresh = "refresh"
)

var (
	// ErrNotFound is returned for an unknown authorization request.
	ErrNotFound = errors.New("no such authorization request")
	// ErrGone is returned for an authorization request that was answered already or has expired.
	ErrGone = errors.New("the authorization request was answered or has expired")
	// ErrInvalidRedirectURI is returned for a redirect URI that is not an http loopback URL.
	ErrInvalidRedirectURI = errors.New("redirect URIs must be http://localhost, http://127.0.0.1 or http://[::1] URLs")
	// ErrInvalidGrant is returned for a code or refresh token that is unknown, used, expired or does not match.
	ErrInvalidGrant = errors.New("invalid grant")
	// ErrInvalidToken is returned for a bearer token that is unknown, not an access token or expired.
	ErrInvalidToken = errors.New("invalid token")
)

// ErrStoreNotFound is what a Store wraps when a row it is asked for is absent or no longer in the asked state.
var ErrStoreNotFound = errors.New("not found")

// Client is a registered OAuth client.
type Client struct {
	ID           string
	Name         string
	RedirectURIs []string
}

// Request is an authorization request waiting for the owner's answer.
type Request struct {
	ClientID      string
	ClientName    string
	RedirectURI   string
	State         string
	CodeChallenge string
	CreatedAt     time.Time
	ExpiresAt     time.Time
	Answered      bool
}

// Connection is a client the owner allowed in, with the tools it may call until ExpiresAt.
type Connection struct {
	ID        int64
	Name      string
	ClientID  string
	Tools     []string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// Code is an authorization code as stored, bound to its connection, client, redirect URI and PKCE challenge.
type Code struct {
	ConnectionID  int64
	ClientID      string
	RedirectURI   string
	CodeChallenge string
	ExpiresAt     time.Time
	// ConnectionExpiresAt is when the code's connection expires.
	ConnectionExpiresAt time.Time
}

// Token is a stored access or refresh token, by the hash of its value.
type Token struct {
	Hash         string
	Kind         string
	ConnectionID int64
	ExpiresAt    time.Time
}

// Store keeps clients, requests, codes, connections and tokens; requests, codes and tokens only by their hash. A
// lookup of an absent row answers an error wrapping ErrStoreNotFound.
type Store interface {
	InsertOAuthClient(ctx context.Context, c Client, at time.Time) error
	OAuthClient(ctx context.Context, id string) (Client, error)
	InsertOAuthRequest(ctx context.Context, idHash string, r Request) error
	OAuthRequest(ctx context.Context, idHash string) (Request, error)
	// ApproveOAuthRequest marks the unanswered request answered, stores c and the code; ErrStoreNotFound when the
	// request is absent or answered.
	ApproveOAuthRequest(ctx context.Context, idHash string, at time.Time, c Connection, codeHash string, code Code) error
	// DenyOAuthRequest marks the unanswered request answered; ErrStoreNotFound when it is absent or answered.
	DenyOAuthRequest(ctx context.Context, idHash string, at time.Time) error
	// RedeemOAuthCode marks the unused code used and returns it; ErrStoreNotFound when it is absent or used.
	RedeemOAuthCode(ctx context.Context, codeHash string, at time.Time) (Code, error)
	InsertConnectionTokens(ctx context.Context, tokens []Token) error
	// ConnectionToken returns the token with hash and its connection.
	ConnectionToken(ctx context.Context, hash string) (Token, Connection, error)
	// RotateConnectionToken removes the token oldHash and stores tokens; ErrStoreNotFound when oldHash is gone.
	RotateConnectionToken(ctx context.Context, oldHash string, tokens []Token) error
}

// Service applies the rules of OAuth clients and connections.
type Service struct {
	store     Store
	now       func() time.Time
	grantable func(tool string) bool
}

// New returns a service on store, reading the time from now, that grants only the tools grantable accepts.
func New(store Store, now func() time.Time, grantable func(tool string) bool) *Service {
	return &Service{store: store, now: now, grantable: grantable}
}

// ValidRedirectURI reports whether uri is an http URL on a loopback host (localhost, 127.0.0.1 or [::1]), any port
// and path, without user info or fragment.
func ValidRedirectURI(uri string) bool {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	switch u.Hostname() {
	case "localhost", "127.0.0.1":
		return true
	case "::1":
		return strings.HasPrefix(u.Host, "[::1]")
	}
	return false
}

// registered reports whether uri is one of the registered redirect URIs, where a loopback URI matches on any port
// (RFC 8252 §7.3: native clients pick a free port at sign-in). Scheme, host, path and query must still be equal.
// localhost gets the same port freedom as the IP literals because Register accepts it and such clients pick ports too.
func registered(redirectURIs []string, uri string) bool {
	if !ValidRedirectURI(uri) {
		return false
	}
	if slices.Contains(redirectURIs, uri) {
		return true
	}
	sent, err := url.Parse(uri)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(redirectURIs, func(r string) bool {
		u, err := url.Parse(r)
		return err == nil && ValidRedirectURI(r) && u.Scheme == sent.Scheme && u.Hostname() == sent.Hostname() &&
			u.EscapedPath() == sent.EscapedPath() && u.RawQuery == sent.RawQuery && u.ForceQuery == sent.ForceQuery
	})
}

// Register stores a new public client named name with redirectURIs, which must be at least one, each loopback.
func (s *Service) Register(ctx context.Context, name string, redirectURIs []string) (Client, error) {
	if len(redirectURIs) == 0 {
		return Client{}, ErrInvalidRedirectURI
	}
	for _, uri := range redirectURIs {
		if !ValidRedirectURI(uri) {
			return Client{}, fmt.Errorf("%w: %q", ErrInvalidRedirectURI, uri)
		}
	}
	id, err := access.NewToken()
	if err != nil {
		return Client{}, err
	}
	c := Client{ID: id, Name: strings.TrimSpace(name), RedirectURIs: slices.Clone(redirectURIs)}
	if err := s.store.InsertOAuthClient(ctx, c, s.now()); err != nil {
		return Client{}, fmt.Errorf("register client: %w", err)
	}
	return c, nil
}

// AuthorizeParams are the query parameters of an authorization request.
type AuthorizeParams struct {
	ClientID            string
	RedirectURI         string
	ResponseType        string
	CodeChallenge       string
	CodeChallengeMethod string
	State               string
}

// AuthorizeError refuses an authorization request with an RFC 6749 error code. RedirectURI is where the error may be
// sent, "" when the client or the redirect URI cannot be trusted and the error goes to the browser instead.
type AuthorizeError struct {
	Code        string
	Description string
	RedirectURI string
	State       string
}

func (e *AuthorizeError) Error() string { return e.Code + ": " + e.Description }

var challengePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// Authorize checks an authorization request and stores it pending the owner's answer, returning its id. A refused
// request answers an *AuthorizeError.
func (s *Service) Authorize(ctx context.Context, p AuthorizeParams) (string, error) {
	client, err := s.store.OAuthClient(ctx, p.ClientID)
	if errors.Is(err, ErrStoreNotFound) {
		return "", &AuthorizeError{Code: "invalid_request", Description: "unknown client_id"}
	}
	if err != nil {
		return "", fmt.Errorf("authorize: %w", err)
	}
	if !registered(client.RedirectURIs, p.RedirectURI) {
		return "", &AuthorizeError{Code: "invalid_request", Description: "redirect_uri is not registered for the client"}
	}
	refuse := func(code, description string) error {
		return &AuthorizeError{Code: code, Description: description, RedirectURI: p.RedirectURI, State: p.State}
	}
	switch {
	case p.ResponseType != "code":
		return "", refuse("unsupported_response_type", "response_type must be code")
	case p.CodeChallengeMethod != "S256":
		return "", refuse("invalid_request", "code_challenge_method must be S256")
	case !challengePattern.MatchString(p.CodeChallenge):
		return "", refuse("invalid_request", "code_challenge must be the base64url SHA-256 of the verifier")
	case p.State == "":
		return "", refuse("invalid_request", "state is required")
	}
	id, err := access.NewToken()
	if err != nil {
		return "", err
	}
	now := s.now()
	err = s.store.InsertOAuthRequest(ctx, access.Hash(id), Request{
		ClientID: client.ID, ClientName: client.Name, RedirectURI: p.RedirectURI, State: p.State,
		CodeChallenge: p.CodeChallenge, CreatedAt: now, ExpiresAt: now.Add(RequestLifetime),
	})
	if err != nil {
		return "", fmt.Errorf("authorize: %w", err)
	}
	return id, nil
}

// PendingRequest is an authorization request as the owner sees it before answering.
type PendingRequest struct {
	ClientName  string
	RedirectURI string
	// Valid is false once the request was answered or has expired.
	Valid bool
}

// Request returns the authorization request id, or ErrNotFound.
func (s *Service) Request(ctx context.Context, id string) (PendingRequest, error) {
	r, err := s.request(ctx, id)
	if err != nil {
		return PendingRequest{}, err
	}
	return PendingRequest{ClientName: r.ClientName, RedirectURI: r.RedirectURI, Valid: s.open(r)}, nil
}

func (s *Service) request(ctx context.Context, id string) (Request, error) {
	r, err := s.store.OAuthRequest(ctx, access.Hash(id))
	if errors.Is(err, ErrStoreNotFound) {
		return Request{}, ErrNotFound
	}
	if err != nil {
		return Request{}, fmt.Errorf("read authorization request: %w", err)
	}
	return r, nil
}

func (s *Service) open(r Request) bool {
	return !r.Answered && s.now().Before(r.ExpiresAt)
}

// Answer is where the owner's browser goes after answering: the client's redirect URI with either Code or Error, and
// the request's State.
type Answer struct {
	RedirectURI string
	Code        string
	Error       string
	State       string
}

// Approval is what the owner allows: the connection's name, its tools and how many days it lasts (0 for DefaultDays).
type Approval struct {
	Name  string
	Tools []string
	Days  int
}

// ApprovalError is an approval that breaks a rule.
type ApprovalError struct{ Reason string }

func (e *ApprovalError) Error() string { return e.Reason }

// Approve allows the request id as a connection made of a and returns the answer with a new code. An unknown request
// answers ErrNotFound, an answered or expired one ErrGone, an approval that breaks a rule an *ApprovalError.
func (s *Service) Approve(ctx context.Context, id string, a Approval) (Answer, error) {
	r, err := s.request(ctx, id)
	if err != nil {
		return Answer{}, err
	}
	if !s.open(r) {
		return Answer{}, ErrGone
	}
	days := a.Days
	if days == 0 {
		days = DefaultDays
	}
	if days < 1 || days > MaxDays {
		return Answer{}, &ApprovalError{Reason: fmt.Sprintf("days must be 1 to %d", MaxDays)}
	}
	name := strings.TrimSpace(a.Name)
	if name == "" {
		name = r.ClientName
	}
	if name == "" || utf8.RuneCountInString(name) > maxNameRunes {
		return Answer{}, &ApprovalError{Reason: fmt.Sprintf("name must hold 1 to %d characters", maxNameRunes)}
	}
	if len(a.Tools) == 0 {
		return Answer{}, &ApprovalError{Reason: "allow at least one tool"}
	}
	tools := slices.Compact(slices.Sorted(slices.Values(a.Tools)))
	for _, t := range tools {
		if !s.grantable(t) {
			return Answer{}, &ApprovalError{Reason: fmt.Sprintf("the tool %q cannot be granted", t)}
		}
	}
	code, err := access.NewToken()
	if err != nil {
		return Answer{}, err
	}
	now := s.now()
	c := Connection{
		Name: name, ClientID: r.ClientID, Tools: tools, CreatedAt: now, ExpiresAt: now.AddDate(0, 0, days),
	}
	stored := Code{
		ClientID: r.ClientID, RedirectURI: r.RedirectURI, CodeChallenge: r.CodeChallenge,
		ExpiresAt: now.Add(CodeLifetime),
	}
	err = s.store.ApproveOAuthRequest(ctx, access.Hash(id), now, c, access.Hash(code), stored)
	if errors.Is(err, ErrStoreNotFound) {
		return Answer{}, ErrGone
	}
	if err != nil {
		return Answer{}, fmt.Errorf("approve authorization request: %w", err)
	}
	return Answer{RedirectURI: r.RedirectURI, Code: code, State: r.State}, nil
}

// Deny refuses the request id and returns the answer with access_denied; errors as Approve.
func (s *Service) Deny(ctx context.Context, id string) (Answer, error) {
	r, err := s.request(ctx, id)
	if err != nil {
		return Answer{}, err
	}
	if !s.open(r) {
		return Answer{}, ErrGone
	}
	err = s.store.DenyOAuthRequest(ctx, access.Hash(id), s.now())
	if errors.Is(err, ErrStoreNotFound) {
		return Answer{}, ErrGone
	}
	if err != nil {
		return Answer{}, fmt.Errorf("deny authorization request: %w", err)
	}
	return Answer{RedirectURI: r.RedirectURI, Error: "access_denied", State: r.State}, nil
}

// Tokens is a new access token, valid for ExpiresIn, and the refresh token that replaces it.
type Tokens struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    time.Duration
}

var verifierPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)

// Exchange trades code for tokens. The code must be unused, unexpired and issued to clientID for redirectURI, and
// verifier must hash (S256) to its challenge; otherwise ErrInvalidGrant. A code works once, even when refused.
func (s *Service) Exchange(ctx context.Context, clientID, code, redirectURI, verifier string) (Tokens, error) {
	now := s.now()
	c, err := s.store.RedeemOAuthCode(ctx, access.Hash(code), now)
	if errors.Is(err, ErrStoreNotFound) {
		return Tokens{}, ErrInvalidGrant
	}
	if err != nil {
		return Tokens{}, fmt.Errorf("exchange code: %w", err)
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if !now.Before(c.ExpiresAt) || c.ClientID != clientID || c.RedirectURI != redirectURI ||
		!verifierPattern.MatchString(verifier) || subtle.ConstantTimeCompare([]byte(challenge), []byte(c.CodeChallenge)) != 1 {
		return Tokens{}, ErrInvalidGrant
	}
	tokens, stored, err := issue(c.ConnectionID, now, c.ConnectionExpiresAt)
	if err != nil {
		return Tokens{}, err
	}
	if err := s.store.InsertConnectionTokens(ctx, stored); err != nil {
		return Tokens{}, fmt.Errorf("exchange code: %w", err)
	}
	return tokens, nil
}

// Refresh trades refreshToken, issued to clientID, for new tokens; the old refresh token stops working. A refresh token
// that is unknown, used, expired or issued to another client answers ErrInvalidGrant.
func (s *Service) Refresh(ctx context.Context, clientID, refreshToken string) (Tokens, error) {
	now := s.now()
	hash := access.Hash(refreshToken)
	t, conn, err := s.store.ConnectionToken(ctx, hash)
	if errors.Is(err, ErrStoreNotFound) {
		return Tokens{}, ErrInvalidGrant
	}
	if err != nil {
		return Tokens{}, fmt.Errorf("refresh: %w", err)
	}
	if t.Kind != KindRefresh || !now.Before(t.ExpiresAt) || !now.Before(conn.ExpiresAt) || conn.ClientID != clientID {
		return Tokens{}, ErrInvalidGrant
	}
	tokens, stored, err := issue(conn.ID, now, conn.ExpiresAt)
	if err != nil {
		return Tokens{}, err
	}
	err = s.store.RotateConnectionToken(ctx, hash, stored)
	if errors.Is(err, ErrStoreNotFound) {
		return Tokens{}, ErrInvalidGrant
	}
	if err != nil {
		return Tokens{}, fmt.Errorf("refresh: %w", err)
	}
	return tokens, nil
}

// issue makes an access token for an hour, at most until the connection expires, and a refresh token until it does.
func issue(connectionID int64, now, connectionExpires time.Time) (Tokens, []Token, error) {
	accessToken, err := access.NewToken()
	if err != nil {
		return Tokens{}, nil, err
	}
	refreshToken, err := access.NewToken()
	if err != nil {
		return Tokens{}, nil, err
	}
	accessExpires := now.Add(AccessLifetime)
	if connectionExpires.Before(accessExpires) {
		accessExpires = connectionExpires
	}
	tokens := Tokens{AccessToken: accessToken, RefreshToken: refreshToken, ExpiresIn: accessExpires.Sub(now)}
	stored := []Token{
		{Hash: access.Hash(accessToken), Kind: KindAccess, ConnectionID: connectionID, ExpiresAt: accessExpires},
		{Hash: access.Hash(refreshToken), Kind: KindRefresh, ConnectionID: connectionID, ExpiresAt: connectionExpires},
	}
	return tokens, stored, nil
}

// Check returns the connection whose access token is bearer, or ErrInvalidToken when the token is unknown, a refresh
// token, or it or its connection has expired.
func (s *Service) Check(ctx context.Context, bearer string) (Connection, error) {
	if bearer == "" {
		return Connection{}, ErrInvalidToken
	}
	t, conn, err := s.store.ConnectionToken(ctx, access.Hash(bearer))
	if errors.Is(err, ErrStoreNotFound) {
		return Connection{}, ErrInvalidToken
	}
	if err != nil {
		return Connection{}, fmt.Errorf("check token: %w", err)
	}
	now := s.now()
	if t.Kind != KindAccess || !now.Before(t.ExpiresAt) || !now.Before(conn.ExpiresAt) {
		return Connection{}, ErrInvalidToken
	}
	return conn, nil
}
