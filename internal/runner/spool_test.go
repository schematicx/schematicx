package runner_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/runner"
)

// heldFiles are the names of the files under dir, relative to it, or none when dir does not exist.
func heldFiles(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return err
			}
			names = append(names, rel)
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return names
}

func TestLocal_HoldsUnconfirmedReportsAsFilesUntilTheEngineStoresThem(t *testing.T) {
	// Given job 1 whose claude prints three lines, then waits to be released, an engine that cannot be reached, and a
	// local runner holding its reports in a folder of its own
	dir := t.TempDir()
	started, release := filepath.Join(dir, "started"), filepath.Join(dir, "release")
	held := filepath.Join(t.TempDir(), "held")
	jobs := &awayJobs{req: runner.TurnRequest{RunID: 1, Ref: "G-1", Provider: "claude", Prompt: "Go."}, away: true}
	local := &runner.Local{
		Jobs: jobs, Work: gatedClaude(t, started, release), HeldReports: held, ReportRetry: 10 * time.Millisecond,
	}
	ran := make(chan error, 1)
	go func() { ran <- local.Run(t.Context()) }()
	waitForFile(t, started)

	// When the three reports are made while the engine is away
	waitUntil(t, "three reports held", func() bool { return len(heldFiles(t, held)) >= 3 })

	// Then they are held as numbered files under the job's id, and gone once the engine stored them
	if diff := cmp.Diff([]string{"1/1.json", "1/2.json", "1/3.json"}, heldFiles(t, held)); diff != "" {
		t.Errorf("held files (-want +got):\n%s", diff)
	}
	jobs.back()
	waitUntil(t, "the held reports dropped", func() bool { return len(heldFiles(t, held)) == 0 })
	writeFile(t, release, "")
	if err := <-ran; err != nil {
		t.Fatalf("Run: %v", err)
	}
	if files := heldFiles(t, held); len(files) != 0 {
		t.Errorf("held files after the turn = %v, want none", files)
	}
}

func TestLocal_StopsTheTurnAndLogsItWhenMoreReportsAreUnconfirmedThanItsLimit(t *testing.T) {
	// Given a job whose claude prints three lines, then waits 20 s before saying two, an engine that cannot be
	// reached, and a local runner that holds at most 2 reports
	var logs strings.Builder
	var logsMu sync.Mutex
	logger := slog.New(slog.NewTextHandler(lockedWriter{w: &logs, mu: &logsMu}, nil))
	jobs := &awayJobs{req: runner.TurnRequest{RunID: 1, Ref: "G-1", Provider: "claude", Prompt: "Go."}, away: true}
	local := &runner.Local{
		Jobs: jobs, Work: pausingClaude(t), MaxHeldReports: 2, ReportRetry: 10 * time.Millisecond, Logger: logger,
	}
	began := time.Now()
	ran := make(chan error, 1)
	go func() { ran <- local.Run(t.Context()) }()

	// When the third report is held, and the engine answers again
	waitUntil(t, "the stop logged", func() bool {
		logsMu.Lock()
		defer logsMu.Unlock()
		return strings.Contains(logs.String(), "more reports are unconfirmed than the runner holds; stopping the turn")
	})
	jobs.back()

	// Then the turn was stopped before claude said two, well inside its 20 s pause, and no report was dropped
	if err := <-ran; err != nil {
		t.Fatalf("Run: %v", err)
	}
	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("Run took %s, want the turn stopped well before claude's pause ended", took)
	}
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if diff := cmp.Diff([]string{"one"}, jobs.texts); diff != "" {
		t.Errorf("stored texts (-want +got):\n%s", diff)
	}
	if jobs.end == nil || jobs.endNumber != 4 {
		t.Errorf("end = %+v as report %d, want the end as report 4 after the three held", jobs.end, jobs.endNumber)
	}
}

func TestLocal_HoldsNoReportThatComesAfterItStoppedTheTurnAtItsLimit(t *testing.T) {
	// Given a job whose claude prints 200 texts at once, an engine that cannot be reached, and a local runner that
	// holds at most 2 reports
	texts := make([]string, 200)
	for i := range texts {
		texts[i] = "more"
	}
	jobs := &awayJobs{req: runner.TurnRequest{RunID: 1, Ref: "G-1", Provider: "claude", Prompt: "Go."}, away: true}
	var logs strings.Builder
	var logsMu sync.Mutex
	logger := slog.New(slog.NewTextHandler(lockedWriter{w: &logs, mu: &logsMu}, nil))
	local := &runner.Local{
		Jobs: jobs, Work: claudeRunning(t, "cat <<'EOF'\n"+claudeSaying(texts...)+"EOF\n"), MaxHeldReports: 2,
		ReportRetry: 10 * time.Millisecond, Logger: logger,
	}
	ran := make(chan error, 1)
	go func() { ran <- local.Run(t.Context()) }()

	// When the limit is passed, and the engine answers again
	waitUntil(t, "the stop logged", func() bool {
		logsMu.Lock()
		defer logsMu.Unlock()
		return strings.Contains(logs.String(), "more reports are unconfirmed than the runner holds; stopping the turn")
	})
	jobs.back()
	if err := <-ran; err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Then only the three reports up to the stop were held, followed by the turn's end
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if jobs.end == nil || jobs.endNumber != 4 {
		t.Errorf("end = %+v as report %d, want the end as report 4 after the three held", jobs.end, jobs.endNumber)
	}
}
