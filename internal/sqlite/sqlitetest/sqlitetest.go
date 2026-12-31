// Package sqlitetest gives tests a database file of their own, already migrated, without running the migrations
// again for every test.
package sqlitetest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/sqlite"
	"github.com/schematicx/schematicx/internal/sqlite/migrations"
)

var template = sync.OnceValues(migratedFile)

// Path writes a copy of a database migrated by every embedded migration into t.TempDir() and returns its path.
// Each call returns a new file, so tests never share state.
func Path(t testing.TB) string {
	t.Helper()
	data, err := template()
	if err != nil {
		t.Fatalf("migrated database template: %v", err)
	}
	path := filepath.Join(t.TempDir(), "schematicx.db")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write database copy: %v", err)
	}
	return path
}

// Open opens a copy made by Path with sqlite.Open and closes it when the test ends.
func Open(t testing.TB) *sqlite.Store {
	t.Helper()
	s, err := sqlite.Open(t.Context(), Path(t))
	if err != nil {
		t.Fatalf("open database copy: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// WriteOneMigrationBehind creates at path a database migrated by every embedded migration but the last, as an older
// version left it, replacing any database there.
func WriteOneMigrationBehind(t testing.TB, path string) {
	t.Helper()
	names, err := fs.Glob(migrations.Files, "*.sql")
	if err != nil || len(names) < 2 {
		t.Fatalf("list migrations: %v (found %d)", err, len(names))
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(path + suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("remove old database: %v", err)
		}
	}
	db := openRaw(t, path)
	defer func() { _ = db.Close() }()
	// fs.Glob sorts the names, and the numbers are zero-padded, so this is migration order.
	for _, name := range names[:len(names)-1] {
		data, err := fs.ReadFile(migrations.Files, name)
		if err != nil {
			t.Fatalf("read migration %s: %v", name, err)
		}
		if _, err := db.ExecContext(t.Context(), string(data)); err != nil {
			t.Fatalf("apply migration %s: %v", name, err)
		}
		var version int64
		if _, err := fmt.Sscanf(name, "%d_", &version); err != nil {
			t.Fatalf("migration number of %s: %v", name, err)
		}
		record := sqlite.RecordMigrationParams{Version: version, AppliedAt: time.Now().UTC().Format(time.RFC3339)}
		if err := sqlite.New(db).RecordMigration(t.Context(), record); err != nil {
			t.Fatalf("record migration %s: %v", name, err)
		}
	}
}

// LatestMigration returns the highest migration recorded in the database at path.
func LatestMigration(t testing.TB, path string) int64 {
	t.Helper()
	db := openRaw(t, path)
	defer func() { _ = db.Close() }()
	latest, err := sqlite.New(db).LatestMigration(t.Context())
	if err != nil {
		t.Fatalf("latest migration of %s: %v", path, err)
	}
	return latest
}

func openRaw(t testing.TB, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open database %s: %v", path, err)
	}
	db.SetMaxOpenConns(1)
	return db
}

func migratedFile() (data []byte, err error) {
	dir, err := os.MkdirTemp("", "sqlitetest-")
	if err != nil {
		return nil, fmt.Errorf("make template folder: %w", err)
	}
	defer func() {
		if rmErr := os.RemoveAll(dir); rmErr != nil && err == nil {
			err = fmt.Errorf("remove template folder: %w", rmErr)
		}
	}()
	path := filepath.Join(dir, "schematicx.db")
	s, err := sqlite.Open(context.Background(), path)
	if err != nil {
		return nil, fmt.Errorf("migrate template: %w", err)
	}
	// Closing checkpoints the WAL into the main file, so the file alone holds every migration.
	if err := s.Close(); err != nil {
		return nil, fmt.Errorf("close template: %w", err)
	}
	data, err = os.ReadFile(path) //nolint:gosec // the file sits in the temp folder made above
	if err != nil {
		return nil, fmt.Errorf("read template: %w", err)
	}
	return data, nil
}
