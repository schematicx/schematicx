package engine_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// writableOnCleanup lets t.TempDir remove dir after a test that left read-only folders in it.
func writableOnCleanup(t *testing.T, dir string) {
	t.Helper()
	t.Cleanup(func() { _ = filepath.WalkDir(dir, chmodFoldersWritable) })
}

func chmodFoldersWritable(path string, d fs.DirEntry, _ error) error {
	if d != nil && d.IsDir() {
		_ = os.Chmod(path, 0o700)
	}
	return nil
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("read %s: %v, want it kept", path, err)
		return
	}
	if string(got) != want {
		t.Errorf("%s holds %q, want %q", path, got, want)
	}
}
