package sqlite

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

var migratedTemplate = sync.OnceValues(migratedTemplateFile)

// openMigrated opens a copy, in t.TempDir(), of a database migrated by every embedded migration.
// Each call writes a new file, so tests never share state.
func openMigrated(t *testing.T) *Store {
	t.Helper()
	data, err := migratedTemplate()
	if err != nil {
		t.Fatalf("migrated database template: %v", err)
	}
	path := filepath.Join(t.TempDir(), "schematicx.db")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write database copy: %v", err)
	}
	return reopen(t, path)
}

// reopen opens the database at path with Open, migrating it to the latest version, and closes it when the test ends.
func reopen(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(t.Context(), path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func migratedTemplateFile() (data []byte, err error) {
	dir, err := os.MkdirTemp("", "sqlite-test-")
	if err != nil {
		return nil, fmt.Errorf("make template folder: %w", err)
	}
	defer func() {
		if rmErr := os.RemoveAll(dir); rmErr != nil && err == nil {
			err = fmt.Errorf("remove template folder: %w", rmErr)
		}
	}()
	path := filepath.Join(dir, "schematicx.db")
	s, _, err := open(context.Background(), path, migrationFiles)
	if err != nil {
		return nil, fmt.Errorf("migrate template: %w", err)
	}
	// Closing checkpoints the WAL into the main file, so the file alone holds every migration.
	if err := s.Close(); err != nil {
		return nil, fmt.Errorf("close template: %w", err)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read template: %w", err)
	}
	return data, nil
}
