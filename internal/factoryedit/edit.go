package factoryedit

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/schematicx/schematicx/internal/definition"
)

// Edit is a change to one factory's files: files to write, by path from the definition folder such as
// factories/core/stations/review.md, and paths of files to delete.
type Edit struct {
	Changes []FileChange
	Deletes []string
}

// FileChange is a file's whole new content at a path from the definition folder.
type FileChange struct {
	Path    string
	Content string
}

// EditProblem is one fault the loader finds in the definition with an edit applied: the file, relative to the
// definition folder, the station when the file is a station file, the front-matter key at fault and the message.
type EditProblem struct {
	File    string
	Station string
	Key     string
	Message string
}

// RefusalKind is the rule an edit breaks before it is checked.
type RefusalKind int

const (
	// RefusedUnknownFactory is an edit of a key that names no factory folder.
	RefusedUnknownFactory RefusalKind = iota + 1
	// RefusedPathOutside is a path that is not a plain path inside factories/<key>/.
	RefusedPathOutside
	// RefusedNotAFile is a delete of a path that is no live file, or a change of a path that is a folder.
	RefusedNotAFile
	// RefusedNoChanges is an edit whose every file already matches the live one.
	RefusedNoChanges
	// RefusedSymbolicLink is an edit of a definition folder that holds a symbolic link outside .git.
	RefusedSymbolicLink
	// RefusedStale is a pull-request edit of a file the live folder holds otherwise than origin's default branch, so the
	// edit, built from the live file, would undo origin's change.
	RefusedStale
)

// RefusalError is an edit refused before anything is copied or written; Message names the rule broken.
type RefusalError struct {
	Kind    RefusalKind
	Message string
}

func (r *RefusalError) Error() string { return r.Message }

var factoryKey = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Check applies edit to a temporary copy of the definition folder and answers the problems definition.Read,
// definition.CheckRepos, definition.CheckIdentities, definition.CheckMCPServers and definition.CheckJiraStatuses find
// there, in every factory, possibly none. It never writes to the definition folder, and the copy is removed whatever the outcome. An edit that
// breaks a rule answers a *RefusalError before any copy is made.
// Recreates FactoryEdits.validate of the Kotlin application.
func (e *Editor) Check(key string, edit Edit) ([]EditProblem, error) {
	if !factoryKey.MatchString(key) {
		return nil, unknownFactory(key)
	}
	root, err := os.OpenRoot(e.dir)
	if err != nil {
		return nil, fmt.Errorf("check edit of factory %s: %w", key, err)
	}
	defer func() { _ = root.Close() }()
	return e.checkIn(root, key, edit)
}

// checkIn is Check on the definition folder root, for a key that matches factoryKey.
func (e *Editor) checkIn(root *os.Root, key string, edit Edit) ([]EditProblem, error) {
	if err := refuse(root, key, edit); err != nil {
		return nil, err
	}
	temp, err := os.MkdirTemp(e.tempRoot, "factory-edit-")
	if err != nil {
		return nil, fmt.Errorf("check edit of factory %s: %w", key, err)
	}
	defer func() { _ = os.RemoveAll(temp) }()
	if err := copyDefinition(root, temp); err != nil {
		return nil, fmt.Errorf("check edit of factory %s: %w", key, err)
	}
	if err := apply(temp, edit); err != nil {
		return nil, fmt.Errorf("check edit of factory %s: %w", key, err)
	}
	def, err := definition.Read(temp)
	var problems definition.ProblemErrors
	switch {
	case errors.As(err, &problems):
	case err != nil:
		return nil, fmt.Errorf("check edit of factory %s: %w", key, err)
	default:
		problems = append(definition.CheckRepos(def, e.served), definition.CheckIdentities(def, e.identities, e.outside)...)
		problems = append(problems, definition.CheckMCPServers(def, e.mcpServerNames())...)
		problems = append(problems, definition.CheckJiraStatuses(def, e.jira)...)
	}
	out := make([]EditProblem, 0, len(problems))
	for _, p := range problems {
		out = append(out, EditProblem{File: p.File, Station: stationOf(p.File), Key: p.Key, Message: p.Message})
	}
	return out, nil
}

