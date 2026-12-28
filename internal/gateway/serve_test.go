package gateway_test

import (
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/gateway"
)

func TestHandler_AcceptsAPushToTheRunsPlace(t *testing.T) {
	t.Parallel()

	// Given a gateway and a runner's clone with a new commit
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.Config{})
	head := commit(t, work, "work")

	// When run 7 hands the commit in with its key
	out, err := pushAs(t, work, url, 7, g.RunKey(7), head, "refs/runs/7/turn-1")
	// Then the copy has it at the run's place
	if err != nil {
		t.Fatalf("push: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(gitIn(t, copyOf(copies), "rev-parse", "refs/runs/7/turn-1")); got != head {
		t.Errorf("refs/runs/7/turn-1 = %s, want %s", got, head)
	}
}

func TestHandler_AcceptsAPushWithTheRunAuthorization(t *testing.T) {
	t.Parallel()

	// Given a gateway and a runner's clone with a new commit
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.Config{})
	head := commit(t, work, "work")

	// When run 7 hands the commit in with its RunAuthorization as the Authorization header
	out, err := gitTry(t, work, "-c", "http.extraHeader=Authorization: "+g.RunAuthorization(7),
		"push", url, head+":refs/runs/7/turn-1")
	// Then the copy has it at the run's place
	if err != nil {
		t.Fatalf("push: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(gitIn(t, copyOf(copies), "rev-parse", "refs/runs/7/turn-1")); got != head {
		t.Errorf("refs/runs/7/turn-1 = %s, want %s", got, head)
	}
}

func TestHandler_RefusesAPushWithAnotherRunsAuthorization(t *testing.T) {
	t.Parallel()

	// Given a gateway and a runner's clone with a new commit
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.Config{})
	handIn(t, g, work, url, 1, commit(t, work, "handed in"))
	head := commit(t, work, "next")
	before := refsOf(t, copyOf(copies))

	// When run 8's authorization is sent for a push to run 7's place
	out, err := gitTry(t, work, "-c", "http.extraHeader=Authorization: "+g.RunAuthorization(8),
		"push", url, head+":refs/runs/7/turn-1")

	// Then the push is answered 403 and the copy's refs are as they were
	if err == nil || !strings.Contains(out, "403") {
		t.Errorf("push = %v\n%s, want it answered 403", err, out)
	}
	if after := refsOf(t, copyOf(copies)); after != before {
		t.Errorf("the copy's refs changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func TestHandler_RefusesAPushOutsideTheRunsPlaceAndChangesNoRef(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		run  int64
		key  func(g *gateway.Gateway) string
		src  string
		dst  string
	}{
		{name: "main", run: 1, dst: "refs/heads/main"},
		{name: "a work item's branch", run: 1, dst: "refs/heads/" + branch},
		{name: "another run's place with this run's key", run: 1, dst: "refs/runs/2/work"},
		{name: "this run's key sent as another run's", run: 2, dst: "refs/runs/2/work"},
		{name: "a wrong key", run: 1, key: func(*gateway.Gateway) string { return "0123abcd" }, dst: "refs/runs/1/other"},
		{name: "no key", run: 1, key: func(*gateway.Gateway) string { return "" }, dst: "refs/runs/1/other"},
		{name: "a deletion of the run's own ref", run: 1, src: "-", dst: "refs/runs/1/work"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given a copy that holds a commit run 1 handed in, and a new commit in the runner's clone
			gh, work := newGitHub(t)
			g, copies, url := localGateway(t, gh, gateway.Config{})
			handIn(t, g, work, url, 1, commit(t, work, "handed in"))
			head := commit(t, work, "next")
			before := refsOf(t, copyOf(copies))
			key := g.RunKey(1)
			if tt.key != nil {
				key = tt.key(g)
			}
			src := head
			if tt.src == "-" {
				src = ""
			}

			// When the runner pushes it
			out, err := pushAs(t, work, url, tt.run, key, src, tt.dst)

			// Then the push is answered 403 and the copy's refs are as they were
			if err == nil || !strings.Contains(out, "403") {
				t.Errorf("push = %v\n%s, want it answered 403", err, out)
			}
			if after := refsOf(t, copyOf(copies)); after != before {
				t.Errorf("the copy's refs changed:\nbefore:\n%s\nafter:\n%s", before, after)
			}
		})
	}
}

const hook = "#!/bin/sh\ntouch \"${GIT_DIR:-.}/hooked-$(basename \"$0\")\"\n"

var hookNames = []string{
	"pre-receive", "update", "post-receive", "post-update", "reference-transaction", "push-to-checkout", "pre-push",
}

