package factoryedit

import (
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
)

// RefusalError is an edit refused before anything is copied or written; Message names the rule broken.
type RefusalError struct {
	Kind    RefusalKind
	Message string
}

func (r *RefusalError) Error() string { return r.Message }

var factoryKey = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Check applies edit to a temporary copy of the definition folder and answers the problems definition.Read,
// definition.CheckRepos and definition.CheckIdentities find there, in every factory, possibly none. It never writes to
// the definition folder, and the copy is removed whatever the outcome. An edit that breaks a rule answers a
// *RefusalError before any copy is made.
// Recreates FactoryEdits.validate of the Kotlin application.
func (e *Editor) Check(key string, edit Edit) ([]EditProblem, error) {
	if err := e.refuse(key, edit); err != nil {
		return nil, err
	}
	temp, err := os.MkdirTemp(e.tempRoot, "factory-edit-")
	if err != nil {
		return nil, fmt.Errorf("check edit of factory %s: %w", key, err)
	}
	defer func() { _ = os.RemoveAll(temp) }()
	if err := copyDefinition(e.dir, temp); err != nil {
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
	}
	out := make([]EditProblem, 0, len(problems))
	for _, p := range problems {
		out = append(out, EditProblem{File: p.File, Station: stationOf(p.File), Key: p.Key, Message: p.Message})
	}
	return out, nil
}

func (e *Editor) refuse(key string, edit Edit) error {
	if info, err := os.Stat(filepath.Join(e.dir, "factories", key)); !factoryKey.MatchString(key) || err != nil ||
		!info.IsDir() {
		return &RefusalError{
			Kind:    RefusedUnknownFactory,
			Message: fmt.Sprintf("unknown factory '%s': the definition folder has no factories/%s", key, key),
		}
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
		if info, err := os.Stat(e.live(p)); err != nil || !info.Mode().IsRegular() {
			return &RefusalError{
				Kind:    RefusedNotAFile,
				Message: fmt.Sprintf("the path '%s' is not a file of the factory, so it cannot be deleted", p),
			}
		}
	}
	for _, c := range edit.Changes {
		if info, err := os.Stat(e.live(c.Path)); err == nil && info.IsDir() {
			return &RefusalError{Kind: RefusedNotAFile, Message: fmt.Sprintf("the path '%s' is a folder, not a file", c.Path)}
		}
	}
	if len(edit.Deletes) == 0 && !slices.ContainsFunc(edit.Changes, e.differsFromLive) {
		return &RefusalError{
			Kind:    RefusedNoChanges,
			Message: fmt.Sprintf("the edit changes nothing: every file already matches factories/%s/", key),
		}
	}
	return nil
}

func (e *Editor) live(path string) string {
	return filepath.Join(e.dir, filepath.FromSlash(path))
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

func (e *Editor) differsFromLive(change FileChange) bool {
	live, err := os.ReadFile(e.live(change.Path))
	return err != nil || string(live) != change.Content
}

// copyDefinition copies the folders and regular files of dir into to, leaving out .git, which the loader never reads.
func copyDefinition(dir, to string) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		switch {
		case d.IsDir() && d.Name() == ".git":
			return filepath.SkipDir
		case d.IsDir():
			return os.MkdirAll(target, 0o755) //nolint:gosec // the copy is a definition repo that git and people read
		case d.Type().IsRegular():
			return copyFile(path, target)
		default:
			return nil
		}
	})
}

func copyFile(from, to string) error {
	in, err := os.Open(from) //nolint:gosec // from is a file inside the definition folder being copied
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

// below joins rel to root and refuses a non-local rel, so a write cannot leave root even when no check ran before.
func below(root, rel string) (string, error) {
	local := filepath.FromSlash(rel)
	if !filepath.IsLocal(local) {
		return "", fmt.Errorf("the path '%s' is not local to the folder", rel)
	}
	return filepath.Join(root, local), nil
}

func apply(root string, edit Edit) error {
	for _, c := range edit.Changes {
		target, err := below(root, c.Path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil { //nolint:gosec // definition files are repo files that git and people read
			return err
		}
		if err := os.WriteFile(target, []byte(c.Content), 0o644); err != nil { //nolint:gosec // definition files are repo files that git and people read
			return err
		}
	}
	for _, p := range edit.Deletes {
		target, err := below(root, p)
		if err != nil {
			return err
		}
		if err := os.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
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
// nothing then. Each change is written to a temporary file beside its target and renamed into place, then the deletes
// are removed; a file that cannot be written or deleted answers a *WriteError naming it, and def is not reloaded.
// Saves of one editor run one at a time, so no save writes between another's check and its writes.
func (e *Editor) Save(key string, edit Edit, def *definition.Holder) ([]EditProblem, error) {
	e.saving.Lock()
	defer e.saving.Unlock()
	problems, err := e.Check(key, edit)
	if err != nil || len(problems) > 0 {
		return problems, err
	}
	for _, c := range edit.Changes {
		target, err := below(e.dir, c.Path)
		if err == nil {
			err = writeAtomically(target, c.Content)
		}
		if err != nil {
			return nil, &WriteError{Path: c.Path, Err: withoutPath(err)}
		}
	}
	for _, p := range edit.Deletes {
		target, err := below(e.dir, p)
		if err == nil {
			err = os.Remove(target)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, &WriteError{Path: p, Err: withoutPath(err)}
		}
	}
	if def != nil {
		def.Reload()
	}
	return []EditProblem{}, nil
}

// writeAtomically renames a finished temporary file over target, so a reader never sees a half-written station.
func writeAtomically(target, content string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil { //nolint:gosec // definition files are repo files that git and people read
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".*.tmp")
	if err != nil {
		return err
	}
	_, err = temp.WriteString(content)
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(temp.Name(), 0o644) //nolint:gosec // definition files are repo files that git and people read
	}
	if err == nil {
		err = os.Rename(temp.Name(), target)
	}
	if err != nil {
		_ = os.Remove(temp.Name())
	}
	return err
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