func unknownFactory(key string) error {
	return &RefusalError{
		Kind:    RefusedUnknownFactory,
		Message: fmt.Sprintf("unknown factory '%s': the definition folder has no factories/%s", key, key),
	}
}

// refuse checks edit of key against the rules, for a key that matches factoryKey; root is the definition folder.
func refuse(root *os.Root, key string, edit Edit) error {
	if err := refuseLinks(root); err != nil {
		return err
	}
	if info, err := root.Stat(filepath.Join("factories", key)); err != nil || !info.IsDir() {
		return unknownFactory(key)
	}
	folder := "factories/" + key + "/"
	paths := make([]string, 0, len(edit.Changes)+len(edit.Deletes))
	for _, c := range edit.Changes {
		paths = append(paths, c.Path)
	}
	paths = append(paths, edit.Deletes...)
	for _, p := range paths {
		if !isInside(p, folder) {
			return &RefusalError{
				Kind: RefusedPathOutside,
				Message: fmt.Sprintf("the path '%s' is outside factories/%s/: an edit may only touch files inside that folder",
					p, key),
			}
		}
	}
	for _, p := range edit.Deletes {
		if info, err := root.Stat(filepath.FromSlash(p)); err != nil || !info.Mode().IsRegular() {
			return &RefusalError{
				Kind:    RefusedNotAFile,
				Message: fmt.Sprintf("the path '%s' is not a file of the factory, so it cannot be deleted", p),
			}
		}
	}
	for _, c := range edit.Changes {
		if info, err := root.Stat(filepath.FromSlash(c.Path)); err == nil && info.IsDir() {
			return &RefusalError{Kind: RefusedNotAFile, Message: fmt.Sprintf("the path '%s' is a folder, not a file", c.Path)}
		}
	}
	differsFromLive := func(c FileChange) bool {
		content, err := root.ReadFile(filepath.FromSlash(c.Path))
		return err != nil || string(content) != c.Content
	}
	if len(edit.Deletes) == 0 && !slices.ContainsFunc(edit.Changes, differsFromLive) {
		return &RefusalError{
			Kind:    RefusedNoChanges,
			Message: fmt.Sprintf("the edit changes nothing: every file already matches factories/%s/", key),
		}
	}
	return nil
}

// refuseLinks refuses a definition folder that holds a symbolic link outside .git. Following links safely cost more
// than any known definition gains from them, so such a definition is edited in its files only.
func refuseLinks(root *os.Root) error {
	link := ""
	err := fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && d.Name() == ".git":
			return fs.SkipDir
		case d.Type()&fs.ModeSymlink != 0:
			link = path
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("look for links in the definition folder: %w", err)
	}
	if link == "" {
		return nil
	}
	return &RefusalError{
		Kind: RefusedSymbolicLink,
		Message: fmt.Sprintf("the definition folder holds a symbolic link at '%s': a definition with links "+
			"can't be edited here, only in its files", link),
	}
}

// isInside accepts only a plain relative path below folder, so joining it to any root cannot leave that root.
func isInside(path, folder string) bool {
	if !strings.HasPrefix(path, folder) {
		return false
	}
	if strings.ContainsFunc(path, func(r rune) bool { return r == '\\' || unicode.IsControl(r) }) {
		return false
	}
	return !slices.ContainsFunc(strings.Split(path, "/"), func(s string) bool { return s == "" || s == "." || s == ".." })
}

// copyDefinition copies the folders and regular files of root into to, leaving out .git, which the loader never reads.
func copyDefinition(root *os.Root, to string) error {
	return fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(to, filepath.FromSlash(path))
		switch {
		case d.IsDir() && d.Name() == ".git":
			return fs.SkipDir
		case d.IsDir():
			return os.MkdirAll(target, 0o755) //nolint:gosec // the copy is a definition repo that git and people read
		case d.Type().IsRegular():
			return copyFile(root, path, target)
		default:
			return nil
		}
	})
}

