package store

import (
	"context"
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
