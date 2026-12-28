package sqlite

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestSessionLastUsedAt_FailsWithNoRowsForAnUnknownHash(t *testing.T) {
	// Given a freshly migrated database
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)

	// When reading a session that was never inserted
	_, err := s.SessionLastUsedAt(t.Context(), "unknown")

	// Then the error is sql.ErrNoRows
	if !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("err = %v, want sql.ErrNoRows", err)
	}
}

func TestInsertSession_IsLastUsedAtItsCreation(t *testing.T) {
	// Given a freshly migrated database
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	// When inserting a session
	if err := s.InsertSession(t.Context(), "hash", now); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// Then its last use is the insert time
	got, err := s.SessionLastUsedAt(t.Context(), "hash")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !got.Equal(now) {
		t.Errorf("last used = %v, want %v", got, now)
	}
}

func TestTouchSession_MovesTheLastUse(t *testing.T) {
	// Given a stored session
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	created := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	if err := s.InsertSession(t.Context(), "hash", created); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// When touching it a day later
	later := created.Add(24 * time.Hour)
	if err := s.TouchSession(t.Context(), "hash", later); err != nil {
		t.Fatalf("touch: %v", err)
	}

	// Then its last use is the later time
	got, err := s.SessionLastUsedAt(t.Context(), "hash")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !got.Equal(later) {
		t.Errorf("last used = %v, want %v", got, later)
	}
}

func TestDeleteSession_RemovesOnlyThatSession(t *testing.T) {
	// Given two stored sessions
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	for _, h := range []string{"gone", "kept"} {
		if err := s.InsertSession(t.Context(), h, now); err != nil {
			t.Fatalf("insert %s: %v", h, err)
		}
	}

	// When deleting one
	if err := s.DeleteSession(t.Context(), "gone"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	// Then it is gone and the other remains
	if _, err := s.SessionLastUsedAt(t.Context(), "gone"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("deleted session: err = %v, want sql.ErrNoRows", err)
	}
	if _, err := s.SessionLastUsedAt(t.Context(), "kept"); err != nil {
		t.Errorf("kept session: %v", err)
	}
}

func TestDeleteAllSessions_EmptiesTheTable(t *testing.T) {
	// Given two stored sessions
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	for _, h := range []string{"a", "b"} {
		if err := s.InsertSession(t.Context(), h, now); err != nil {
			t.Fatalf("insert %s: %v", h, err)
		}
	}

	// When deleting all sessions
	if err := s.DeleteAllSessions(t.Context()); err != nil {
		t.Fatalf("delete all: %v", err)
	}

	// Then no session remains
	var rows int
	if err := s.reader.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM sessions").Scan(&rows); err != nil {
		t.Fatalf("count: %v", err)
	}
	if rows != 0 {
		t.Errorf("rows = %d, want 0", rows)
	}
}
