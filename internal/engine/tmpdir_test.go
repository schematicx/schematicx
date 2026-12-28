package engine_test

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// recordTmpdirs makes every fake claude append the TMPDIR it got to a file; the returned func reads them in order.
func recordTmpdirs(t *testing.T) func() []string {
	t.Helper()
	record := filepath.Join(t.TempDir(), "tmpdirs")
	t.Setenv(fakeclaude.EnvRecordTmpdir, record)
	return func() []string {
		data, err := os.ReadFile(record)
		if err != nil {
			return nil
		}
		return strings.Fields(string(data))
	}
}

// runTmpdir is the TMPDIR of G-1's latest run in f.
func runTmpdir(t *testing.T, f fixture) string {
	t.Helper()
	d := detail(t, f.store)
	if d.Run == nil {
		t.Fatal("G-1 has no run")
	}
	return filepath.Join(f.home, "tmp", strconv.FormatInt(d.Run.ID, 10))
}

func assertGone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat %s: %v, want it gone", path, err)
	}
}

func TestRun_GivesTwoRunsAtOnceTheirOwnTmpdirUnderHomeReadableByTheEngineOnly(t *testing.T) {
	// Given two work items, max_working 2, and a claude that records its TMPDIR and waits for a release file
	f := newFixture(t, "")
	_, err := f.store.InsertWorkItem(t.Context(), factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 8, Author: "octocat", CreatedAt: now.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Another", Body: "More.", Station: "implement", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("insert work item: %v", err)
	}
	f.engine.MaxWorking = 2
	f.engine.Interval = time.Hour
	tmpdirs := recordTmpdirs(t)
	release := filepath.Join(t.TempDir(), "release")
	fakeClaude(t, f.engine, "while [ ! -e '"+release+"' ]; do sleep 0.01; done")

	// When the engine runs both work items at once
	ctx, cancel := context.WithCancel(t.Context())
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		f.engine.Run(ctx)
	}()
	defer func() {
		cancel()
		<-ran
	}()
	waitFor(t, "two claudes running", func() bool { return len(tmpdirs()) == 2 })
	seen := tmpdirs()
	modes := make([]fs.FileMode, len(seen))
	for i, dir := range seen {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("stat the TMPDIR %s while its agent runs: %v", dir, err)
		}
		modes[i] = info.Mode().Perm()
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	// Then the two agents got different TMPDIRs, each directly under <home>/tmp with mode 0700
	if seen[0] == seen[1] {
		t.Errorf("both agents got TMPDIR %s, want one each", seen[0])
	}
	for i, dir := range seen {
		if filepath.Dir(dir) != filepath.Join(f.home, "tmp") {
			t.Errorf("TMPDIR %s, want it under %s", dir, filepath.Join(f.home, "tmp"))
		}
		if modes[i] != 0o700 {
			t.Errorf("TMPDIR %s has mode %o, want 700", dir, modes[i])
		}
	}
}

