package sqlite

import (
	"context"
	"fmt"
	"time"
)

// InsertSession stores a new session under the hex SHA-256 of its id, created and last used at now.
func (s *Store) InsertSession(ctx context.Context, sha256Hex string, now time.Time) error {
	at := now.UTC().Format(time.RFC3339)
	err := New(s.writer).InsertSession(ctx, InsertSessionParams{Sha256: sha256Hex, CreatedAt: at, LastUsedAt: at})
	if err != nil {
		return fmt.Errorf("insert session: %w", err)
	}
	return nil
}

// SessionLastUsedAt returns when the session with the hex SHA-256 sha256Hex was last used, or an error wrapping
// sql.ErrNoRows when there is no such session.
func (s *Store) SessionLastUsedAt(ctx context.Context, sha256Hex string) (time.Time, error) {
	text, err := New(s.reader).SessionLastUsedAt(ctx, sha256Hex)
	if err != nil {
		return time.Time{}, fmt.Errorf("read session: %w", err)
	}
	at, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return time.Time{}, fmt.Errorf("read session last_used_at %q: %w", text, err)
	}
	return at, nil
}

// TouchSession sets the session's last use to now.
func (s *Store) TouchSession(ctx context.Context, sha256Hex string, now time.Time) error {
	err := New(s.writer).TouchSession(ctx, TouchSessionParams{
		LastUsedAt: now.UTC().Format(time.RFC3339),
		Sha256:     sha256Hex,
	})
	if err != nil {
		return fmt.Errorf("touch session: %w", err)
	}
	return nil
}

// DeleteSession removes the session with the hex SHA-256 sha256Hex; removing an absent one is not an error.
func (s *Store) DeleteSession(ctx context.Context, sha256Hex string) error {
	if err := New(s.writer).DeleteSession(ctx, sha256Hex); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// DeleteAllSessions removes every session.
func (s *Store) DeleteAllSessions(ctx context.Context) error {
	if err := New(s.writer).DeleteAllSessions(ctx); err != nil {
		return fmt.Errorf("delete all sessions: %w", err)
	}
	return nil
}
