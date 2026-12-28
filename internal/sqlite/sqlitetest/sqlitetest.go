// Package sqlitetest gives tests a database file of their own, already migrated, without running the migrations
// again for every test.
package sqlitetest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/schematicx/schematicx/internal/sqlite"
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
