package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/schematicx/schematicx/internal/access"
	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/store"
)

type initOptions struct {
	home   string
	repo   string
	github string
	yes    bool
	force  bool
}

var githubSlug = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$`)

// initHome creates the home: config.yaml naming the repository and the definition folder, the definition folder, the
// migrated database and the access token, which it prints once and stores only as its hash. A home that already has
// config.yaml is left untouched unless force is set, which rewrites the config and replaces the token. It returns 2
// for a missing or malformed flag and 1 when anything else fails.
func initHome(opts initOptions, stdout, stderr io.Writer, logger *slog.Logger) int {
	if !githubSlug.MatchString(opts.github) {
		fmt.Fprintf(stderr, "--github %q: want the GitHub repository as owner/repo\n", opts.github)
		return 2
	}
	home, err := resolveHome(opts.home)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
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
	repo, err := repoDir(opts.repo)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	paths, token, err := createHome(context.Background(), home, config.Repo{Path: repo, GitHub: opts.github}, logger)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "created home %s\n", home)
	fmt.Fprintf(stdout, "wrote config %s\n", paths.config)
	fmt.Fprintf(stdout, "created definition folder %s\n", paths.definition)
	fmt.Fprintf(stdout, "created database %s\n", paths.database)
	fmt.Fprintf(stdout, "\naccess token:\n%s\n", token)
	fmt.Fprintln(stdout, "This token isn't shown again; `schematicx token reset` makes a new one.")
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

// createHome returns the access token so the caller can print it; the token must never reach the logger or an error.
func createHome(ctx context.Context, home string, repo config.Repo, logger *slog.Logger) (homePaths, string, error) {
	paths := homePaths{
		config:     filepath.Join(home, "config.yaml"),
		definition: filepath.Join(home, "definition"),
		database:   filepath.Join(home, "schematicx.db"),
	}
	logger.Debug("creating home", "home", home)
	if err := os.MkdirAll(home, 0o700); err != nil {
		return paths, "", fmt.Errorf("create home %s: %w", home, err)
	}
	if err := os.MkdirAll(paths.definition, 0o755); err != nil {
		return paths, "", fmt.Errorf("create definition folder %s: %w", paths.definition, err)
	}
	c := config.Config{
		Repos:           []config.Repo{repo},
		Definition:      paths.definition,
		Listen:          config.DefaultListen,
		SessionIdleDays: config.DefaultSessionIdleDays,
	}
	if err := config.Write(paths.config, c); err != nil {
		return paths, "", err
	}
	s, err := store.Open(ctx, paths.database)
	if err != nil {
		return paths, "", err
	}
	token, err := storeNewToken(ctx, s)
	if err != nil {
		return paths, "", errors.Join(err, s.Close())
	}
	logger.Debug("stored access token hash", "database", paths.database)
	if err := s.Close(); err != nil {
		return paths, "", fmt.Errorf("close database %s: %w", paths.database, err)
	}
	return paths, token, nil
}

func storeNewToken(ctx context.Context, s *store.Store) (string, error) {
	token, err := access.NewToken()
	if err != nil {
		return "", err
	}
	if err := s.SetAccessTokenHash(ctx, access.Hash(token), time.Now()); err != nil {
		return "", err
	}
	return token, nil
}
