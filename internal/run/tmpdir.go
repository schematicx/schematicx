package run

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// removeRunTmpDir removes dir, which must be a direct child of <home>/tmp, with all it holds, read-only folders
// included. Every step goes through an os.Root on <home>/tmp, so no symbolic link the agent left, nor dir itself being
// one, can make it touch anything outside that folder; a link is removed, never what it points at.
func removeRunTmpDir(home, dir string) error {
	tmpRoot := filepath.Join(home, "tmp")
	name := filepath.Base(dir)
	if name == "." || name == ".." || name == string(filepath.Separator) ||
		filepath.Join(tmpRoot, name) != filepath.Clean(dir) {
		return fmt.Errorf("remove temporary folder %s: not a folder directly under %s", dir, tmpRoot)
	}
	root, err := os.OpenRoot(tmpRoot)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("remove temporary folder %s: %w", dir, err)
	}
	defer func() { _ = root.Close() }()

	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("remove temporary folder %s: %w", dir, err)
	}
	if !info.IsDir() {
		if err := root.Remove(name); err != nil {
			return fmt.Errorf("remove temporary folder %s: %w", dir, err)
		}
		return nil
	}
	err = root.RemoveAll(name)
	if err == nil {
		return nil
	}
	if !errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("remove temporary folder %s: %w", dir, err)
	}
	if err := makeFoldersWritable(root, name); err != nil {
		return err
	}
	if err := root.RemoveAll(name); err != nil {
		return fmt.Errorf("remove temporary folder %s: %w", dir, err)
	}
	return nil
}

// makeFoldersWritable gives the owner full access to every real folder in the tree name under root, so its entries can
// be removed; fs.WalkDir does not follow symbolic links, and a link is never changed.
func makeFoldersWritable(root *os.Root, name string) error {
	// WalkDir visits a folder before reading it, so the chmod also lets it read a folder that had no read permission.
	return fs.WalkDir(root.FS(), name, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			err = root.Chmod(path, 0o700)
		}
		if err != nil {
			return fmt.Errorf("remove temporary folder %s: %w", filepath.Join(root.Name(), path), err)
		}
		return nil
	})
}

// removeRunTmp removes dir, a folder directly under <home>/tmp, with r's removal.
func (r *Runner) removeRunTmp(dir string) error {
	if r.removeTree != nil {
		return r.removeTree(r.Home, dir)
	}
	return removeRunTmpDir(r.Home, dir)
}

// removeLeftoverTmpDirs removes every entry of <home>/tmp, logging each that will not go; a missing folder is fine.
func (r *Runner) removeLeftoverTmpDirs() {
	tmpRoot := filepath.Join(r.Home, "tmp")
	entries, err := os.ReadDir(tmpRoot)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		r.Logger.Error("list leftover temporary folders", "path", tmpRoot, "err", err)
		return
	}
	for _, e := range entries {
		dir := filepath.Join(tmpRoot, e.Name())
		if err := r.removeRunTmp(dir); err != nil {
			r.Logger.Error("remove leftover temporary folder", "path", dir, "err", err)
		}
	}
}
