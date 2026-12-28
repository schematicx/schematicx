package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/connection"
)

func connectionNotFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return connection.ErrStoreNotFound
	}
	return err
}

func parseTimes(texts ...string) ([]time.Time, error) {
	times := make([]time.Time, len(texts))
	for i, text := range texts {
		t, err := time.Parse(time.RFC3339, text)
		if err != nil {
			return nil, fmt.Errorf("parse time %q: %w", text, err)
		}
		times[i] = t
	}
	return times, nil
}

// InsertOAuthClient stores the OAuth client c, registered at at.
func (s *Store) InsertOAuthClient(ctx context.Context, c connection.Client, at time.Time) error {
	uris, err := json.Marshal(c.RedirectURIs)
	if err != nil {
		return fmt.Errorf("insert OAuth client: %w", err)
	}
	err = New(s.writer).InsertOAuthClient(ctx, InsertOAuthClientParams{
		ClientID: c.ID, ClientName: c.Name, RedirectUris: string(uris), CreatedAt: formatTime(at),
	})
	if err != nil {
		return fmt.Errorf("insert OAuth client: %w", err)
	}
	return nil
}

// OAuthClient returns the OAuth client id, or an error wrapping connection.ErrStoreNotFound.
func (s *Store) OAuthClient(ctx context.Context, id string) (connection.Client, error) {
	row, err := New(s.reader).OAuthClient(ctx, id)
	if err != nil {
		return connection.Client{}, fmt.Errorf("read OAuth client: %w", connectionNotFound(err))
	}
	c := connection.Client{ID: row.ClientID, Name: row.ClientName}
	if err := json.Unmarshal([]byte(row.RedirectUris), &c.RedirectURIs); err != nil {
		return connection.Client{}, fmt.Errorf("read OAuth client redirect URIs: %w", err)
	}
	return c, nil
}

// InsertOAuthRequest stores the authorization request r under the hash of its id.
func (s *Store) InsertOAuthRequest(ctx context.Context, idHash string, r connection.Request) error {
	err := New(s.writer).InsertOAuthRequest(ctx, InsertOAuthRequestParams{
		IDHash: idHash, ClientID: r.ClientID, RedirectUri: r.RedirectURI, State: r.State, CodeChallenge: r.CodeChallenge,
		CreatedAt: formatTime(r.CreatedAt), ExpiresAt: formatTime(r.ExpiresAt),
	})
	if err != nil {
		return fmt.Errorf("insert OAuth request: %w", err)
	}
	return nil
}

// OAuthRequest returns the authorization request whose id hashes to idHash, or an error wrapping
// connection.ErrStoreNotFound.
func (s *Store) OAuthRequest(ctx context.Context, idHash string) (connection.Request, error) {
	row, err := New(s.reader).OAuthRequest(ctx, idHash)
	if err != nil {
		return connection.Request{}, fmt.Errorf("read OAuth request: %w", connectionNotFound(err))
	}
	times, err := parseTimes(row.CreatedAt, row.ExpiresAt)
	if err != nil {
		return connection.Request{}, fmt.Errorf("read OAuth request: %w", err)
	}
	return connection.Request{
		ClientID: row.ClientID, ClientName: row.ClientName, RedirectURI: row.RedirectUri, State: row.State,
		CodeChallenge: row.CodeChallenge, CreatedAt: times[0], ExpiresAt: times[1], Answered: row.AnsweredAt.Valid,
	}, nil
}

// ApproveOAuthRequest marks the unanswered request idHash answered at at and stores the connection c with its code, in
// one transaction. A request that is absent or answered answers an error wrapping connection.ErrStoreNotFound.
func (s *Store) ApproveOAuthRequest(ctx context.Context, idHash string, at time.Time, c connection.Connection,
	codeHash string, code connection.Code,
) error {
	tools, err := json.Marshal(c.Tools)
	if err != nil {
		return fmt.Errorf("approve OAuth request: %w", err)
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err == nil {
		err = approveOAuthRequest(ctx, New(tx), idHash, at, c, string(tools), codeHash, code)
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		} else if err = tx.Commit(); err == nil {
			return nil
		}
	}
	return fmt.Errorf("approve OAuth request: %w", err)
}

func approveOAuthRequest(ctx context.Context, q *Queries, idHash string, at time.Time, c connection.Connection,
	tools, codeHash string, code connection.Code,
) error {
	n, err := q.AnswerOAuthRequest(ctx, AnswerOAuthRequestParams{
		AnsweredAt: sql.NullString{String: formatTime(at), Valid: true}, IDHash: idHash,
	})
	if err != nil {
		return err
	}
	if n == 0 {
		return connection.ErrStoreNotFound
	}
	id, err := q.InsertConnection(ctx, InsertConnectionParams{
		Name: c.Name, ClientID: c.ClientID, Tools: tools, CreatedAt: formatTime(c.CreatedAt),
		ExpiresAt: formatTime(c.ExpiresAt),
	})
	if err != nil {
		return err
	}
	return q.InsertOAuthCode(ctx, InsertOAuthCodeParams{
		CodeHash: codeHash, ConnectionID: id, ClientID: code.ClientID, RedirectUri: code.RedirectURI,
		CodeChallenge: code.CodeChallenge, ExpiresAt: formatTime(code.ExpiresAt),
	})
}

