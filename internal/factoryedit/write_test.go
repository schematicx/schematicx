package factoryedit_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factoryedit"
)

// faultyRoot is a real folder whose Link or Rename can be made to fail, as on filesystems or faults the test can't make.
type faultyRoot struct {
	*os.Root
	link   func(oldname, newname string) error
	rename func(oldpath, newpath string) error
}

func (r faultyRoot) Link(oldname, newname string) error {
	if r.link != nil {
		if err := r.link(oldname, newname); err != nil {
			return err
		}
	}
	return r.Root.Link(oldname, newname)
}

func (r faultyRoot) Rename(oldpath, newpath string) error {
	if r.rename != nil {
		if err := r.rename(oldpath, newpath); err != nil {
			return err
		}
	}
	return r.Root.Rename(oldpath, newpath)
}

var (
	errNoLinks = errors.New("hard links not supported")
	errFault   = errors.New("fault")
)

func refuseLinks(string, string) error { return errNoLinks }

func folderWith(t *testing.T, files map[string]string) (string, *os.Root) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "s"), 0o750); err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, "s", name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return dir, root
}

// changes is an edit writing each path, given in pairs of path and text.
func changes(pathsAndTexts ...string) factoryedit.Edit {
	var edit factoryedit.Edit
	for i := 0; i+1 < len(pathsAndTexts); i += 2 {
		edit.Changes = append(edit.Changes, factoryedit.FileChange{Path: pathsAndTexts[i], Content: pathsAndTexts[i+1]})
	}
	return edit
}

func filesIn(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(dir, "s", entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = string(data)
	}
	return files
}

func TestWriteAll_ReplacesAnExistingFileWhereTheFolderRefusesHardLinks(t *testing.T) {
	// Given a folder s with a.md that refuses hard links
	dir, root := folderWith(t, map[string]string{"a.md": "old"})

	// When writing a change of a.md
	err := factoryedit.WriteAll(faultyRoot{Root: root, link: refuseLinks}, changes("s/a.md", "new"))

	// Then a.md holds the new text and no other file is left
	if diff := cmp.Diff(map[string]string{"a.md": "new"}, filesIn(t, dir)); err != nil || diff != "" {
		t.Errorf("write = %v, files (-want +got):\n%s", err, diff)
	}
}

func TestWriteAll_PutsBackAFileWhereTheFolderRefusesHardLinksWhenALaterWriteFails(t *testing.T) {
	// Given a folder s with a.md that refuses hard links, where b.md cannot be written
	dir, root := folderWith(t, map[string]string{"a.md": "old"})
	failB := func(_, newpath string) error {
		if newpath == filepath.Join("s", "b.md") {
			return errFault
		}
		return nil
	}

	// When writing changes of a.md and b.md
	err := factoryedit.WriteAll(faultyRoot{Root: root, link: refuseLinks, rename: failB}, changes("s/a.md", "new", "s/b.md", "b"))

	// Then the write fails and a.md holds its old text, with no other file left
	if err == nil {
		t.Fatal("write = nil, want an error")
	}
	if diff := cmp.Diff(map[string]string{"a.md": "old"}, filesIn(t, dir)); diff != "" {
		t.Errorf("files (-want +got):\n%s", diff)
	}
}

func TestWriteAll_NamesAFileItCannotPutBackAndItsBackup(t *testing.T) {
	// Given a folder s with a.md, where b.md cannot be written and a.md cannot be renamed back from its backup
	dir, root := folderWith(t, map[string]string{"a.md": "old"})
	fail := func(oldpath, newpath string) error {
		if newpath == filepath.Join("s", "b.md") || (newpath == filepath.Join("s", "a.md") && strings.HasSuffix(oldpath, ".bak")) {
			return errFault
		}
		return nil
	}

	// When writing changes of a.md and b.md
	err := factoryedit.WriteAll(faultyRoot{Root: root, rename: fail}, changes("s/a.md", "new", "s/b.md", "b"))

	// Then the error names b.md, and a.md as not put back with the backup that still holds its old text
	var writeErr *factoryedit.WriteError
	if !errors.As(err, &writeErr) || writeErr.Path != "s/b.md" {
		t.Fatalf("write = %v, want a *WriteError for b.md", err)
	}
	var backup string
	for name, text := range filesIn(t, dir) {
		if strings.HasSuffix(name, ".bak") && text == "old" {
			backup = name
		}
	}
	if backup == "" || !strings.Contains(err.Error(), "cannot put s/a.md back, its old file is s/"+backup) {
		t.Errorf("write = %q, want it to name a.md and its backup %q", err, backup)
	}
}