func copyFile(root *os.Root, from, to string) error {
	in, err := root.Open(filepath.FromSlash(from))
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // the copy is a definition repo that git and people read
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return fmt.Errorf("copy %s: %w", from, err)
	}
	return out.Close()
}

// apply writes edit into dir, creating dir when it is missing; every write goes through an os.Root on dir.
func apply(dir string, edit Edit) error {
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // definition files are repo files people read
		return fmt.Errorf("apply edit: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("apply edit: %w", err)
	}
	defer func() { _ = root.Close() }()
	return applyIn(root, edit)
}

func applyIn(root *os.Root, edit Edit) error {
	for _, c := range edit.Changes {
		if err := writeThrough(root, filepath.FromSlash(c.Path), c.Content); err != nil {
			return fmt.Errorf("apply edit: write %s: %w", c.Path, err)
		}
	}
	for _, p := range edit.Deletes {
		if err := removeFile(root, filepath.FromSlash(p)); err != nil {
			return fmt.Errorf("apply edit: delete %s: %w", p, err)
		}
	}
	return nil
}

// stationOf is the station a file under factories/<key>/stations/ holds, or "" for any other file.
func stationOf(file string) string {
	parts := strings.Split(file, "/")
	if len(parts) != 4 || parts[0] != "factories" || parts[2] != "stations" {
		return ""
	}
	name, ok := strings.CutSuffix(parts[3], ".md")
	if !ok {
		return ""
	}
	return name
}

// WriteError is a file of a clean edit that could not be written or deleted: Path is relative to the definition folder.
type WriteError struct {
	Path string
	Err  error
}

func (e *WriteError) Error() string { return "cannot write " + e.Path + ": " + e.Err.Error() }

func (e *WriteError) Unwrap() error { return e.Err }

// Save checks edit as Check does and, only when it is clean, writes it into the definition folder and reloads def,
// when def is not nil, so the engine takes it at once. It answers the problems of an edit that is not clean and writes
// nothing then. The edit is written all or nothing: every change is first written to a temporary file beside its
// target, then each is renamed into place and the deletes are removed. When a file cannot be written or deleted, every
// file is put back as it was and no temporary file is left; Save answers a *WriteError naming the file, and def is not
// reloaded.
// Saves of one editor run one at a time, so no save writes between another's check and its writes.
func (e *Editor) Save(key string, edit Edit, def *definition.Holder) ([]EditProblem, error) {
	e.saving.Lock()
	defer e.saving.Unlock()
	problems, err := e.Check(key, edit)
	if err != nil || len(problems) > 0 {
		return problems, err
	}
	root, err := os.OpenRoot(e.dir)
	if err != nil {
		return nil, fmt.Errorf("save edit of factory %s: %w", key, err)
	}
	defer func() { _ = root.Close() }()
	if err := writeAll(root, edit); err != nil {
		return nil, err
	}
	if def != nil {
		def.Reload()
	}
	return []EditProblem{}, nil
}

// folder is the part of *os.Root a save writes through.
type folder interface {
	Link(oldname, newname string) error
	Rename(oldpath, newpath string) error
	Remove(name string) error
	Chmod(name string, mode fs.FileMode) error
	MkdirAll(name string, perm fs.FileMode) error
	OpenFile(name string, flag int, perm fs.FileMode) (*os.File, error)
}

