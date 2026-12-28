package runner_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/schematicx/schematicx/internal/runner"
)

// newTmpHome makes a home with an empty tmp folder and gives the home.
func newTmpHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, "tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	return home
}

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

func assertGone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat %s: %v, want it gone", path, err)
	}
}

func TestRemoveTmpDir_RemovesReadOnlyFilesInsideReadOnlyFolders(t *testing.T) {
	// Given a run folder holding a tree like Go's module cache: files 0444 inside folders 0555
	home := newTmpHome(t)
	writableOnCleanup(t, home)
	dir := filepath.Join(home, "tmp", "7")
	leaf := filepath.Join(dir, "gomodcache", "example.com", "mod@v1.0.0")
	mustWrite(t, filepath.Join(leaf, "go.mod"), "module example.com/mod\n")
	if err := os.Chmod(filepath.Join(leaf, "go.mod"), 0o444); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{leaf, filepath.Dir(leaf), filepath.Join(dir, "gomodcache")} {
		if err := os.Chmod(folder, 0o555); err != nil {
			t.Fatal(err)
		}
	}

	// When the run folder is removed
	err := runner.RemoveTmpDir(home, dir)
	// Then it is gone
	if err != nil {
		t.Fatalf("RemoveTmpDir: %v", err)
	}
	assertGone(t, dir)
}

func TestRemoveTmpDir_RemovesLinksInsideTheFolderAndLeavesTheirTargets(t *testing.T) {
	// Given a run folder, made read-only, holding links to a file and to a folder outside home
	home := newTmpHome(t)
	writableOnCleanup(t, home)
	outside := t.TempDir()
	targetFile := filepath.Join(outside, "file")
	mustWrite(t, targetFile, "file")
	targetDir := filepath.Join(outside, "folder")
	mustWrite(t, filepath.Join(targetDir, "inner"), "inner")
	if err := os.Chmod(targetDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(targetDir, 0o700) })
	dir := filepath.Join(home, "tmp", "7")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(targetFile, filepath.Join(dir, "to-file")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(targetDir, filepath.Join(dir, "to-folder")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}

	// When the run folder is removed
	err := runner.RemoveTmpDir(home, dir)
	// Then the folder and its links are gone, and the targets, their contents and their modes are unchanged
	if err != nil {
		t.Fatalf("RemoveTmpDir: %v", err)
	}
	assertGone(t, dir)
	assertContent(t, targetFile, "file")
	assertContent(t, filepath.Join(targetDir, "inner"), "inner")
	if info, err := os.Stat(targetDir); err != nil || info.Mode().Perm() != 0o555 {
		t.Errorf("stat %s: %v, %v, want mode 555 kept", targetDir, info, err)
	}
}

func TestRemoveTmpDir_RemovesARunFolderThatIsALinkAsTheLinkOnly(t *testing.T) {
	// Given a run folder that is a link to a folder outside home
	home := newTmpHome(t)
	outside := t.TempDir()
	mustWrite(t, filepath.Join(outside, "inner"), "inner")
	dir := filepath.Join(home, "tmp", "7")
	if err := os.Symlink(outside, dir); err != nil {
		t.Fatal(err)
	}

	// When the run folder is removed
	err := runner.RemoveTmpDir(home, dir)
	// Then the link is gone and its target and contents stay
	if err != nil {
		t.Fatalf("RemoveTmpDir: %v", err)
	}
	if _, err := os.Lstat(dir); err == nil {
		t.Errorf("%s still there, want the link removed", dir)
	}
	assertContent(t, filepath.Join(outside, "inner"), "inner")
}

func TestRemoveTmpDir_RefusesAPathThatIsNotDirectlyUnderTheTmpFolder(t *testing.T) {
	tests := []struct {
		name string
		path func(home string) string
	}{
		{name: "TheTmpFolder", path: func(home string) string { return filepath.Join(home, "tmp") }},
		{name: "Home", path: func(home string) string { return home }},
		{name: "ANestedFolder", path: func(home string) string { return filepath.Join(home, "tmp", "7", "go") }},
		{name: "AFolderBesideTmp", path: func(home string) string { return filepath.Join(home, "worktrees") }},
		{name: "UpFromTmp", path: func(home string) string { return filepath.Join(home, "tmp") + "/../worktrees" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a home holding a run folder and a worktrees folder, each with a file
			home := newTmpHome(t)
			runFile := filepath.Join(home, "tmp", "7", "go", "file")
			mustWrite(t, runFile, "run")
			worktreeFile := filepath.Join(home, "worktrees", "file")
			mustWrite(t, worktreeFile, "worktree")
			path := tt.path(home)

			// When the path is removed
			err := runner.RemoveTmpDir(home, path)

			// Then it is refused and both files stay
			if err == nil {
				t.Errorf("RemoveTmpDir(%s) = nil, want an error", path)
			}
			assertContent(t, runFile, "run")
			assertContent(t, worktreeFile, "worktree")
		})
	}
}
