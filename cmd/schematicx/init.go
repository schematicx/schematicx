package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/schematicx/schematicx/examples"
	"github.com/schematicx/schematicx/internal/access"
	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/store"
)

type initOptions struct {
	home       string
	repo       string
	github     string
	yes        bool
	force      bool
	example    string
	definition string
}

const defaultExample = "minimal"

// initHome creates the home: config.yaml naming the repository and the definition folder, the definition folder, the
// migrated database and the access token, which it prints once and stores only as its hash. A home that already has
// config.yaml is left untouched unless force is set, which rewrites the config and replaces the token. Without yes, it
// asks on stdout and reads from stdin each value no flag gave: the repository, its GitHub owner/repo, whether to copy
// the minimal example and, if not, the definition folder. With example set, or with yes and no definition, it copies
// that embedded example into an empty definition folder; with definition set, config.yaml points at that folder
// instead. A definition that does not read is reported without failing init, as is a claude that is missing or not
// signed in. Without github, the GitHub owner/repo comes from the clone's origin. It holds the home's .init.lock
// throughout and fails while another init holds it. It returns 2 for a malformed or
// conflicting flag or answer or a GitHub repository it cannot find, and 1 when anything else fails, including stdin
// ending before a question without a default is answered.
func initHome(opts initOptions, stdin io.Reader, stdout, stderr io.Writer, logger *slog.Logger) int {
	if opts.github != "" && !github.IsSlug(opts.github) {
		fmt.Fprintf(stderr, "--github %q: want the GitHub repository as owner/repo\n", opts.github)
		return 2
	}
	if opts.example != "" && opts.definition != "" {
		fmt.Fprintln(stderr, "--example and --definition: pass one or the other")
		return 2
	}
	if opts.example == "" && opts.definition == "" && opts.yes {
		opts.example = defaultExample
	}
	if opts.example != "" {
		names, err := exampleNames()
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if !slices.Contains(names, opts.example) {
			fmt.Fprintf(stderr, "--example %q: no such example; available: %s\n", opts.example, strings.Join(names, ", "))
			return 2
		}
	}
	home, err := resolveHome(opts.home)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	lock, err := lockHome(home)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	homeUsed := false
	defer func() {
		if homeUsed {
			lock.release()
		} else {
			lock.discard()
		}
	}()
	if !opts.force {
		existing, err := homeExists(home)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if existing {
			fmt.Fprintf(stdout, "home %s is already set up; `schematicx init --force` redoes it\n", home)
			return 0
		}
	}
	questions := prompter{in: bufio.NewReader(stdin), out: stdout}
	if opts.repo == "" && !opts.yes {
		cwd, err := filepath.Abs(".")
		if err != nil {
			fmt.Fprintf(stderr, "find the working directory: %v\n", err)
			return 1
		}
		if opts.repo, err = questions.ask(repoQuestion, cwd); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	repo, err := repoDir(opts.repo)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	ctx := context.Background()
	slug := opts.github
	if slug == "" && opts.yes {
		slug, err = originGitHub(ctx, repo)
		if err != nil {
			fmt.Fprintf(stderr, "%v\nno GitHub repository found for --repo %s; pass --github owner/repo\n", err, repo)
			return 2
		}
	}
	if slug == "" {
		origin, _ := originGitHub(ctx, repo)
		if slug, err = questions.ask(githubQuestion, origin); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if !github.IsSlug(slug) {
			fmt.Fprintf(stderr, "%s %q: want the GitHub repository as owner/repo\n", githubQuestion, slug)
			return 2
		}
	}
	if opts.example == "" && opts.definition == "" {
		copyMinimal, err := questions.askYesNo(exampleQuestion)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if copyMinimal {
			opts.example = defaultExample
		} else if opts.definition, err = questions.ask(definitionQuestion, ""); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	definitionDir := ""
	if opts.definition != "" {
		abs, err := filepath.Abs(opts.definition)
		if err != nil {
			fmt.Fprintf(stderr, "--definition %s: %v\n", opts.definition, err)
			return 1
		}
		definitionDir = abs
	}
	repoConfig := config.Repo{Path: repo, GitHub: slug}
	paths := homePaths{
		config:     filepath.Join(home, "config.yaml"),
		definition: filepath.Join(home, "definition"),
		database:   filepath.Join(home, "schematicx.db"),
	}
	homeUsed = true
	if err := createFolders(home, paths.definition, logger); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "created home %s\n", home)
	fmt.Fprintf(stdout, "created definition folder %s\n", paths.definition)
	if err := setUpDefinition(opts.example, definitionDir, paths.definition, stdout, stderr); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	token, err := replaceToken(ctx, paths.database, logger)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "created database %s\n", paths.database)
	// The token is stored now, so it is shown at once; a failed config or interrupted claude check would lose it.
	printToken(stdout, token, config.DefaultListen)
	// config.yaml marks the home as set up, so it is written last: a run that fails before it can simply be retried.
	if err := writeConfig(paths, repoConfig, definitionDir); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "wrote config %s\n", paths.config)
	fmt.Fprintln(stdout, claudeStatus(ctx))
	return 0
}

