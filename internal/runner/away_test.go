package runner_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

// awayJobs hand out one job of turn req and store its reports as fakeJobs do, but while away fail every extension
// and report as an engine that cannot be reached. extendsFailed and reportsFailed count the calls that failed.
type awayJobs struct {
	req runner.TurnRequest
	// extendErr, when set, is the error of every extension once the engine is back and a report was stored.
	extendErr error

	mu            sync.Mutex
	away          bool
	given         bool
	extendsFailed int
	reportsFailed int
	last          int64
	stored        []int64
	texts         []string
	end           *runner.TurnEnd
	endNumber     int64
}

var errUnreachable = errors.New("dial tcp 127.0.0.1:1: connect: connection refused")

func (a *awayJobs) back() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.away = false
}

func (a *awayJobs) failed() (extends, reports int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.extendsFailed, a.reportsFailed
}

func (a *awayJobs) Announce(context.Context, string, runner.Announcement) error { return nil }

func (a *awayJobs) HeldPlaces(context.Context, string) (int, error) { return 0, nil }

func (a *awayJobs) TakeJob(ctx context.Context, _ string) (int64, runner.TurnRequest, bool, error) {
	a.mu.Lock()
	if !a.given {
		a.given = true
		a.mu.Unlock()
		return 1, a.req, true, nil
	}
	a.mu.Unlock()
	return 0, runner.TurnRequest{}, false, nil
}

func (a *awayJobs) ExtendJob(context.Context, string, int64) (time.Time, bool, *runner.TurnStop, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.away {
		a.extendsFailed++
		return time.Time{}, false, nil, fmt.Errorf("extend job 1: %w", errUnreachable)
	}
	if a.extendErr != nil && a.last > 0 {
		return time.Time{}, false, nil, a.extendErr
	}
	return time.Now().Add(time.Minute), true, nil, nil
}

func (a *awayJobs) ReportJob(_ context.Context, _ string, _, number int64, outputs []runner.Output, _ string,
	end *runner.TurnEnd,
) (bool, int64, *runner.TurnStop, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case a.away:
		a.reportsFailed++
		return false, 0, nil, fmt.Errorf("report %d of job 1: %w", number, errUnreachable)
	case number <= a.last:
		return false, 0, nil, nil
	case number > a.last+1:
		return false, a.last + 1, nil, nil
	}
	a.last = number
	a.stored = append(a.stored, number)
	for _, o := range outputs {
		if o.Kind == runner.Text {
			a.texts = append(a.texts, o.Text)
		}
	}
	if end != nil {
		a.end, a.endNumber = end, number
	}
	return true, 0, nil, nil
}

func (a *awayJobs) TakeAction(ctx context.Context, _ string) (int64, runner.ActionRequest, bool, error) {
	<-ctx.Done()
	return 0, runner.ActionRequest{}, false, nil
}

func (a *awayJobs) AnswerAction(context.Context, string, int64, runner.ActionAnswer) error {
	return nil
}

func TestLocal_KeepsTheTurnGoingWhileTheEngineIsAwayAndSendsEveryReportInOrderOnceItAnswers(t *testing.T) {
	// Given a job whose claude says one, then waits to be released and says two, and an engine that cannot be reached
	dir := t.TempDir()
	started, release := filepath.Join(dir, "started"), filepath.Join(dir, "release")
	jobs := &awayJobs{req: runner.TurnRequest{RunID: 1, Ref: "G-1", Provider: "claude", Prompt: "Go."}, away: true}
	local := &runner.Local{
		Jobs: jobs, Work: gatedClaude(t, started, release), ExtendEvery: 10 * time.Millisecond,
		ReportRetry: 10 * time.Millisecond,
	}
	ran := make(chan error, 1)
	go func() { ran <- local.Run(t.Context()) }()
	waitForFile(t, started)
	waitUntil(t, "extensions and reports failing", func() bool {
		extends, reports := jobs.failed()
		return extends >= 3 && reports >= 3
	})

	// When the engine answers again, and claude is released afterwards
	jobs.back()
	writeFile(t, release, "")

	// Then the turn went on to say two, and every report was stored once and in order, the end last
	if err := <-ran; err != nil {
		t.Fatalf("Run: %v", err)
	}
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if diff := cmp.Diff([]string{"one", "two"}, jobs.texts); diff != "" {
		t.Errorf("stored texts (-want +got):\n%s", diff)
	}
	want := make([]int64, len(jobs.stored))
	for i := range want {
		want[i] = int64(i + 1)
	}
	if diff := cmp.Diff(want, jobs.stored); diff != "" {
		t.Errorf("stored report numbers (-want +got):\n%s", diff)
	}
	if jobs.end == nil || jobs.endNumber != int64(len(jobs.stored)) {
		t.Errorf("end = %+v as report %d of %d, want the end as the last report", jobs.end, jobs.endNumber,
			len(jobs.stored))
	}
}

