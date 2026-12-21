package run_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/workitem"
)

var errDiskFull = errors.New("disk full")

// failingEndOnce is a faultStore setup whose EndRunWithHistory fails the first time with errDiskFull.
func failingEndOnce(fs *faultStore) {
	var calls atomic.Int32
	fs.endRunWithHistory = func(ctx context.Context, runID int64, last run.Entry, status run.Status, reason string,
		finish run.Finish, at time.Time, history *workitem.HistoryEntry,
	) (int64, int64, error) {
		if calls.Add(1) == 1 {
			return 0, 0, errDiskFull
		}
		return fs.Store.EndRunWithHistory(ctx, runID, last, status, reason, finish, at, history)
	}
}

// startHangingRun starts RunOnce in the background with a claude that runs script, then hangs, and returns once
// claude has run script; the returned channel gets RunOnce's error.
func startHangingRun(t *testing.T, f fixture, script string) <-chan error {
	t.Helper()
	started := filepath.Join(t.TempDir(), "started")
	if out, err := exec.CommandContext(t.Context(), "mkfifo", started).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v\n%s", err, out)
	}
	fakeClaudeScript(t, script+"\necho started > '"+started+"'\nexec sleep 60")
	ran := make(chan error, 1)
	go func() { ran <- f.runner.RunOnce(t.Context()) }()
	if _, err := os.ReadFile(started); err != nil {
		t.Fatalf("wait for claude to start: %v", err)
	}
	return ran
}

func stopHistoryEntry(reason string) *workitem.HistoryEntry {
	return &workitem.HistoryEntry{At: now, Connection: "My laptop", Action: workitem.ActionStoppedRun, Reason: reason}
}

func TestStopRun_ReportsTheStoresErrorWhenStoringTheStoppedRunFails(t *testing.T) {
	// Given G-1 whose agent is running, and a store whose first EndRunWithHistory fails
	f := newFaultFixture(t, failingEndOnce)
	ran := startHangingRun(t, f, "")
	runID := detail(t, f.store).Run.ID

	// When the run is stopped
	err := f.runner.StopRun(t.Context(), runID, "It loops", stopHistoryEntry("It loops"))
	ranErr := <-ran

	// Then StopRun answers the store's error, not that the run ended first
	if !errors.Is(err, errDiskFull) || errors.Is(err, run.ErrEndedFirst) {
		t.Errorf("StopRun = %v, want an error wrapping %v and not ErrEndedFirst", err, errDiskFull)
	}
	if !errors.Is(ranErr, errDiskFull) {
		t.Errorf("RunOnce = %v, want the store's error", ranErr)
	}
}

func TestStopRun_EndsARunWhoseStoppedEndFailedToStoreOnTheNextStopAndLetsItBeRetried(t *testing.T) {
	// Given G-1 whose run was stopped while the store failed to end it, so it is still running
	f := newFaultFixture(t, failingEndOnce)
	ran := startHangingRun(t, f, "")
	runID := detail(t, f.store).Run.ID
	_ = f.runner.StopRun(t.Context(), runID, "It loops", stopHistoryEntry("It loops"))
	if err := <-ran; !errors.Is(err, errDiskFull) {
		t.Fatalf("RunOnce = %v, want the store's error", err)
	}
	if d := detail(t, f.store); d.Run.Status != run.Running {
		t.Fatalf("run = %s, want still running after the failed end", d.Run.Status)
	}

	// When the store works again and the run is stopped a second time
	stopErr := f.runner.StopRun(t.Context(), runID, "Still loops", stopHistoryEntry("Still loops"))

	// Then the run ended failed with the second stop's reason, its history is recorded, and a retry is accepted
	if stopErr != nil {
		t.Fatalf("second StopRun: %v", stopErr)
	}
	if d := detail(t, f.store); d.Run.Status != run.Failed || d.Run.FailureReason != "Still loops" {
		t.Errorf("run = %s %q, want failed %q", d.Run.Status, d.Run.FailureReason, "Still loops")
	}
	history, err := f.store.WorkItemHistory(t.Context(), "G", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 || history[0].Reason != "Still loops" {
		t.Errorf("history = %+v, want the second stop's entry only", history)
	}
	if err := f.runner.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Errorf("Retry = %v, want it accepted", err)
	}
}

func TestStopRun_AnswersEndedFirstForARunWhoseAgentFinishedBeforeTheStop(t *testing.T) {
	// Given G-1 whose agent has called finish and is still running
	f := newFixture(t, "")
	ran := startHangingRun(t, f, "finish_ok")
	runID := detail(t, f.store).Run.ID

	// When the run is stopped
	err := f.runner.StopRun(t.Context(), runID, "It looks stuck", nil)
	if ranErr := <-ran; ranErr != nil {
		t.Fatalf("RunOnce: %v", ranErr)
	}

	// Then StopRun answers that the run ended first
	if !errors.Is(err, run.ErrEndedFirst) {
		t.Errorf("StopRun = %v, want ErrEndedFirst", err)
	}
}