func repoDir(path string) (string, error) {
	if path == "" {
		path = "."
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("--repo %s: %w", path, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("--repo %s: %w", abs, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("--repo %s: not a directory", abs)
	}
	return abs, nil
}

// resolveHome picks the home from the flag, then SCHEMATICX_HOME, then ~/.schematicx, as an absolute path.
func resolveHome(flagHome string) (string, error) {
	home := flagHome
	if home == "" {
		home = os.Getenv("SCHEMATICX_HOME")
	}
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("find the home: %w", err)
		}
		home = filepath.Join(userHome, ".schematicx")
	}
	abs, err := filepath.Abs(home)
	if err != nil {
		return "", fmt.Errorf("home %s: %w", home, err)
	}
	return abs, nil
}

type homeLock struct {
	file        *os.File
	path        string
	home        string
	createdHome bool
}

// lockHome creates home and takes an exclusive lock on its .init.lock, so two inits cannot both find config.yaml absent
// and overwrite each other's token.
func lockHome(home string) (*homeLock, error) {
	_, statErr := os.Stat(home)
	createdHome := errors.Is(statErr, fs.ErrNotExist)
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, fmt.Errorf("create home %s: %w", home, err)
	}
	path := filepath.Join(home, ".init.lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open init lock %s: %w", path, err)
	}
	busy := fmt.Errorf("another schematicx init is running for home %s; wait for it to finish and try again", home)
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, busy
		}
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	// discard unlinks the lock file, so a lock taken on a file no longer at path guards nothing.
	locked, lockedErr := f.Stat()
	current, currentErr := os.Stat(path)
	if lockedErr != nil || currentErr != nil || !os.SameFile(locked, current) {
		_ = f.Close()
		return nil, busy
	}
	return &homeLock{file: f, path: path, home: home, createdHome: createdHome}, nil
}

func (l *homeLock) release() {
	_ = l.file.Close()
}

// discard unlocks and, when lockHome created the home, removes the lock file and the then empty home, so a run that
// fails before setting anything up leaves no home behind.
func (l *homeLock) discard() {
	if l.createdHome {
		_ = os.Remove(l.path)
		_ = os.Remove(l.home)
	}
	l.release()
}

func homeExists(home string) (bool, error) {
	path := filepath.Join(home, "config.yaml")
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check config %s: %w", path, err)
	}
	return true, nil
}

type homePaths struct {
	config     string
	definition string
	database   string
}

func createFolders(home, definitionFolder string, logger *slog.Logger) error {
	logger.Debug("creating home", "home", home)
	if err := os.MkdirAll(home, 0o700); err != nil {
		return fmt.Errorf("create home %s: %w", home, err)
	}
	if err := os.MkdirAll(definitionFolder, 0o755); err != nil {
		return fmt.Errorf("create definition folder %s: %w", definitionFolder, err)
	}
	return nil
}

// writeConfig points config.yaml at definitionDir, or at the home's own definition folder when it is empty.
func writeConfig(paths homePaths, repo config.Repo, definitionDir string) error {
	if definitionDir == "" {
		definitionDir = paths.definition
	}
	return config.Write(paths.config, config.Config{
		Repos:           []config.Repo{repo},
		Definition:      definitionDir,
		Listen:          config.DefaultListen,
		SessionIdleDays: config.DefaultSessionIdleDays,
		MaxWorking:      config.DefaultMaxWorking,
	})
}

