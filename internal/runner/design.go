package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/worktree"
)

// DesignDir is the worktree folder design files go to; it is git-ignored through the clone's info/exclude.
const DesignDir = "design"

// PrepareDesignFolder makes the run's design folder and lists it in the info/exclude git reads for its worktree. Its
// error's text says what could not be done, fit to show the agent.
func (f *Folders) PrepareDesignFolder(ctx context.Context, ref string, spawnRunID int64) error {
	dir := f.Path(ref, spawnRunID)
	if err := os.MkdirAll(filepath.Join(dir, DesignDir), 0o750); err != nil {
		return fmt.Errorf("could not make the design folder: %w", err)
	}
	out, err := worktree.Git(ctx, dir, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return fmt.Errorf("could not find info/exclude: %s", commandoutput.FirstLine(out, err))
	}
	exclude := strings.TrimSpace(out)
	if !filepath.IsAbs(exclude) {
		exclude = filepath.Join(dir, exclude)
	}
	if err := excludeDesignDir(exclude); err != nil {
		return fmt.Errorf("could not git-ignore the design folder: %w", err)
	}
	return nil
}

func excludeDesignDir(exclude string) error {
	pattern := "/" + DesignDir + "/"
	data, err := os.ReadFile(exclude) //nolint:gosec // exclude is the info/exclude path git reports for the worktree, not outside input
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if slices.Contains(strings.Split(string(data), "\n"), pattern) {
		return nil
	}
	if len(data) > 0 && !strings.HasSuffix(string(data), "\n") {
		pattern = "\n" + pattern
	}
	if err := os.MkdirAll(filepath.Dir(exclude), 0o750); err != nil {
		return err
	}
	file, err := os.OpenFile(exclude, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // exclude is the info/exclude path git reports for the worktree, not outside input
	if err != nil {
		return err
	}
	if _, err := file.WriteString(pattern + "\n"); err != nil {
		return errors.Join(err, file.Close())
	}
	return file.Close()
}

// SaveDesignFile writes content to the run's prepared design folder as name. It writes a temporary file and renames it
// into place, so a failed save leaves nothing behind. Its error is the file system's, unwrapped, as the agent sees it.
func (f *Folders) SaveDesignFile(ref string, spawnRunID int64, name string, content []byte) error {
	dir := filepath.Join(f.Path(ref, spawnRunID), DesignDir)
	tmp, err := os.CreateTemp(dir, "."+name+".*.tmp")
	if err != nil {
		return err
	}
	_, err = tmp.Write(content)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), filepath.Join(dir, name))
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}
