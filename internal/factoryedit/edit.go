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
	"syscall"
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

// RefusalError is an edit refused before the definition folder is written: most rules are checked before anything is
// copied, and a link that the edit makes lead out is found on the copy once the edit is applied. Message names the rule.
type RefusalError struct {
	Kind    RefusalKind
	Message string
}

func (r *RefusalError) Error() string { return r.Message }

var factoryKey = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Check applies edit to a temporary copy of the definition folder and answers the problems definition.Read,
// definition.CheckRepos and definition.CheckIdentities find there, in every factory, possibly none. It never writes to
// the definition folder, and the copy is removed whatever the outcome. An edit that breaks a rule answers a
// *RefusalError: before any copy is made, or, for a link the edit makes lead out, on the copy before it is read.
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
	escaping, err := escapingLink(temp)
	if err != nil {
		return nil, fmt.Errorf("check edit of factory %s: %w", key, err)
	}
	if escaping != "" {
		return nil, outsideRefusal(key, escaping)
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
	unknown := &RefusalError{
		Kind:    RefusedUnknownFactory,
		Message: fmt.Sprintf("unknown factory '%s': the definition folder has no factories/%s", key, key),
	}
	if !factoryKey.MatchString(key) {
		return unknown
	}
	root, err := os.OpenRoot(e.dir)
	if err != nil {
		return fmt.Errorf("open definition folder: %w", err)
	}
	defer func() { _ = root.Close() }()
	if info, err := root.Stat(filepath.Join("factories", key)); err != nil || !info.IsDir() {
		return unknown
	}
	folder := "factories/" + key + "/"
	paths := make([]string, 0, len(edit.Changes)+len(edit.Deletes))
	for _, c := range edit.Changes {
		paths = append(paths, c.Path)
	}
	paths = append(paths, edit.Deletes...)
	for _, p := range paths {
		if !isInside(p, folder) {
			return outsideRefusal(key, p)
		}
	}
	live := make(map[string]fs.FileInfo, len(paths))
	for _, p := range paths {
		info, err := root.Stat(filepath.FromSlash(p))
		if err != nil && leadsOut(e.dir, filepath.FromSlash(p), err) {
			return outsideRefusal(key, p)
		}
		live[p] = info
	}
	for _, p := range edit.Deletes {
		if info := live[p]; info == nil || !info.Mode().IsRegular() {
			return &RefusalError{
				Kind:    RefusedNotAFile,
				Message: fmt.Sprintf("the path '%s' is not a file of the factory, so it cannot be deleted", p),
			}
		}
	}
	for _, c := range edit.Changes {
		if info := live[c.Path]; info != nil && info.IsDir() {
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

func outsideRefusal(key, path string) error {
	return &RefusalError{
		Kind: RefusedPathOutside,
		Message: fmt.Sprintf("the path '%s' is outside factories/%s/: an edit may only touch files inside that folder",
			path, key),
	}
}

// leadsOut tells whether rel in dir, whose os.Root Stat failed with statErr, leads out of dir. A lookup that found no
// file stays inside; any other error leads out, but ELOOP, as os.Root stops after 8 links where the OS goes on.
func leadsOut(dir, rel string, statErr error) bool {
	if !errors.Is(statErr, syscall.ELOOP) {
		return !isLookupFailure(statErr)
	}
	base, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return true
	}
	return resolvesOut(base, rel)
}

// maxLinks is the links resolvesOut follows before it takes rel for a loop, as Linux's 40 for one lookup.
const maxLinks = 40

// resolvesOut follows rel from base one component at a time, as the OS does, and tells whether a step leaves base,
// even when a later component is missing, as a file made there later would then be read from outside. An absolute
// link leads out, as os.Root refuses one; a loop or a dead end inside base stays inside.
func resolvesOut(base, rel string) bool {
	current := base
	rest := strings.Split(rel, string(filepath.Separator))
	for links := 0; len(rest) > 0; {
		name := rest[0]
		rest = rest[1:]
		switch name {
		case "", ".":
			continue
		case "..":
			current = filepath.Dir(current)
			up, err := filepath.Rel(base, current)
			if err != nil || up == ".." || strings.HasPrefix(up, ".."+string(filepath.Separator)) {
				return true
			}
			continue
		}
		next := filepath.Join(current, name)
		info, err := os.Lstat(next)
		switch {
		case err != nil:
			return false
		case info.Mode()&fs.ModeSymlink != 0:
			links++
			link, err := os.Readlink(next)
			if err != nil || links > maxLinks {
				return false
			}
			if filepath.IsAbs(link) {
				return true
			}
			rest = append(strings.Split(link, string(filepath.Separator)), rest...)
		case info.IsDir():
			current = next
		case len(rest) > 0:
			return false
		}
	}
	return false
}

// isLookupFailure is a lookup that found no file but did not lead out of the root.
func isLookupFailure(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.EACCES) ||
		errors.Is(err, syscall.ENAMETOOLONG)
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

// copyDefinition copies the folders, regular files and in-folder links of dir into to, leaving out .git, which the
// loader never reads. A link is kept so an edit through it changes the same file in the copy as in a pull request.
func copyDefinition(dir, to string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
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
		case d.Type()&fs.ModeSymlink != 0:
			return copyLocalLink(root, dir, rel, target)
		default:
			return nil
		}
	})
}

