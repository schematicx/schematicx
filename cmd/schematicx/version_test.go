package main

import (
	"runtime/debug"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func stampBuild(t *testing.T, stampedVersion, stampedCommit string, settings []debug.BuildSetting) {
	t.Helper()
	oldVersion, oldCommit, oldRead := version, commit, readBuildInfo
	t.Cleanup(func() { version, commit, readBuildInfo = oldVersion, oldCommit, oldRead })
	version, commit = stampedVersion, stampedCommit
	readBuildInfo = func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Settings: settings}, true
	}
}

func TestVersion_PrintsTheStampedVersionAndCommit(t *testing.T) {
	// Given a build stamped with v0.1.0 and commit abc123, whose build info names another commit
	stampBuild(t, "v0.1.0", "abc123", []debug.BuildSetting{{Key: "vcs.revision", Value: "fff999"}})

	// When running version
	code, stdout, stderr := runCommand("version")

	// Then it prints the stamped version and commit
	if diff := cmp.Diff([]any{0, "schematicx v0.1.0 (commit abc123)\n", ""}, []any{code, stdout, stderr}); diff != "" {
		t.Errorf("code, stdout, stderr (-want +got):\n%s", diff)
	}
}

func TestVersion_SaysBuiltFromSourceWithTheBuildInfosCommit(t *testing.T) {
	// Given an unstamped build from a modified checkout at commit 1a2b3c4
	stampBuild(t, "", "", []debug.BuildSetting{
		{Key: "vcs.revision", Value: "1a2b3c4"},
		{Key: "vcs.modified", Value: "true"},
	})

	// When running version
	code, stdout, stderr := runCommand("version")

	// Then it says it was built from source, with the commit and that it was modified
	want := []any{0, "schematicx built from source (commit 1a2b3c4, modified)\n", ""}
	if diff := cmp.Diff(want, []any{code, stdout, stderr}); diff != "" {
		t.Errorf("code, stdout, stderr (-want +got):\n%s", diff)
	}
}

func TestVersion_LeavesOutTheModifiedMarkForACleanCheckout(t *testing.T) {
	// Given an unstamped build from an unmodified checkout at commit 1a2b3c4
	stampBuild(t, "", "", []debug.BuildSetting{
		{Key: "vcs.revision", Value: "1a2b3c4"},
		{Key: "vcs.modified", Value: "false"},
	})

	// When running version
	_, stdout, _ := runCommand("version")

	// Then it names the commit without saying modified
	if diff := cmp.Diff("schematicx built from source (commit 1a2b3c4)\n", stdout); diff != "" {
		t.Errorf("stdout (-want +got):\n%s", diff)
	}
}

func TestVersion_PrintsNoCommitWhenTheBuildInfoHasNone(t *testing.T) {
	// Given an unstamped build whose build info has no vcs settings, as with go run
	stampBuild(t, "", "", nil)

	// When running version
	code, stdout, stderr := runCommand("version")

	// Then it says it was built from source and names no commit
	if diff := cmp.Diff([]any{0, "schematicx built from source\n", ""}, []any{code, stdout, stderr}); diff != "" {
		t.Errorf("code, stdout, stderr (-want +got):\n%s", diff)
	}
}

func TestVersion_RefusesAnExtraArgumentWithTheUsage(t *testing.T) {
	// Given a stamped build
	stampBuild(t, "v0.1.0", "abc123", nil)

	// When running version with an extra argument
	code, stdout, stderr := runCommand("version", "extra")

	// Then it returns 2 and prints the usage to stderr only
	if diff := cmp.Diff([]any{2, "", usage}, []any{code, stdout, stderr}); diff != "" {
		t.Errorf("code, stdout, stderr (-want +got):\n%s", diff)
	}
}

func TestUsage_ListsTheVersionCommand(t *testing.T) {
	// Given no command
	// When running schematicx
	code, _, stderr := runCommand()

	// Then the usage it prints lists version
	if code != 2 || !strings.Contains(stderr, "\n  version\n") {
		t.Errorf("code = %d, stderr = %q, want 2 and a line \"  version\"", code, stderr)
	}
}
