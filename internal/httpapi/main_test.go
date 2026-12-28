package httpapi_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
)

func TestMain(m *testing.M) {
	fakeclaude.Main()
	if err := ceilGitAtTempDir(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// ceilGitAtTempDir keeps git from finding a work tree around the temp dir, such as a worktree-local TMPDIR.
// It is set once here because parallel tests may not change the environment.
func ceilGitAtTempDir() error {
	root, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return fmt.Errorf("resolve temp dir: %w", err)
	}
	ceiling := root
	if existing := os.Getenv("GIT_CEILING_DIRECTORIES"); existing != "" {
		ceiling = existing + string(os.PathListSeparator) + root
	}
	if err := os.Setenv("GIT_CEILING_DIRECTORIES", ceiling); err != nil {
		return fmt.Errorf("set GIT_CEILING_DIRECTORIES: %w", err)
	}
	return nil
}
