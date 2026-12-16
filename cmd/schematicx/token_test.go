package main

import (
	"bytes"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/access"
)

func TestTokenReset_StoresTheHashOfTheNewlyPrintedToken(t *testing.T) {
	// Given a home that init has set up
	home := t.TempDir()
	mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")
	hashBefore := storedTokenHash(t, home)

	// When resetting the token
	code, stdout, stderr := runCommand("token", "reset", "--home", home)

	// Then it prints a token once, whose hash replaced the one init stored
	if code != 0 {
		t.Fatalf("token reset = %d, stderr %q; want 0", code, stderr)
	}
	token := tokenLine.FindString(stdout)
	if token == "" {
		t.Fatalf("stdout %q holds no token line", stdout)
	}
	if !strings.Contains(stdout, "access token:\n"+token+"\n") || !strings.Contains(stdout, "isn't shown again") {
		t.Errorf("stdout %q does not print the token the way init does", stdout)
	}
	got := storedTokenHash(t, home)
	if got != access.Hash(token) {
		t.Errorf("stored hash %s, want the new token's %s", got, access.Hash(token))
	}
	if got == hashBefore {
		t.Errorf("stored hash unchanged from init's")
	}
}

func TestTokenReset_WritesTheTokenNowhereButStdout(t *testing.T) {
	// Given a home that init has set up, and a logger at debug level
	home := t.TempDir()
	mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")
	var out, errOut, logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	// When resetting the token
	code := run([]string{"token", "reset", "--home", home}, strings.NewReader(""), &out, &errOut, logger)

	// Then neither stderr nor the log holds the printed token
	if code != 0 {
		t.Fatalf("token reset = %d, stderr %q; want 0", code, errOut.String())
	}
	token := tokenLine.FindString(out.String())
	if token == "" {
		t.Fatalf("stdout %q holds no token line", out.String())
	}
	if strings.Contains(errOut.String(), token) || strings.Contains(logs.String(), token) {
		t.Errorf("the token reached stderr %q or the log %q", errOut.String(), logs.String())
	}
}

func TestTokenReset_RefusesAHomeWithoutConfigAndCreatesNoDatabase(t *testing.T) {
	// Given a home folder with no config.yaml
	home := t.TempDir()

	// When resetting the token
	code, stdout, stderr := runCommand("token", "reset", "--home", home)

	// Then it exits 1 naming schematicx init, prints no token and leaves no database
	if code != 1 {
		t.Errorf("token reset = %d, want 1", code)
	}
	if !strings.Contains(stderr, "schematicx init") {
		t.Errorf("stderr %q does not name schematicx init", stderr)
	}
	if tokenLine.MatchString(stdout) {
		t.Errorf("stdout %q holds a token", stdout)
	}
	if _, err := os.Stat(filepath.Join(home, "schematicx.db")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("database: err = %v, want it absent", err)
	}
}

func TestToken_WithoutAKnownSubcommandPrintsTheUsage(t *testing.T) {
	for _, args := range [][]string{{"token"}, {"token", "renew"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			// Given no home at all

			// When running token with no or an unknown subcommand
			code, _, stderr := runCommand(args...)

			// Then it exits 2 with the usage
			if code != 2 {
				t.Errorf("code = %d, want 2", code)
			}
			if !strings.Contains(stderr, "token reset [--home <dir>]") {
				t.Errorf("stderr %q is not the usage", stderr)
			}
		})
	}
}
