package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/store"
)

type initOptions struct {
	home   string
	repo   string
	github string
	yes    bool
}

var githubSlug = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$`)

// initHome creates the home: config.yaml naming the repository and the definition folder, the definition folder and
// the migrated database. It returns 2 for a missing or malformed flag and 1 when anything else fails.
func initHome(opts initOptions, stdout, stderr io.Writer, logger *slog.Logger) int {
	if !githubSlug.MatchString(opts.github) {
		fmt.Fprintf(stderr, "--github %q: want the GitHub repository as owner/repo\n", opts.github)
		return 2
	}
	repo, err := repoDir(opts.repo)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	home, err := resolveHome(opts.home)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	paths, err := createHome(context.Background(), home, config.Repo{Path: repo, GitHub: opts.github}, logger)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "created home %s\n", home)
	fmt.Fprintf(stdout, "wrote config %s\n", paths.config)
	fmt.Fprintf(stdout, "created definition folder %s\n", paths.definition)
	fmt.Fprintf(stdout, "created database %s\n", paths.database)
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

type homePaths struct {
	config     string
	definition string
	database   string
}

func createHome(ctx context.Context, home string, repo config.Repo, logger *slog.Logger) (homePaths, error) {
	paths := homePaths{
		config:     filepath.Join(home, "config.yaml"),
		definition: filepath.Join(home, "definition"),
		database:   filepath.Join(home, "schematicx.db"),
	}
	logger.Debug("creating home", "home", home)
	if err := os.MkdirAll(home, 0o700); err != nil {
		return paths, fmt.Errorf("create home %s: %w", home, err)
	}
	if err := os.MkdirAll(paths.definition, 0o755); err != nil {
		return paths, fmt.Errorf("create definition folder %s: %w", paths.definition, err)
	}
	c := config.Config{
		Repos:           []config.Repo{repo},
		Definition:      paths.definition,
		Listen:          config.DefaultListen,
		SessionIdleDays: config.DefaultSessionIdleDays,
	}
	if err := config.Write(paths.config, c); err != nil {
		return paths, err
	}
	s, err := store.Open(ctx, paths.database)
	if err != nil {
		return paths, err
	}
	if err := s.Close(); err != nil {
		return paths, fmt.Errorf("close database %s: %w", paths.database, err)
	}
	return paths, nil
}
