package engine_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/factory"
)

var errDiskFull = errors.New("disk full")

// failingEndOnce is a faultStore setup whose EndRunWithHistory fails the first time with errDiskFull.
func failingEndOnce(fs *faultStore) {
	var calls atomic.Int32
	fs.endRunWithHistory = func(ctx context.Context, runID int64, last factory.Entry, status factory.Status, reason string,
		finish factory.Finish, at time.Time, history *factory.HistoryEntry,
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
	fakeClaudeScript(t, f.engine, script+"\necho started > '"+started+"'\nexec sleep 60")
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(t.Context()) }()
	if _, err := os.ReadFile(started); err != nil {
		t.Fatalf("wait for claude to start: %v", err)
	}
	return ran
}

func stopHistoryEntry(reason string) *factory.HistoryEntry {
	return &factory.HistoryEntry{At: now, Connection: "My laptop", Action: factory.ActionStoppedRun, Reason: reason}
}

func TestStopRun_ReportsTheStoresErrorWhenStoringTheStoppedRunFails(t *testing.T) {
	t.Parallel()

	// Given G-1 whose agent is running, and a store whose first EndRunWithHistory fails
	f := newFaultFixture(t, failingEndOnce)
	ran := startHangingRun(t, f, "")
	runID := detail(t, f.store).Run.ID

	// When the run is stopped
	err := f.engine.StopRun(t.Context(), runID, "It loops", stopHistoryEntry("It loops"))
	ranErr := <-ran

	// Then StopRun answers the store's error, not that the run ended first
	if !errors.Is(err, errDiskFull) || errors.Is(err, engine.ErrEndedFirst) {
		t.Errorf("StopRun = %v, want an error wrapping %v and not ErrEndedFirst", err, errDiskFull)
	}
	if !errors.Is(ranErr, errDiskFull) {
		t.Errorf("RunOnce = %v, want the store's error", ranErr)
	}
}

func TestStopRun_EndsARunWhoseStoppedEndFailedToStoreOnTheNextStopAndLetsItBeRetried(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run was stopped while the store failed to end it, so it is still running
	f := newFaultFixture(t, failingEndOnce)
	ran := startHangingRun(t, f, "")
	runID := detail(t, f.store).Run.ID
	_ = f.engine.StopRun(t.Context(), runID, "It loops", stopHistoryEntry("It loops"))
	if err := <-ran; !errors.Is(err, errDiskFull) {
		t.Fatalf("RunOnce = %v, want the store's error", err)
	}
	if d := detail(t, f.store); d.Run.Status != factory.RunRunning {
		t.Fatalf("run = %s, want still running after the failed end", d.Run.Status)
	}

	// When the store works again and the run is stopped a second time
	stopErr := f.engine.StopRun(t.Context(), runID, "Still loops", stopHistoryEntry("Still loops"))

	// Then the run ended failed with the second stop's reason, its history is recorded, and a retry is accepted
	if stopErr != nil {
		t.Fatalf("second StopRun: %v", stopErr)
	}
	if d := detail(t, f.store); d.Run.Status != factory.RunFailed || d.Run.FailureReason != "Still loops" {
		t.Errorf("run = %s %q, want failed %q", d.Run.Status, d.Run.FailureReason, "Still loops")
	}
	history, err := f.store.WorkItemHistory(t.Context(), "G", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 || history[0].Reason != "Still loops" {
		t.Errorf("history = %+v, want the second stop's entry only", history)
	}
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Errorf("Retry = %v, want it accepted", err)
	}
}

func TestStopRun_AnswersEndedFirstForARunWhoseAgentFinishedBeforeTheStop(t *testing.T) {
	t.Parallel()

	// Given G-1 whose agent has called finish and is still running
	f := newFixture(t, "")
	ran := startHangingRun(t, f, "finish_ok")
	runID := detail(t, f.store).Run.ID

	// When the run is stopped
	err := f.engine.StopRun(t.Context(), runID, "It looks stuck", nil)
	if ranErr := <-ran; ranErr != nil {
		t.Fatalf("RunOnce: %v", ranErr)
	}

	// Then StopRun answers that the run ended first
	if !errors.Is(err, engine.ErrEndedFirst) {
		t.Errorf("StopRun = %v, want ErrEndedFirst", err)
	}
}

