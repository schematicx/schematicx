package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"

	"github.com/schematicx/schematicx/internal/config"
)

// tokenReset replaces the home's access token: it stores the hash of a new token, ends every session so each browser
// signed in with the old token is signed out, and prints the new token once with a sign-in link for the config's
// listen address. It returns 1 when the home has no config.yaml, it does not load, or anything else fails.
func tokenReset(flagHome string, stdout, stderr io.Writer, logger *slog.Logger) int {
	home, err := resolveHome(flagHome)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	existing, err := homeExists(home)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if !existing {
		fmt.Fprintf(stderr, "home %s is not set up; run `schematicx init` first\n", home)
		return 1
	}
	cfg, err := config.Load(filepath.Join(home, "config.yaml"))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	token, err := replaceToken(context.Background(), filepath.Join(home, "schematicx.db"), logger)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintln(stdout, "replaced the access token and ended every session")
	printToken(stdout, token, cfg.Listen)
	return 0
}
