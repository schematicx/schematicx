package sqlite

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// SetAccessTokenHash stores the hex SHA-256 of the access token, replacing any earlier one.
func (s *Store) SetAccessTokenHash(ctx context.Context, sha256Hex string, now time.Time) error {
	err := New(s.writer).SetAccessToken(ctx, SetAccessTokenParams{
		Sha256:    sha256Hex,
		CreatedAt: now.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return fmt.Errorf("set access token hash: %w", err)
	}
	return nil
}

// AccessTokenHash returns the stored hex SHA-256 of the access token, or an error wrapping sql.ErrNoRows when none is
// set.
func (s *Store) AccessTokenHash(ctx context.Context) (string, error) {
	hash, err := New(s.reader).AccessTokenHash(ctx)
	if err != nil {
		return "", fmt.Errorf("read access token hash: %w", err)
	}
	return hash, nil
}

// ReplaceAccessToken stores the hex SHA-256 of a new access token and removes every session in one transaction, so no
// session opened with the old token outlives it.
func (s *Store) ReplaceAccessToken(ctx context.Context, sha256Hex string, now time.Time) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("replace access token: %w", err)
	}
	q := New(tx)
	err = q.SetAccessToken(ctx, SetAccessTokenParams{Sha256: sha256Hex, CreatedAt: now.UTC().Format(time.RFC3339)})
	if err != nil {
		return errors.Join(fmt.Errorf("replace access token: set hash: %w", err), tx.Rollback())
	}
	if err := q.DeleteAllSessions(ctx); err != nil {
		return errors.Join(fmt.Errorf("replace access token: delete sessions: %w", err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("replace access token: commit: %w", err)
	}
	return nil
}
