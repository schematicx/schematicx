package main

import (
	"bytes"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
)

func runCommand(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	code = run(args, &out, &errOut, logger)
	return code, out.String(), errOut.String()
}

func TestCheck_PrintsOkForAFolderThatReads(t *testing.T) {
	// Given the minimal example folder
	dir := filepath.Join("..", "..", "examples", "minimal")

	// When checking it
	code, stdout, _ := runCommand("check", dir)

	// Then it prints ok with the folder and exits 0
	if code != 0 || stdout != "ok "+dir+"\n" {
		t.Errorf("check = %d, %q; want 0, %q", code, stdout, "ok "+dir+"\n")
	}
}

func TestCheck_FailsNamingAFolderThatDoesNotExist(t *testing.T) {
	// Given a folder that does not exist
	dir := filepath.Join(t.TempDir(), "does-not-exist")

	// When checking it
	code, _, stderr := runCommand("check", dir)

	// Then it names the folder on stderr and exits 1
	if code != 1 || !strings.Contains(stderr, dir) {
		t.Errorf("check = %d, stderr %q; want 1 and the folder named", code, stderr)
	}
}

func TestRun_PrintsUsageForAnUnknownSubcommand(t *testing.T) {
	// Given an unknown subcommand
	args := []string{"frobnicate"}

	// When running it
	code, _, stderr := runCommand(args...)

	// Then it prints usage and exits 2
	if code != 2 || !strings.Contains(stderr, "usage:") {
		t.Errorf("run = %d, stderr %q; want 2 and usage", code, stderr)
	}
}

func TestRun_PrintsUsageWithoutASubcommand(t *testing.T) {
	// Given no arguments
	var args []string

	// When running
	code, _, stderr := runCommand(args...)

	// Then it prints usage and exits 2
	if code != 2 || !strings.Contains(stderr, "usage:") {
		t.Errorf("run = %d, stderr %q; want 2 and usage", code, stderr)
	}
}
