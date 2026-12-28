package access_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/access"
	"github.com/schematicx/schematicx/internal/sqlite"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func openStore(t *testing.T) *sqlite.Store {
	t.Helper()
	s, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "schematicx.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestSignIn_RefusesWhenNoAccessTokenIsSet(t *testing.T) {
	// Given a store with no access token
	guard := access.NewGuard(openStore(t), 90, time.Now)

	// When signing in with any token
	_, err := guard.SignIn(t.Context(), "anything")

	// Then it is refused as a wrong token
	if !errors.Is(err, access.ErrWrongToken) {
		t.Errorf("err = %v, want ErrWrongToken", err)
	}
}

func TestCheck_DeletesAnExpiredSessionWhenItIsSeen(t *testing.T) {
	// Given a session signed in 90 days ago, with 90 idle days allowed
	s := openStore(t)
	c := &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	if err := s.SetAccessTokenHash(t.Context(), access.Hash("token"), c.t); err != nil {
		t.Fatalf("set token: %v", err)
	}
	guard := access.NewGuard(s, 90, c.now)
	id, err := guard.SignIn(t.Context(), "token")
	if err != nil {
		t.Fatalf("sign in: %v", err)
	}
	c.t = c.t.Add(90 * 24 * time.Hour)

	// When checking it
	ok, err := guard.Check(t.Context(), id)
	if err != nil {
		t.Fatalf("check: %v", err)
	}

	// Then it is refused and no longer stored
	if ok {
		t.Error("Check = true, want false")
	}
	if _, err := s.SessionLastUsedAt(t.Context(), access.Hash(id)); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("stored session after expiry: err = %v, want sql.ErrNoRows", err)
	}
}
