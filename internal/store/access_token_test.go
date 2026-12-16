package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestAccessTokenHash_FailsWithNoRowsOnAFreshDatabase(t *testing.T) {
	// Given a freshly migrated database
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)

	// When reading the access token hash
	_, err := s.AccessTokenHash(t.Context())

	// Then the error is sql.ErrNoRows
	if !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("err = %v, want sql.ErrNoRows", err)
	}
}

func TestSetAccessTokenHash_SecondSetReplacesTheFirstLeavingOneRow(t *testing.T) {
	// Given a database with an access token hash set
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	if err := s.SetAccessTokenHash(t.Context(), "first", now); err != nil {
		t.Fatalf("first set: %v", err)
	}

	// When setting another hash
	if err := s.SetAccessTokenHash(t.Context(), "second", now.Add(time.Hour)); err != nil {
		t.Fatalf("second set: %v", err)
	}

	// Then the table holds one row with the second hash
	got, err := s.AccessTokenHash(t.Context())
	if err != nil {
		t.Fatalf("read hash: %v", err)
	}
	if got != "second" {
		t.Errorf("hash = %q, want second", got)
	}
	var rows int
	if err := s.reader.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM access_token").Scan(&rows); err != nil {
		t.Fatalf("count: %v", err)
	}
	if rows != 1 {
		t.Errorf("rows = %d, want 1", rows)
	}
}