// copyLocalLink recreates the link at rel in root as to when root resolves it inside itself; it skips any other.
// It asks root rather than cleaning the link's text, as a '..' after a linked folder leads up from the real folder.
func copyLocalLink(root *os.Root, dir, rel, to string) error {
	link, err := root.Readlink(rel)
	if err != nil {
		return err
	}
	if _, err := root.Stat(rel); filepath.IsAbs(link) || err != nil && leadsOut(dir, rel, err) {
		return nil
	}
	return os.Symlink(link, to)
}

// escapingLink is the slash path of a link in dir that leads out of it, or "" when none does. A folder an edit made can
// turn a dangling link that stayed inside into one that leaves, and the loader that reads dir next is not confined to it.
func escapingLink(dir string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	escaping := ""
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.Type()&fs.ModeSymlink == 0 {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if _, err := root.Stat(rel); err != nil && leadsOut(dir, rel, err) {
			escaping = filepath.ToSlash(rel)
			return filepath.SkipAll
		}
		return nil
	})
	return escaping, err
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
// nothing then. Each change is written to a temporary file beside its target, or the file a link leads to, and renamed
// into place, then the deletes are removed; a file that cannot be written or deleted answers a *WriteError naming it,
// and def is not reloaded.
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
	for _, c := range edit.Changes {
		if err := writeAtomically(root, filepath.FromSlash(c.Path), c.Content); err != nil {
			return nil, &WriteError{Path: c.Path, Err: withoutPath(err)}
		}
	}
	for _, p := range edit.Deletes {
		if err := removeFile(root, filepath.FromSlash(p)); err != nil {
			return nil, &WriteError{Path: p, Err: withoutPath(err)}
		}
	}
	if def != nil {
		def.Reload()
	}
	return []EditProblem{}, nil
}

// writeAtomically renames a finished temporary file over target in root, so a reader never sees a half-written station.
// When target is a link, the file it leads to is replaced and the link kept, as Check's copy writes through it.
func writeAtomically(root *os.Root, target, content string) error {
	target, err := followLinks(root, target)
	if err != nil {
		return err
	}
	dir, _ := filepath.Split(target)
	if err := root.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// The name does not hold target's, so a target name close to the 255-byte limit still leaves room for it.
	temp := dir + "." + rand.Text() + ".tmp"
	file, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(content)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	// Owner-only until written, so no one reads a draft; then 0644, as definition files are repo files people read.
	if err == nil {
		err = root.Chmod(temp, 0o644)
	}
	if err == nil {
		err = root.Rename(temp, target)
	}
	if err != nil {
		_ = root.Remove(temp)
	}
	return err
}

// followLinks is the path that the links at the end of path lead to; os.Root keeps each step inside root.
func followLinks(root *os.Root, path string) (string, error) {
	for range 40 {
		info, err := root.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return path, nil
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			return path, nil
		}
		link, err := root.Readlink(path)
		if err != nil {
			return "", err
		}
		if filepath.IsAbs(link) {
			return "", &fs.PathError{Op: "readlink", Path: path, Err: errors.New("the link leads out of the definition folder")}
		}
		// Not joined with filepath.Join, whose cleaning would read a '..' against the link's text, not the real folder.
		dir, _ := filepath.Split(path)
		path = dir + link
	}
	return "", &fs.PathError{Op: "readlink", Path: path, Err: syscall.ELOOP}
}

// writeThrough writes into an existing file in place, so its mode and a link inside root to it stay as git has them.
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