// replaceToken migrates the database, stores the hash of a new access token and ends every session, returning the
// token so the caller can print it; the token must never reach the logger or an error.
func replaceToken(ctx context.Context, database string, logger *slog.Logger) (string, error) {
	s, err := store.Open(ctx, database)
	if err != nil {
		return "", err
	}
	token, err := storeNewToken(ctx, s)
	if err != nil {
		return "", errors.Join(err, s.Close())
	}
	logger.Debug("stored access token hash", "database", database)
	if err := s.Close(); err != nil {
		return "", fmt.Errorf("close database %s: %w", database, err)
	}
	return token, nil
}

// printToken prints the token and the sign-in link for a server on listen, which carries the token in its fragment so
// it never reaches a server log.
func printToken(stdout io.Writer, token, listen string) {
	fmt.Fprintf(stdout, "\naccess token:\n%s\n", token)
	fmt.Fprintf(stdout, "sign-in link:\n%s#t=%s\n", listenURL(resolvedListen(listen)), url.QueryEscape(token))
	fmt.Fprintln(stdout, "This token isn't shown again; `schematicx token reset` makes a new one.")
}

// resolvedListen is the address a listener on listen binds, as start prints it: the server accepts a Host of that
// address and not the host name it was resolved from.
func resolvedListen(listen string) string {
	host, _, err := net.SplitHostPort(listen)
	if err != nil || host == "" || net.ParseIP(host) != nil {
		return listen
	}
	addr, err := net.ResolveTCPAddr("tcp", listen)
	if err != nil {
		return listen
	}
	return addr.String()
}

func storeNewToken(ctx context.Context, s *store.Store) (string, error) {
	token, err := access.NewToken()
	if err != nil {
		return "", err
	}
	if err := s.ReplaceAccessToken(ctx, access.Hash(token), time.Now()); err != nil {
		return "", err
	}
	return token, nil
}

func exampleNames() ([]string, error) {
	entries, err := fs.ReadDir(exampleFS, ".")
	if err != nil {
		return nil, fmt.Errorf("list examples: %w", err)
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

// setUpDefinition copies example into homeDefinition when that folder is empty and keeps its files otherwise, then
// reads whichever definition the config points at, printing its problems to stderr. Only a failure to copy is returned.
func setUpDefinition(example, definitionDir, homeDefinition string, stdout, stderr io.Writer) error {
	switch {
	case definitionDir != "":
		fmt.Fprintf(stdout, "definition points at %s\n", definitionDir)
	case example != "":
		empty, err := dirIsEmpty(homeDefinition)
		if err != nil {
			return err
		}
		if empty {
			if err := copyExample(example, homeDefinition); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "copied example %s into %s\n", example, homeDefinition)
		} else {
			fmt.Fprintf(stdout, "kept the existing definition in %s\n", homeDefinition)
		}
		definitionDir = homeDefinition
	default:
		return nil
	}
	if _, err := definition.Read(definitionDir); err != nil {
		printDefinitionError(stderr, definitionDir, err)
	}
	return nil
}

func dirIsEmpty(dir string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, fmt.Errorf("read definition folder %s: %w", dir, err)
	}
	return len(entries) == 0, nil
}

// exampleFS is the source of the examples init copies; a variable so tests can make a copy fail partway.
var exampleFS fs.FS = examples.FS

// copyExample replaces the empty folder dest with a copy of example. It copies into a staging folder beside dest and
// renames it into place, so a copy that fails partway leaves dest empty and a retry copies again.
func copyExample(example, dest string) error {
	if err := copyExampleViaStaging(example, dest); err != nil {
		return fmt.Errorf("copy example %s into %s: %w", example, dest, err)
	}
	return nil
}

func copyExampleViaStaging(example, dest string) (err error) {
	staging, err := os.MkdirTemp(filepath.Dir(dest), "."+filepath.Base(dest)+"-staging-")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(staging))
		}
	}()
	if err := os.Chmod(staging, 0o755); err != nil {
		return err
	}
	if err := copyTree(example, staging); err != nil {
		return err
	}
	if err := os.Remove(dest); err != nil {
		return err
	}
	if err := os.Rename(staging, dest); err != nil {
		return errors.Join(err, os.Mkdir(dest, 0o755))
	}
	return nil
}

func copyTree(example, dest string) error {
	return fs.WalkDir(exampleFS, example, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(path, example), "/")
		target := filepath.Join(dest, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := fs.ReadFile(exampleFS, path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}
