package access

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrWrongToken is returned by SignIn when the posted token does not match the stored access token.
var ErrWrongToken = errors.New("wrong access token")

// SessionStore keeps the access token's hash and the sessions, each under the hex SHA-256 of its id.
type SessionStore interface {
	AccessTokenHash(ctx context.Context) (string, error)
	InsertSession(ctx context.Context, sha256Hex string, now time.Time) error
	SessionLastUsedAt(ctx context.Context, sha256Hex string) (time.Time, error)
	TouchSession(ctx context.Context, sha256Hex string, now time.Time) error
	DeleteSession(ctx context.Context, sha256Hex string) error
}

// Guard signs in with the access token and checks sessions, which expire after idle days without use.
type Guard struct {
	store SessionStore
	idle  time.Duration
	now   func() time.Time
}

// NewGuard returns a guard whose sessions last idleDays days unused, reading the time from now.
func NewGuard(store SessionStore, idleDays int, now func() time.Time) *Guard {
	return &Guard{store: store, idle: time.Duration(idleDays) * 24 * time.Hour, now: now}
}

// SignIn compares token with the stored access token and, on a match, creates a session and returns its id. It returns
// ErrWrongToken when the token does not match or no access token is set.
func (g *Guard) SignIn(ctx context.Context, token string) (string, error) {
	stored, err := g.store.AccessTokenHash(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrWrongToken
	}
	if err != nil {
		return "", fmt.Errorf("sign in: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(Hash(token)), []byte(stored)) != 1 {
		return "", ErrWrongToken
	}
	id, err := NewToken()
	if err != nil {
		return "", fmt.Errorf("sign in: %w", err)
	}
	if err := g.store.InsertSession(ctx, Hash(id), g.now()); err != nil {
		return "", fmt.Errorf("sign in: %w", err)
	}
	return id, nil
}

// Check reports whether id names a live session, renewing it when it does and deleting it when it has expired.
func (g *Guard) Check(ctx context.Context, id string) (bool, error) {
	hash := Hash(id)
	lastUsed, err := g.store.SessionLastUsedAt(ctx, hash)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check session: %w", err)
	}
	now := g.now()
	if now.Sub(lastUsed) >= g.idle {
		if err := g.store.DeleteSession(ctx, hash); err != nil {
			return false, fmt.Errorf("check session: %w", err)
		}
		return false, nil
	}
	if err := g.store.TouchSession(ctx, hash, now); err != nil {
		return false, fmt.Errorf("check session: %w", err)
	}
	return true, nil
}

// SignOut ends the session id names; ending an absent or expired session is not an error.
func (g *Guard) SignOut(ctx context.Context, id string) error {
	if err := g.store.DeleteSession(ctx, Hash(id)); err != nil {
		return fmt.Errorf("sign out: %w", err)
	}
	return nil
}