// writeAll writes edit into root all or nothing, answering a *WriteError naming the first file that failed. When a
// file cannot be put back, its error, with the backup that still holds the old file, is joined to the WriteError.
func writeAll(root folder, edit Edit) error {
	temps := make([]string, 0, len(edit.Changes))
	removeTemps := func() {
		for _, temp := range temps {
			_ = root.Remove(temp)
		}
	}
	for _, c := range edit.Changes {
		temp, err := writeTemp(root, filepath.FromSlash(c.Path), c.Content)
		if err != nil {
			removeTemps()
			return &WriteError{Path: c.Path, Err: withoutPath(err)}
		}
		temps = append(temps, temp)
	}
	var undo, backups []string
	putBack := func(path string, err error) error {
		errs := []error{withoutPath(err)}
		// In reverse, so a path changed twice ends with what it held first.
		for i := len(undo) - 1; i >= 0; i-- {
			target, backup := undo[i], backups[i]
			if backup == "" {
				if err := root.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
					errs = append(errs, fmt.Errorf("cannot remove %s again: %w", filepath.ToSlash(target), withoutPath(err)))
				}
			} else if err := root.Rename(backup, target); err != nil {
				errs = append(errs, fmt.Errorf("cannot put %s back, its old file is %s: %w",
					filepath.ToSlash(target), filepath.ToSlash(backup), withoutPath(err)))
			}
		}
		removeTemps()
		return &WriteError{Path: path, Err: errors.Join(errs...)}
	}
	for i, c := range edit.Changes {
		target := filepath.FromSlash(c.Path)
		backup, err := keepAside(root, target)
		if err == nil {
			if err = root.Rename(temps[i], target); err != nil && backup != "" {
				_ = root.Remove(backup)
			}
		}
		if err != nil {
			return putBack(c.Path, err)
		}
		undo, backups = append(undo, target), append(backups, backup)
	}
	for _, p := range edit.Deletes {
		target := filepath.FromSlash(p)
		backup := asideName(target)
		if err := root.Rename(target, backup); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return putBack(p, err)
		}
		undo, backups = append(undo, target), append(backups, backup)
	}
	for _, backup := range backups {
		if backup != "" {
			_ = root.Remove(backup)
		}
	}
	return nil
}

// keepAside keeps target's file under a second name beside it, so renaming over target still leaves a way back;
// it answers "" when target does not exist. It links the file, or copies it where the folder refuses hard links.
func keepAside(root folder, target string) (string, error) {
	backup := asideName(target)
	err := root.Link(target, backup)
	switch {
	case err == nil:
		return backup, nil
	case errors.Is(err, fs.ErrNotExist):
		return "", nil
	}
	return copyAside(root, target, backup)
}

func copyAside(root folder, target, backup string) (string, error) {
	src, err := root.OpenFile(target, os.O_RDONLY, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer func() { _ = src.Close() }()
	info, err := src.Stat()
	if err != nil {
		return "", err
	}
	dst, err := root.OpenFile(backup, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(dst, src)
	if err == nil {
		err = dst.Chmod(info.Mode().Perm())
	}
	if closeErr := dst.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = root.Remove(backup)
		return "", err
	}
	return backup, nil
}

// asideName is a free name in target's folder for its backup.
func asideName(target string) string {
	dir, _ := filepath.Split(target)
	return dir + "." + rand.Text() + ".bak"
}

// writeTemp writes content to a new temporary file in target's folder, creating the folder, and answers its name.
func writeTemp(root folder, target, content string) (string, error) {
	dir, _ := filepath.Split(target)
	if err := root.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	// The name does not hold target's, so a target name close to the 255-byte limit still leaves room for it.
	temp := dir + "." + rand.Text() + ".tmp"
	file, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, err = file.WriteString(content)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	// Owner-only until written, so no one reads a draft; then 0644, as definition files are repo files people read.
	if err == nil {
		err = root.Chmod(temp, 0o644)
	}
	if err != nil {
		_ = root.Remove(temp)
		return "", err
	}
	return temp, nil
}

// writeThrough writes into an existing file in place, so its mode stays as git has it.
func writeThrough(root *os.Root, target, content string) error {
	if err := root.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return root.WriteFile(target, []byte(content), 0o644)
}

func removeFile(root *os.Root, path string) error {
	if err := root.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// withoutPath drops the absolute path an os error carries, which a WriteError replaces with the definition's path.
func withoutPath(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) {
		return linkErr.Err
	}
	return err
}