func writeHooks(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range hookNames {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(hook), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func hookedFiles(t *testing.T, roots ...string) []string {
	t.Helper()
	var found []string
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
			if err == nil && strings.HasPrefix(filepath.Base(path), "hooked-") {
				found = append(found, path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return found
}

func TestHandler_RunsNoHookOfTheRunnerTheRepoOrTheCopy(t *testing.T) {
	t.Parallel()

	// Given a runner's clone with hooks committed in .githooks and set as core.hooksPath, and hooks in the copy
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.Config{})
	gitIn(t, t.TempDir(), "ls-remote", url)
	writeHooks(t, filepath.Join(copyOf(copies), "hooks"))
	writeHooks(t, filepath.Join(work, ".githooks"))
	gitIn(t, work, "config", "core.hooksPath", ".githooks")
	gitIn(t, work, "checkout", "--quiet", "-b", branch)
	gitIn(t, work, "add", ".githooks")
	head := commit(t, work, "add hooks")

	// When the run hands the commit in and the gateway pushes it to GitHub
	handIn(t, g, work, url, 1, head)
	if err := g.Push(t.Context(), repo, 1, ref, branch, head); err != nil {
		t.Fatalf("Push() = %v", err)
	}

	// Then no hook wrote a file on the gateway's side or GitHub's
	if found := hookedFiles(t, copies, gh.root); len(found) != 0 {
		t.Errorf("hooks ran: %v", found)
	}
}

func TestHandler_RefusesAnObjectThatFailsFsck(t *testing.T) {
	t.Parallel()

	// Given a runner's clone with a commit whose committer date is not a date
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.Config{})
	gitIn(t, t.TempDir(), "ls-remote", url)
	tree := strings.TrimSpace(gitIn(t, work, "rev-parse", "HEAD^{tree}"))
	bad := filepath.Join(t.TempDir(), "commit")
	content := "tree " + tree + "\nauthor A <a@example.com> 1 +0000\ncommitter C <c@example.com> soon +0000\n\nbad\n"
	if err := os.WriteFile(bad, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	head := strings.TrimSpace(gitIn(t, work, "hash-object", "-t", "commit", "--literally", "-w", bad))
	before := refsOf(t, copyOf(copies))

	// When the run hands it in
	out, err := pushAs(t, work, url, 1, g.RunKey(1), head, "refs/runs/1/work")

	// Then the push is refused and the copy's refs are as they were
	if err == nil {
		t.Errorf("push succeeded, want it refused:\n%s", out)
	}
	if after := refsOf(t, copyOf(copies)); after != before {
		t.Errorf("the copy's refs changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// noisyCommit commits size bytes that do not compress in clone and returns the commit.
func noisyCommit(t *testing.T, clone string, size int) string {
	t.Helper()
	noise := make([]byte, size)
	random := rand.NewChaCha8([32]byte{1})
	_, _ = random.Read(noise)
	if err := os.WriteFile(filepath.Join(clone, "noise"), noise, 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, clone, "add", "noise")
	return commit(t, clone, "noise")
}

func TestHandler_AcceptsAPushLargerThanGitsPostBuffer(t *testing.T) {
	t.Parallel()

	// Given a runner's clone with a commit of 4 MiB that does not compress, which git sends chunked
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.Config{})
	head := noisyCommit(t, work, 4<<20)

	// When the run hands it in
	out, err := pushAs(t, work, url, 1, g.RunKey(1), head, "refs/runs/1/work")
	// Then the copy has it at the run's place
	if err != nil {
		t.Fatalf("push: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(gitIn(t, copyOf(copies), "rev-parse", "refs/runs/1/work")); got != head {
		t.Errorf("refs/runs/1/work = %s, want %s", got, head)
	}
}

func TestHandler_RefusesAPackAboveTheLimit(t *testing.T) {
	t.Parallel()

	// Given a gateway that takes packs of up to 64 KiB, and a runner's clone with a commit of 4 MiB that does not
	// compress
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.Config{MaxPushSize: 64 << 10})
	gitIn(t, t.TempDir(), "ls-remote", url)
	head := noisyCommit(t, work, 4<<20)
	before := refsOf(t, copyOf(copies))

	// When the run hands it in
	out, err := pushAs(t, work, url, 1, g.RunKey(1), head, "refs/runs/1/work")

	// Then the push is refused and the copy's refs are as they were
	if err == nil {
		t.Errorf("push succeeded, want it refused:\n%s", out)
	}
	if after := refsOf(t, copyOf(copies)); after != before {
		t.Errorf("the copy's refs changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}