func TestLocal_EndsTheAgentAtItsTimeLimitWhileTheEngineIsAwayAndSendsTheEndAsATimeLimitStop(t *testing.T) {
	// Given a job with a time limit of 300 ms whose claude writes its pid, says one and waits 20 s, and an engine
	// that cannot be reached
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	program := filepath.Join(dir, "agent")
	script := "#!/bin/sh\ncat >/dev/null\necho $$ > '" + pidFile + "'\ncat <<'EOF'\n" + claudeSaying("one") +
		"EOF\nsleep 20\n"
	if err := os.WriteFile(program, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	work := &runner.Work{Home: t.TempDir(), ClaudeCommand: program}
	if err := os.MkdirAll(work.WorktreePath("G-1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := work.PrepareTmp(1); err != nil {
		t.Fatal(err)
	}
	jobs := &awayJobs{
		req:  runner.TurnRequest{RunID: 1, Ref: "G-1", Provider: "claude", Prompt: "Go.", TimeLimit: 300 * time.Millisecond},
		away: true,
	}
	local := &runner.Local{Jobs: jobs, Work: work, ExtendEvery: 10 * time.Millisecond, ReportRetry: 10 * time.Millisecond}
	ran := make(chan error, 1)
	go func() { ran <- local.Run(t.Context()) }()
	waitForFile(t, pidFile)
	pid := readPid(t, pidFile)

	// When the time limit passes while the engine is still away, and the engine answers afterwards
	waitUntil(t, "claude ended", func() bool { return syscall.Kill(pid, 0) != nil })
	jobs.back()

	// Then the end sent once the engine answered tells that the turn was stopped at its time limit
	if err := <-ran; err != nil {
		t.Fatalf("Run: %v", err)
	}
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if jobs.end == nil || !jobs.end.TimedOut {
		t.Errorf("end = %+v, want one stopped at the time limit", jobs.end)
	}
}

func readPid(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatalf("pid %q: %v", data, err)
	}
	return pid
}

func TestLocal_StopsTheTurnWhenAnExtensionIsRefusedAsAJobRefusal(t *testing.T) {
	// Given a job whose claude says one, waits 20 s, then says two, and an engine that refuses its extensions with a
	// job refusal
	jobs := &awayJobs{
		req:       runner.TurnRequest{RunID: 1, Ref: "G-1", Provider: "claude", Prompt: "Go."},
		extendErr: fmt.Errorf("extend job 1: %w: not the holder", factory.ErrJobRefused),
	}

	// When the local runner runs the job
	started := time.Now()
	if err := (&runner.Local{Jobs: jobs, Work: pausingClaude(t), ExtendEvery: 10 * time.Millisecond}).Run(t.Context()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Then the turn was stopped before claude said two, well inside its 20 s pause
	if took := time.Since(started); took > 10*time.Second {
		t.Errorf("Run took %s, want the turn stopped at once", took)
	}
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if diff := cmp.Diff([]string{"one"}, jobs.texts); diff != "" {
		t.Errorf("stored texts (-want +got):\n%s", diff)
	}
}