func TestStopRun_EndsTheRunFailedWithTheStopsReasonWhenItLandsBeforeTheAgentsCommandStarts(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run is stopped once its worktree is added and before its claude starts
	var eng *engine.Engine
	stopped := make(chan error, 1)
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.setRunMCPTokenHash = func(ctx context.Context, runID int64, hash string) error {
			landed := make(chan struct{})
			if !eng.AfterStopLands(runID, func() { close(landed) }) {
				t.Errorf("run %d is not stoppable before its claude starts", runID)
				close(landed)
			}
			go func() {
				stopped <- eng.StopRun(context.WithoutCancel(ctx), runID, "It loops", stopHistoryEntry("It loops"))
			}()
			<-landed
			return fs.Store.SetRunMCPTokenHash(ctx, runID, hash)
		}
	})
	eng = f.engine
	fakeClaudeScript(t, f.engine, "exec sleep 60")

	// When the run goes
	ranErr := f.engine.RunOnce(t.Context())
	stopErr := <-stopped

	// Then the run is failed with the stop's reason, the stop's history entry is recorded, and StopRun answers nil
	if ranErr != nil {
		t.Fatalf("RunOnce: %v", ranErr)
	}
	if stopErr != nil {
		t.Errorf("StopRun = %v, want nil", stopErr)
	}
	if d := detail(t, f.store); d.Run.Status != factory.RunFailed || d.Run.FailureReason != "It loops" {
		t.Errorf("run = %s %q, want failed %q", d.Run.Status, d.Run.FailureReason, "It loops")
	}
	history, err := f.store.WorkItemHistory(t.Context(), "G", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 || history[0].Reason != "It loops" || history[0].Action != factory.ActionStoppedRun {
		t.Errorf("history = %+v, want the stop's entry only", history)
	}
}

func TestRunOnce_EndsTheRunFailedWithTheStartErrorWhenClaudeCannotStart(t *testing.T) {
	t.Parallel()

	// Given G-1 and a claude whose interpreter does not exist
	f := newFixture(t, "")
	workOf(t, f.engine).ClaudeCommand = filepath.Join(t.TempDir(), "claude")
	fakeclaude.WriteExecutable(t, workOf(t, f.engine).ClaudeCommand, "#!/nonexistent/sh\n")

	// When the run goes
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is failed with claude's start error
	if d := detail(t, f.store); d.Run.Status != factory.RunFailed ||
		!strings.HasPrefix(d.Run.FailureReason, "Could not start claude: ") {
		t.Errorf("run = %s %q, want failed with a reason starting %q", d.Run.Status, d.Run.FailureReason,
			"Could not start claude: ")
	}
}

func TestActiveRuns_LeavesOutARunWhoseAgentExitedWhileTheStoreFailedToEndIt(t *testing.T) {
	t.Parallel()

	// Given G-1 whose agent is running, and a store whose first EndRunWithHistory fails
	f := newFaultFixture(t, failingEndOnce)
	ran := startHangingRun(t, f, "")
	runID := detail(t, f.store).Run.ID

	// When the run is stopped, so its agent exits and its end is not stored
	_ = f.engine.StopRun(t.Context(), runID, "It loops", stopHistoryEntry("It loops"))
	if err := <-ran; !errors.Is(err, errDiskFull) {
		t.Fatalf("RunOnce = %v, want the store's error", err)
	}
	active := f.engine.ActiveRuns()

	// Then no run is active, since no agent's turn is left
	if len(active) != 0 {
		t.Errorf("active runs = %v, want none", active)
	}
}

func TestStopRun_KillsTheRunningAgentAtOnceAndFailsTheRunWithTheStopsReason(t *testing.T) {
	t.Parallel()

	// Given G-1 whose claude is running and hangs, with the default job lease, so the runner extends every 10 s
	f := newFixture(t, "")
	pidFile := filepath.Join(t.TempDir(), "pid")
	ran := startHangingRun(t, f, "echo $$ > '"+pidFile+"'")
	runID := detail(t, f.store).Run.ID
	pid, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}

	// When the run is stopped
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stopErr := f.engine.StopRun(ctx, runID, "It loops", stopHistoryEntry("It loops"))
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then StopRun answers within 5 s, well before the runner's next extension, claude is gone, and the run is failed
	// with the stop's reason
	if stopErr != nil {
		t.Fatalf("StopRun = %v, want nil within 5 s", stopErr)
	}
	if alive(t, strings.TrimSpace(string(pid))) {
		t.Errorf("claude %s is still alive", pid)
	}
	if d := detail(t, f.store); d.Run.Status != factory.RunFailed || d.Run.FailureReason != "It loops" {
		t.Errorf("run = %s %q, want failed %q", d.Run.Status, d.Run.FailureReason, "It loops")
	}
}
