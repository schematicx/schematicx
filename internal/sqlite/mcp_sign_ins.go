package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// AddMCPSignIn stores a pending sign-in to MCP server server, by the hex SHA-256 of its state, that runs out at expires.
func (s *Store) AddMCPSignIn(ctx context.Context, stateHash, server string, expires time.Time) error {
	err := New(s.writer).AddMCPSignIn(ctx, AddMCPSignInParams{
		StateSha256: stateHash, Server: server, ExpiresAt: expires.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return fmt.Errorf("add mcp sign-in for %s: %w", server, err)
	}
	return nil
}

// ReceiveMCPSignInCode keeps code for the sign-in of stateHash when it has not run out at now and has no code yet, and
// reports whether it did.
func (s *Store) ReceiveMCPSignInCode(ctx context.Context, stateHash, code string, now time.Time) (bool, error) {
	n, err := New(s.writer).ReceiveMCPSignInCode(ctx, ReceiveMCPSignInCodeParams{
		Code: sql.NullString{String: code, Valid: true}, StateSha256: stateHash,
		ExpiresAt: now.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return false, fmt.Errorf("receive mcp sign-in code: %w", err)
	}
	return n == 1, nil
}

// ReceiveMCPSignInRefusal keeps refusal, the OAuth error code the browser brought back in place of a code, for the
// sign-in of stateHash when it has not run out at now and has no answer yet, and reports whether it did.
func (s *Store) ReceiveMCPSignInRefusal(ctx context.Context, stateHash, refusal string, now time.Time) (bool, error) {
	n, err := New(s.writer).ReceiveMCPSignInRefusal(ctx, ReceiveMCPSignInRefusalParams{
		Refusal: sql.NullString{String: refusal, Valid: true}, StateSha256: stateHash,
		ExpiresAt: now.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return false, fmt.Errorf("receive mcp sign-in refusal: %w", err)
	}
	return n == 1, nil
}

// MCPSignInAnswer is what the browser brought back for a sign-in: its code, or the error code of its refusal.
type MCPSignInAnswer struct {
	Code    string
	Refusal string
}

// TakeMCPSignInAnswer removes the sign-in of stateHash once its code or refusal has arrived and gives it, so an answer
// is taken once; false when none has arrived for it.
func (s *Store) TakeMCPSignInAnswer(ctx context.Context, stateHash string) (MCPSignInAnswer, bool, error) {
	row, err := New(s.writer).TakeMCPSignInAnswer(ctx, stateHash)
	if errors.Is(err, sql.ErrNoRows) {
		return MCPSignInAnswer{}, false, nil
	}
	if err != nil {
		return MCPSignInAnswer{}, false, fmt.Errorf("take mcp sign-in answer: %w", err)
	}
	return MCPSignInAnswer{Code: row.Code.String, Refusal: row.Refusal.String}, true, nil
}

// DeleteMCPSignIn removes the sign-in of stateHash, so no code arriving later is kept for it.
func (s *Store) DeleteMCPSignIn(ctx context.Context, stateHash string) error {
	if err := New(s.writer).DeleteMCPSignIn(ctx, stateHash); err != nil {
		return fmt.Errorf("delete mcp sign-in: %w", err)
	}
	return nil
}