// DenyOAuthRequest marks the unanswered request idHash answered at at. A request that is absent or answered answers
// an error wrapping connection.ErrStoreNotFound.
func (s *Store) DenyOAuthRequest(ctx context.Context, idHash string, at time.Time) error {
	n, err := New(s.writer).AnswerOAuthRequest(ctx, AnswerOAuthRequestParams{
		AnsweredAt: sql.NullString{String: formatTime(at), Valid: true}, IDHash: idHash,
	})
	if err == nil && n == 0 {
		err = connection.ErrStoreNotFound
	}
	if err != nil {
		return fmt.Errorf("deny OAuth request: %w", err)
	}
	return nil
}

// RedeemOAuthCode marks the unused code codeHash used at at and returns it. A code that is absent or used answers an
// error wrapping connection.ErrStoreNotFound.
func (s *Store) RedeemOAuthCode(ctx context.Context, codeHash string, at time.Time) (connection.Code, error) {
	var row OAuthCodeRow
	tx, err := s.writer.BeginTx(ctx, nil)
	if err == nil {
		row, err = redeemOAuthCode(ctx, New(tx), codeHash, at)
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		} else {
			err = tx.Commit()
		}
	}
	if err != nil {
		return connection.Code{}, fmt.Errorf("redeem OAuth code: %w", err)
	}
	times, err := parseTimes(row.ExpiresAt, row.ConnectionExpiresAt)
	if err != nil {
		return connection.Code{}, fmt.Errorf("redeem OAuth code: %w", err)
	}
	return connection.Code{
		ConnectionID: row.ConnectionID, ClientID: row.ClientID, RedirectURI: row.RedirectUri,
		CodeChallenge: row.CodeChallenge, ExpiresAt: times[0], ConnectionExpiresAt: times[1],
	}, nil
}

func redeemOAuthCode(ctx context.Context, q *Queries, codeHash string, at time.Time) (OAuthCodeRow, error) {
	n, err := q.UseOAuthCode(ctx, UseOAuthCodeParams{
		UsedAt: sql.NullString{String: formatTime(at), Valid: true}, CodeHash: codeHash,
	})
	if err != nil {
		return OAuthCodeRow{}, err
	}
	if n == 0 {
		return OAuthCodeRow{}, connection.ErrStoreNotFound
	}
	row, err := q.OAuthCode(ctx, codeHash)
	return row, connectionNotFound(err)
}

// InsertConnectionTokens stores tokens.
func (s *Store) InsertConnectionTokens(ctx context.Context, tokens []connection.Token) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err == nil {
		err = insertConnectionTokens(ctx, New(tx), tokens)
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		} else {
			err = tx.Commit()
		}
	}
	if err != nil {
		return fmt.Errorf("insert connection tokens: %w", err)
	}
	return nil
}

func insertConnectionTokens(ctx context.Context, q *Queries, tokens []connection.Token) error {
	for _, t := range tokens {
		err := q.InsertConnectionToken(ctx, InsertConnectionTokenParams{
			TokenHash: t.Hash, Kind: t.Kind, ConnectionID: t.ConnectionID, ExpiresAt: formatTime(t.ExpiresAt),
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// ConnectionToken returns the token whose value hashes to hash, with its connection, or an error wrapping
// connection.ErrStoreNotFound.
func (s *Store) ConnectionToken(ctx context.Context, hash string) (connection.Token, connection.Connection, error) {
	row, err := New(s.reader).ConnectionToken(ctx, hash)
	if err != nil {
		return connection.Token{}, connection.Connection{}, fmt.Errorf("read connection token: %w", connectionNotFound(err))
	}
	times, err := parseTimes(row.ExpiresAt, row.CreatedAt, row.ConnectionExpiresAt)
	if err != nil {
		return connection.Token{}, connection.Connection{}, fmt.Errorf("read connection token: %w", err)
	}
	c := connection.Connection{
		ID: row.ConnectionID, Name: row.Name, ClientID: row.ClientID, CreatedAt: times[1], ExpiresAt: times[2],
	}
	if err := json.Unmarshal([]byte(row.Tools), &c.Tools); err != nil {
		return connection.Token{}, connection.Connection{}, fmt.Errorf("read connection tools: %w", err)
	}
	t := connection.Token{Hash: hash, Kind: row.Kind, ConnectionID: row.ConnectionID, ExpiresAt: times[0]}
	return t, c, nil
}

// RotateConnectionToken removes the token oldHash and stores tokens, in one transaction. An absent oldHash answers an
// error wrapping connection.ErrStoreNotFound.
func (s *Store) RotateConnectionToken(ctx context.Context, oldHash string, tokens []connection.Token) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err == nil {
		err = rotateConnectionToken(ctx, New(tx), oldHash, tokens)
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		} else {
			err = tx.Commit()
		}
	}
	if err != nil {
		return fmt.Errorf("rotate connection token: %w", err)
	}
	return nil
}

func rotateConnectionToken(ctx context.Context, q *Queries, oldHash string, tokens []connection.Token) error {
	n, err := q.DeleteConnectionToken(ctx, oldHash)
	if err != nil {
		return err
	}
	if n == 0 {
		return connection.ErrStoreNotFound
	}
	return insertConnectionTokens(ctx, q, tokens)
}