func TestRunOnce_AGoCommandOfTheAgentWritesItsWorkFolderUnderTheAgentsTmpdir(t *testing.T) {
	// Given an engine TMPDIR of its own, a tiny Go module, and a claude that records its TMPDIR and runs go build
	// -work on the module
	f := newFixture(t, "")
	engineTmp := t.TempDir()
	module := t.TempDir()
	if err := os.WriteFile(filepath.Join(module, "go.mod"), []byte("module tiny\n\ngo 1.21\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(module, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(t.TempDir(), "work")
	t.Setenv("TMPDIR", engineTmp)
	tmpdirs := recordTmpdirs(t)
	t.Setenv(fakeclaude.EnvRun, "cd '"+module+"' && GOTOOLCHAIN=local GOWORK=off GOFLAGS= go build -work -o /dev/null . 2> '"+
		work+"'")
	fakeClaude(t, f.engine, "")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then go's go-build work folder was under the agent's TMPDIR, not the engine's
	if d := detail(t, f.store); d.Run.Status != factory.RunDone {
		t.Fatalf("run = %+v, want done", d.Run)
	}
	out, err := os.ReadFile(work)
	if err != nil {
		t.Fatalf("go build did not run: %v", err)
	}
	folder, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "WORK=")
	if !ok {
		t.Fatalf("go build printed %q, want WORK=<folder>", out)
	}
	seen := tmpdirs()
	if len(seen) != 1 || filepath.Dir(folder) != seen[0] || !strings.HasPrefix(filepath.Base(folder), "go-build") {
		t.Errorf("go's work folder = %s, want a go-build folder in the agent's TMPDIR %v", folder, seen)
	}
	if strings.HasPrefix(folder, engineTmp+string(filepath.Separator)) {
		t.Errorf("go's work folder = %s, want it outside the engine's TMPDIR %s", folder, engineTmp)
	}
}

func TestRunOnce_GivesCodexTheRunsTmpdirExactlyOnce(t *testing.T) {
	// Given a codex station, a TMPDIR in the engine's environment and a codex that records its environment
	f := newFixture(t, "")
	codexStation(f, "")
	t.Setenv("TMPDIR", t.TempDir())
	called := fakeCodex(t, "finish_ok\ncat '"+testdataPath(t, "codex/success.jsonl")+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then codex's environment holds one TMPDIR, the run's folder
	var got []string
	for _, kv := range called().env {
		if strings.HasPrefix(kv, "TMPDIR=") {
			got = append(got, kv)
		}
	}
	want := "TMPDIR=" + runTmpdir(t, f)
	if len(got) != 1 || got[0] != want {
		t.Errorf("codex's TMPDIR entries = %q, want only %q", got, want)
	}
}

func TestRunOnce_RemovesTheTmpdirWhenTheRunEnds(t *testing.T) {
	tests := []struct {
		name      string
		timeLimit time.Duration
		script    string
		want      factory.Status
	}{
		{name: "Done", script: `touch "$TMPDIR/scratch"`, want: factory.RunDone},
		{name: "Failed", script: `touch "$TMPDIR/scratch"; exit 3`, want: factory.RunFailed},
		{
			name: "PastItsTimeLimit", timeLimit: time.Second, script: `touch "$TMPDIR/scratch"; exec sleep 30`,
			want: factory.RunFailed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a claude that writes a file into its TMPDIR, then runs the case's script
			f := newFixture(t, "")
			if tt.timeLimit > 0 {
				f.engine.Definition.Current().Factories[0].Stations[0].TimeLimit = tt.timeLimit
			}
			fakeClaude(t, f.engine, tt.script)

			// When the engine runs once
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then the run ended with the case's status and its TMPDIR is gone
			if d := detail(t, f.store); d.Run.Status != tt.want {
				t.Fatalf("run = %+v, want %s", d.Run, tt.want)
			}
			assertGone(t, runTmpdir(t, f))
		})
	}
}

func TestRunOnce_RemovesATmpdirHoldingAReadOnlyTreeTheAgentMade(t *testing.T) {
	// Given a claude that makes a tree like Go's module cache in its TMPDIR: a file 0444 inside folders 0555
	f := newFixture(t, "")
	writableOnCleanup(t, f.home)
	fakeClaude(t, f.engine, `mkdir -p "$TMPDIR/gomodcache/mod@v1"; echo module > "$TMPDIR/gomodcache/mod@v1/go.mod"
chmod 444 "$TMPDIR/gomodcache/mod@v1/go.mod"; chmod 555 "$TMPDIR/gomodcache/mod@v1" "$TMPDIR/gomodcache"`)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done and its TMPDIR is gone
	if d := detail(t, f.store); d.Run.Status != factory.RunDone {
		t.Fatalf("run = %+v, want done", d.Run)
	}
	assertGone(t, runTmpdir(t, f))
}

func TestStopRun_RemovesTheRunsTmpdir(t *testing.T) {
	// Given G-1 whose agent wrote a file into its TMPDIR and hangs
	f := newFixture(t, "")
	ran := startHangingRun(t, f, `touch "$TMPDIR/scratch"`)
	runID := detail(t, f.store).Run.ID
	tmpdir := runTmpdir(t, f)

	// When the run is stopped
	if err := f.engine.StopRun(t.Context(), runID, "It loops", stopHistoryEntry("It loops")); err != nil {
		t.Fatalf("StopRun: %v", err)
	}
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is failed and its TMPDIR is gone
	if d := detail(t, f.store); d.Run.Status != factory.RunFailed {
		t.Errorf("run = %+v, want failed", d.Run)
	}
	assertGone(t, tmpdir)
}

func TestAskPerson_RemovesTheTmpdirOfTheParkedRunAndKeepsItsWorktree(t *testing.T) {
	// Given a station listing ask_person and a claude that writes a file into its TMPDIR and asks the person
	f := newFixture(t, "")
	withAskPerson(f)
	askingClaude(t, f.engine, `touch "$TMPDIR/scratch"`+"\ntool ask_person '"+`{"question":"Which colour?"}`+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run waits, its TMPDIR is gone and its worktree is still there
	if d := detail(t, f.store); d.Run.Status != factory.RunWaiting {
		t.Fatalf("run = %+v, want waiting", d.Run)
	}
	assertGone(t, runTmpdir(t, f))
	if _, err := os.Stat(filepath.Join(f.home, "worktrees", "G-1")); err != nil {
		t.Errorf("worktree: %v, want it kept", err)
	}
}

func TestRunOnce_LogsATmpdirItCannotRemoveAndEndsTheRunDoneAsWithout(t *testing.T) {
	// Given a claude that writes a file into its TMPDIR, a filesystem refusing to remove it, and an engine and its work
	// logging to a buffer
	f := newFixture(t, "")
	var logs bytes.Buffer
	f.engine.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	workOf(t, f.engine).Logger = f.engine.Logger
	failEveryTmpRemoval(t, f.engine, errors.New("device busy"))
	fakeClaude(t, f.engine, `touch "$TMPDIR/scratch"`)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done with no failure reason, and the failed removal is logged with the folder's path
	if d := detail(t, f.store); d.Run.Status != factory.RunDone || d.Run.FailureReason != "" {
		t.Errorf("run = %+v, want done with no failure reason", d.Run)
	}
	tmpdir := runTmpdir(t, f)
	logged := logs.String()
	if !strings.Contains(logged, `level=ERROR msg="remove run temporary folder"`) ||
		!strings.Contains(logged, "path="+tmpdir+" ") {
		t.Errorf("logs = %s, want the failed removal of %s", logged, tmpdir)
	}
}

func TestRunOnce_NodeStartedByTheAgentUsesTheAgentsTmpdir(t *testing.T) {
	// Given node on PATH and a claude that records its TMPDIR and has node print os.tmpdir()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on PATH")
	}
	f := newFixture(t, "")
	t.Setenv("TMPDIR", t.TempDir())
	tmpdirs := recordTmpdirs(t)
	printed := filepath.Join(t.TempDir(), "printed")
	t.Setenv(fakeclaude.EnvRun, `node -e 'console.log(require("os").tmpdir())' > '`+printed+`'`)
	fakeClaude(t, f.engine, "")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then node's temporary folder is the agent's TMPDIR
	seen := tmpdirs()
	if got := strings.TrimSpace(readFile(t, printed)); len(seen) != 1 || got != seen[0] {
		t.Errorf("node's tmpdir = %q, want the agent's TMPDIR %v", got, seen)
	}
}

func TestRunOnce_FailsTheRunAndLeavesTheTargetWhenHomesTmpIsALink(t *testing.T) {
	// Given <home>/tmp a link to an outside folder holding a file, and a claude that would finish
	f := newFixture(t, "")
	outside := t.TempDir()
	mustWrite(t, filepath.Join(outside, "keep"), "keep")
	if err := os.Symlink(outside, filepath.Join(f.home, "tmp")); err != nil {
		t.Fatal(err)
	}
	fakeClaude(t, f.engine, "finish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed for its temporary folder, and the outside folder holds only its file
	if d := detail(t, f.store); d.Run.Status != factory.RunFailed ||
		!strings.Contains(d.Run.FailureReason, "temporary folder") {
		t.Errorf("run = %+v, want failed for its temporary folder", d.Run)
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 1 || entries[0].Name() != "keep" {
		t.Errorf("outside folder = %v, %v, want only keep", entries, err)
	}
	assertContent(t, filepath.Join(outside, "keep"), "keep")
}
