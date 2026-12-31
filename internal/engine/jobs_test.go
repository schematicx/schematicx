package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
	"github.com/schematicx/schematicx/internal/sqlite"
)

// messageTexts are the texts of the message entries of entries, in order.
func messageTexts(t *testing.T, entries []factory.Entry) []string {
	t.Helper()
	var texts []string
	for _, e := range entries {
		if e.Kind != factory.KindMessage {
			continue
		}
		var m factory.MessageData
		if err := json.Unmarshal(e.Data, &m); err != nil {
			t.Fatal(err)
		}
		texts = append(texts, m.Text)
	}
	return texts
}

func TestRunOnce_RunsTheTurnAsOneJobWhoseReportsAreTheRunsEntries(t *testing.T) {
	t.Parallel()

	// Given G-1 and a claude that says a thing, calls finish and prints the recorded successful stream
	f := newFixture(t, "")
	fakeClaude(t, f.engine, `echo '{"type":"assistant","message":{"id":"m0","content":[{"type":"text","text":"Reading the issue."}]}}'`)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run holds the turn's message and has one turn job, taken by the local runner and ended
	d := detail(t, f.store)
	if texts := messageTexts(t, d.Entries); len(texts) == 0 || texts[0] != "Reading the issue." {
		t.Errorf("messages = %q, want Reading the issue. first", texts)
	}
	jobs := turnJobsOf(t, f.store, d.Run.ID)
	if len(jobs) != 1 || !jobs[0].Ended || jobs[0].Holder != "local" || jobs[0].LastReport == 0 {
		t.Errorf("%d jobs, the first held by %q with %d reports, ended %t; want one ended job of local with reports",
			len(jobs), jobs[0].Holder, jobs[0].LastReport, jobs[0].Ended)
	}
}

func TestRunOnce_StartsNoTurnWhileItsRunnerTakesNoJob(t *testing.T) {
	t.Parallel()

	// Given G-1, a runner remote-1 of 1 place that takes no job, and a claude that marks that it started and says a
	// thing
	created := make(chan struct{})
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), func(s *sqlite.Store) engine.Store {
		return &faultStore{Store: s, createJob: func(ctx context.Context, runID int64, request []byte, at time.Time) (
			int64, error,
		) {
			defer close(created)
			return s.CreateJob(ctx, runID, request, at)
		}}
	})
	announce(t, f.engine, "remote-1")
	started := filepath.Join(t.TempDir(), "started")
	fakeClaude(t, f.engine, "touch '"+started+"'\n"+
		`echo '{"type":"assistant","message":{"id":"m0","content":[{"type":"text","text":"Reading the issue."}]}}'`)

	// When the engine runs once until the turn's job is stored, then is stopped
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(ctx) }()
	select {
	case <-created:
	case err := <-ran:
		t.Fatalf("RunOnce = %v before the turn's job was stored", err)
	}
	cancel()
	if err := <-ran; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then claude never started, the run holds no message, and its one turn job was taken by nobody
	if _, err := os.Stat(started); !os.IsNotExist(err) {
		t.Errorf("claude started: stat = %v", err)
	}
	d := detail(t, f.store)
	if texts := messageTexts(t, d.Entries); len(texts) != 0 {
		t.Errorf("messages = %q, want none", texts)
	}
	jobs := turnJobsOf(t, f.store, d.Run.ID)
	if len(jobs) != 1 || jobs[0].Holder != "" || jobs[0].LastReport != 0 {
		t.Errorf("%d jobs, the first held by %q with %d reports; want one job nobody took", len(jobs),
			jobs[0].Holder, jobs[0].LastReport)
	}
}

func TestRunOnce_FailsARunWhoseJobNoRunnerTookAtTheTimeLimit(t *testing.T) {
	t.Parallel()

	// Given G-1, a station time limit of 2s and a runner remote-1 of 1 place that takes no job
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	announce(t, f.engine, "remote-1")
	f.engine.Definition.Current().Factories[0].Stations[0].TimeLimit = 2 * time.Second
	fakeClaude(t, f.engine, "")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed at the time limit
	d := detail(t, f.store)
	want := "stopped at the time limit of 2s"
	if d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Errorf("run = %+v, want failed with %q", d.Run, want)
	}
}

func TestRunOnce_StoresEveryLineOfThreeAgentsAtOnceInTheOrderEachPrintedThem(t *testing.T) {
	t.Parallel()

	// Given G-1, G-2 and G-3, room for three runs at once, and a claude that waits until all three have started,
	// then says 200 numbered lines in a burst, calls finish and prints the recorded successful stream
	f := newFixture(t, "")
	for _, number := range []int{8, 9} {
		if _, err := f.store.InsertWorkItem(t.Context(), issueItem(number, "More.")); err != nil {
			t.Fatal(err)
		}
	}
	f.setPlaces(t, 3)
	const lines = 200
	barrier := t.TempDir()
	fakeClaude(t, f.engine, `ref=$(basename "$PWD")
touch '`+barrier+`'/"$ref"
while [ "$(ls '`+barrier+`' | wc -l)" -lt 3 ]; do sleep 0.01; done
i=1
while [ $i -le `+fmt.Sprint(lines)+` ]; do
  echo '{"type":"assistant","message":{"id":"m'$i'","content":[{"type":"text","text":"'$ref' line '$i'"}]}}'
  i=$((i+1))
done`)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then each run holds its agent's 200 lines, each once, in the order it printed them
	for number := 1; number <= 3; number++ {
		d, err := f.store.WorkItemDetail(t.Context(), "G", number)
		if err != nil {
			t.Fatal(err)
		}
		ref := fmt.Sprintf("G-%d", number)
		want := make([]string, 0, lines)
		for i := 1; i <= lines; i++ {
			want = append(want, fmt.Sprintf("%s line %d", ref, i))
		}
		var got []string
		for _, text := range messageTexts(t, d.Entries) {
			if strings.HasPrefix(text, ref+" ") {
				got = append(got, text)
			}
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("%s's lines (-want +got):\n%s", ref, diff)
		}
	}
}

func TestRunOnce_FailsTheRunWhenItsRunnerDoesNotExtendTheJobInTime(t *testing.T) {
	t.Parallel()

	// Given G-1, a job lease of 100 ms on the real clock, and a runner "remote-1" of 1 place that takes the turn's job
	// and never extends it
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	announce(t, f.engine, "remote-1")
	fakeClaude(t, f.engine, "")
	f.engine.JobLease = 100 * time.Millisecond
	f.engine.Now = time.Now
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	taken := make(chan int64, 1)
	go func() {
		jobID, _, ok, err := f.engine.TakeJob(ctx, "remote-1")
		if err != nil || !ok {
			t.Errorf("take = %t, %v; want a job", ok, err)
		}
		taken <- jobID
	}()

	// When the engine runs once
	if err := f.engine.RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed saying remote-1 did not extend its job in time
	d := detail(t, f.store)
	want := "runner remote-1 did not extend its job in time"
	if d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Fatalf("run = %+v, want failed with %q", d.Run, want)
	}

	// And a later report and extension from remote-1 are refused and add no entry
	jobID := <-taken
	stored, _, _, err := f.engine.ReportJob(t.Context(), "remote-1", jobID, 1,
		[]runner.Output{{Kind: runner.Text, Text: "Too late."}}, "", nil)
	if stored || !errors.Is(err, factory.ErrJobRefused) {
		t.Errorf("report = %t, %v; want refused with ErrJobRefused", stored, err)
	}
	if _, ok, _, err := f.engine.ExtendJob(t.Context(), "remote-1", jobID); ok || err != nil {
		t.Errorf("extend = %t, %v; want refused", ok, err)
	}
	if after := detail(t, f.store); len(after.Entries) != len(d.Entries) {
		t.Errorf("%d entries after the late report, want %d", len(after.Entries), len(d.Entries))
	}
}

func TestRunOnce_EndsATurnLongerThanTheJobLeaseNormallyWhenItsRunnerExtendsIt(t *testing.T) {
	t.Parallel()

	// Given G-1, a job lease of 1.2s on the real clock, the local runner extending it every 400 ms, and a claude that
	// goes on until the runner has extended its lease 4 times, past the lease's first end, then calls finish
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	f.engine.JobLease = 1200 * time.Millisecond
	f.engine.Now = time.Now
	extended := filepath.Join(t.TempDir(), "extended")
	runJobsThrough(t, f.engine, config.DefaultMaxWorking, &extensionCounter{Jobs: f.engine, t: t, after: 4, file: extended})
	fakeClaude(t, f.engine, "while [ ! -e '"+extended+"' ]; do sleep 0.05; done")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

// extensionCounter is the engine's jobs, writing file once after extensions of a job's lease went through.
type extensionCounter struct {
	runner.Jobs
	t     *testing.T
	after int
	file  string
	mu    sync.Mutex
	count int
}

func (e *extensionCounter) ExtendJob(ctx context.Context, holder string, jobID int64) (time.Time, bool, *runner.TurnStop,
	error,
) {
	until, ok, stop, err := e.Jobs.ExtendJob(ctx, holder, jobID)
	if ok && err == nil {
		e.mu.Lock()
		e.count++
		if e.count == e.after {
			if err := os.WriteFile(e.file, nil, 0o600); err != nil {
				e.t.Errorf("write %s: %v", e.file, err)
			}
		}
		e.mu.Unlock()
	}
	return until, ok, stop, err
}

// stopRecorder is the engine's jobs, recording each stop an answer to an extension carried.
type stopRecorder struct {
	runner.Jobs

	mu       sync.Mutex
	extended []runner.TurnStop
}

func (s *stopRecorder) ExtendJob(ctx context.Context, holder string, jobID int64) (time.Time, bool,
	*runner.TurnStop, error,
) {
	until, ok, stop, err := s.Jobs.ExtendJob(ctx, holder, jobID)
	if stop != nil {
		s.mu.Lock()
		s.extended = append(s.extended, *stop)
		s.mu.Unlock()
	}
	return until, ok, stop, err
}

func (s *stopRecorder) extensionStops() []runner.TurnStop {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.extended)
}

func TestRunOnce_FailsTheRunAtTheTimeLimitThatReachedTheRunnerInAnExtensionsAnswer(t *testing.T) {
	t.Parallel()

	// Given G-1 at a station with a time limit of 5s, a claude that hangs saying nothing, and the local runner
	// taking its job through jobs that record the stops the extensions' answers carry
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	f.engine.Definition.Current().Factories[0].Stations[0].TimeLimit = 5 * time.Second
	fakeClaudeScript(t, f.engine, "exec sleep 30")
	jobs := &stopRecorder{Jobs: f.engine}
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	local := &runner.Local{Jobs: jobs, Work: workOf(t, f.engine), Logger: f.engine.Logger}
	ran := make(chan error, 1)
	go func() { ran <- local.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-ran; err != nil {
			t.Errorf("run jobs: %v", err)
		}
	})

	// When the engine runs once
	done := make(chan error, 1)
	go func() { done <- f.engine.RunOnce(t.Context()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunOnce: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the run is still running 20s after a time limit of 5s")
	}

	// Then the run is failed at the time limit, which an extension's answer carried to the runner
	d := detail(t, f.store)
	want := "stopped at the time limit of 5s"
	if d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Fatalf("run = %+v, want failed with %q", d.Run, want)
	}
	if diff := cmp.Diff([]runner.TurnStop{{Cause: runner.StopTimeLimit}}, jobs.extensionStops()); diff != "" {
		t.Errorf("stops in the extensions' answers (-want +got):\n%s", diff)
	}
}

// announce announces holder as a runner of 1 place that carries out the actions given to it on eng's Work until the
// test ends, and takes no turn by itself.
func announce(t *testing.T, eng *engine.Engine, holder string) {
	t.Helper()
	announceAs(t, eng, holder, runner.Announcement{Places: 1})
}

// announceAs is announce with a as holder's announcement.
func announceAs(t *testing.T, eng *engine.Engine, holder string, a runner.Announcement) {
	t.Helper()
	if err := eng.Announce(t.Context(), holder, a); err != nil {
		t.Fatalf("announce %s: %v", holder, err)
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	done := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		<-done
	})
	work := workOf(t, eng)
	go func() {
		defer close(done)
		for {
			jobID, req, ok, err := eng.TakeAction(ctx, holder)
			if err != nil || !ok {
				return
			}
			_ = eng.AnswerAction(ctx, holder, jobID, work.Do(ctx, req))
		}
	}()
}

// turnJobsOf are the turn jobs of run runID, oldest first.
func turnJobsOf(t *testing.T, s *sqlite.Store, runID int64) []factory.Job {
	t.Helper()
	jobs, err := s.JobsOfRun(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var turns []factory.Job
	for _, j := range jobs {
		if j.Kind == factory.JobTurn {
			turns = append(turns, j)
		}
	}
	return turns
}

func TestRunOnce_FailsAClaudeRunBeforeItStartsWhenTheOnlyRunnerAnnouncedClaudeUnavailable(t *testing.T) {
	t.Parallel()

	// Given G-1 at a claude station, a claude that counts its calls, and the only runner announcing claude unavailable
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	calls := claudeCalls(t, f.engine)
	reason := "claude is not on PATH."
	announceAs(t, f.engine, "remote-1", runner.Announcement{Places: 1, Unavailable: map[string]string{"claude": reason}})

	// When the engine runs once; a run that started would wait for a turn no runner takes
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := f.engine.RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed saying no runner can run Claude, with the runner's reason, no turn was given to the runner
	// and claude never ran
	d := detail(t, f.store)
	want := "no runner can run Claude; remote-1: " + reason
	if d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Fatalf("run = %+v, want failed with %q", d.Run, want)
	}
	if turns := turnJobsOf(t, f.store, d.Run.ID); len(turns) != 0 {
		t.Errorf("turn jobs = %+v, want none", turns)
	}
	if _, err := os.Stat(calls); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("claude's calls: %v, want none recorded", err)
	}
}

// unavailableCodex are Jobs whose runners announce codex unavailable.
type unavailableCodex struct {
	runner.Jobs
}

func (u unavailableCodex) Announce(ctx context.Context, holder string, a runner.Announcement) error {
	a.Unavailable = map[string]string{"codex": "cannot start codex: not found"}
	return u.Jobs.Announce(ctx, holder, a)
}

func TestRunOnce_StartsAClaudeRunWhenItsRunnerAnnouncedOnlyCodexUnavailable(t *testing.T) {
	t.Parallel()

	// Given G-1 at a claude station, a claude that succeeds, and the only runner announcing codex alone unavailable
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	fakeClaude(t, f.engine, "")
	stop := runJobsThrough(t, f.engine, 1, unavailableCodex{f.engine})
	defer stop()

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestRunOnce_StartsNoRunAndLeavesTheWorkItemWaitingWhileNoRunnerIsAnnounced(t *testing.T) {
	t.Parallel()

	// Given G-1 waiting and no runner announced
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	fakeClaude(t, f.engine, "")

	// When the engine runs once for 300 ms
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if err := f.engine.RunOnce(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("RunOnce = %v, want it still waiting at the deadline", err)
	}

	// Then G-1 has no run and is still waiting for one
	if d := detail(t, f.store); d.Run != nil {
		t.Errorf("run = %+v, want none", d.Run)
	}
	waiting, err := f.store.ListWaitingWorkItems(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(waiting) != 1 || waiting[0].Ref() != "G-1" {
		t.Errorf("waiting = %+v, want G-1", waiting)
	}
}

func TestTakeJob_GivesARunnerOnlyTheJobsOfTheRunsHoldingItsPlaces(t *testing.T) {
	t.Parallel()

	// Given G-1 running on the one place of runner remote-1, with a job lease of 100 ms on the real clock, and its
	// turn's job stored, and a runner other of 1 place announced after it started
	created := make(chan struct{})
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), func(s *sqlite.Store) engine.Store {
		return &faultStore{Store: s, createJob: func(ctx context.Context, runID int64, request []byte, at time.Time) (
			int64, error,
		) {
			defer close(created)
			return s.CreateJob(ctx, runID, request, at)
		}}
	})
	f.engine.JobLease = 100 * time.Millisecond
	f.engine.Now = time.Now
	fakeClaude(t, f.engine, "")
	announce(t, f.engine, "remote-1")
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(t.Context()) }()
	<-created
	announce(t, f.engine, "other")

	// When other and then remote-1 ask for a job, other without waiting for one
	stopped, stop := context.WithCancel(t.Context())
	stop()
	_, _, otherGot, otherErr := f.engine.TakeJob(stopped, "other")
	waiting, stopWaiting := context.WithTimeout(t.Context(), 10*time.Second)
	defer stopWaiting()
	jobID, req, got, err := f.engine.TakeJob(waiting, "remote-1")

	// Then other gets none, and remote-1 gets G-1's turn
	if otherGot || otherErr != nil {
		t.Errorf("other's take = %t, %v; want no job", otherGot, otherErr)
	}
	if !got || err != nil || req.Ref != "G-1" {
		t.Errorf("remote-1's take = job %d of %q, %t, %v; want G-1's job", jobID, req.Ref, got, err)
	}
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
}

func TestTakeJob_GivesTheJobOfARunThatGotItsPlaceWhileTheTakeReadItsRuns(t *testing.T) {
	t.Parallel()

	// Given G-1 waiting, a runner remote-1 of 1 place, a job lease of 100 ms on the real clock, and a take by remote-1
	// that, the first time it has read remote-1's runs, waits until G-1's job is stored
	created := make(chan struct{})
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), func(s *sqlite.Store) engine.Store {
		return &faultStore{Store: s, createJob: func(ctx context.Context, runID int64, request []byte, at time.Time) (
			int64, error,
		) {
			defer close(created)
			return s.CreateJob(ctx, runID, request, at)
		}}
	})
	f.engine.JobLease = 100 * time.Millisecond
	f.engine.Now = time.Now
	fakeClaude(t, f.engine, "")
	announce(t, f.engine, "remote-1")
	read := make(chan struct{})
	var once sync.Once
	f.engine.AfterRunsOn(func() {
		once.Do(func() {
			close(read)
			<-created
		})
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	type take struct {
		ref string
		ok  bool
		err error
	}
	took := make(chan take, 1)
	go func() {
		_, req, ok, err := f.engine.TakeJob(ctx, "remote-1")
		took <- take{req.Ref, ok, err}
	}()
	<-read

	// When the engine runs once
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(ctx) }()

	// Then remote-1's take gets G-1's job
	if got := <-took; !got.ok || got.err != nil || got.ref != "G-1" {
		t.Fatalf("take = job of %q, %t, %v; want G-1's job", got.ref, got.ok, got.err)
	}
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
}

func TestReportJob_RefusesALastReportSentAfterTheLeasePassedBeforeItsTimerRan(t *testing.T) {
	t.Parallel()

	// Given G-1 whose turn's job runner remote-1 of 1 place took, with a job lease of an hour on a clock that then
	// moves two hours on
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	clock := &testClock{at: time.Now()}
	f.engine.JobLease = time.Hour
	f.engine.Now = clock.now
	fakeClaude(t, f.engine, "")
	announce(t, f.engine, "remote-1")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(ctx) }()
	jobID, _, ok, err := f.engine.TakeJob(ctx, "remote-1")
	if err != nil || !ok {
		t.Fatalf("take = %t, %v; want a job", ok, err)
	}
	clock.set(clock.now().Add(2 * time.Hour))

	// When remote-1 sends the turn's last report
	stored, _, _, err := f.engine.ReportJob(t.Context(), "remote-1", jobID, 1,
		[]runner.Output{{Kind: runner.Text, Text: "Too late."}}, "", &runner.TurnEnd{SawResult: true})

	// Then it is refused, and the run fails saying remote-1 did not extend its job in time
	if stored || !errors.Is(err, factory.ErrJobRefused) {
		t.Errorf("report = %t, %v; want refused with ErrJobRefused", stored, err)
	}
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	d := detail(t, f.store)
	want := "runner remote-1 did not extend its job in time"
	if d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Errorf("run = %+v, want failed with %q", d.Run, want)
	}
}

func TestRunOnce_FailsTheRunWithAnUnreadableRequestAsItsReason(t *testing.T) {
	t.Parallel()

	// Given G-1 whose turn's job is stored with a request that is JSON but not an object
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.createJob = func(ctx context.Context, runID int64, _ []byte, at time.Time) (int64, error) {
			return fs.Store.CreateJob(ctx, runID, []byte(`["not a request"]`), at)
		}
	})
	fakeClaude(t, f.engine, "")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed saying the turn's request could not be read
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunFailed ||
		!strings.HasPrefix(d.Run.FailureReason, "Could not read the turn's request: ") {
		t.Errorf("run = %+v, want failed because the turn's request could not be read", d.Run)
	}
}

func TestRunOnce_FailsTheRunAtOnceWithTheRefusalWhenItsRunnerSendsAReportThatCannotBeRead(t *testing.T) {
	t.Parallel()

	// Given G-1, a job lease of 5 s on the real clock, and a runner "remote-1" of 1 place that took the turn's job
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	announce(t, f.engine, "remote-1")
	fakeClaude(t, f.engine, "")
	lease := 5 * time.Second
	f.engine.JobLease = lease
	f.engine.Now = time.Now
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(ctx) }()
	jobID, _, ok, err := f.engine.TakeJob(ctx, "remote-1")
	if err != nil || !ok {
		t.Fatalf("take = %t, %v; want a job", ok, err)
	}
	taken := time.Now()

	// When remote-1 sends a report with an output of a kind the engine does not know
	stored, _, _, err := f.engine.ReportJob(t.Context(), "remote-1", jobID, 1,
		[]runner.Output{{Kind: runner.Kind(99), Text: "?"}}, "", nil)

	// Then the report is refused for good, and the run fails before the lease ended, naming the refusal
	if stored || !errors.Is(err, factory.ErrJobRefused) {
		t.Errorf("report = %t, %v; want refused with ErrJobRefused", stored, err)
	}
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if took := time.Since(taken); took >= lease {
		t.Errorf("the run ended %v after the take, want before the lease of %v ended", took, lease)
	}
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunFailed ||
		!strings.HasPrefix(d.Run.FailureReason, "runner remote-1's report was refused: ") ||
		!strings.Contains(d.Run.FailureReason, "unknown kind 99") {
		t.Errorf("run = %+v, want failed with remote-1's refused report as the reason", d.Run)
	}
}

func TestReportJob_RefusesAnUnreadableReportFromAnotherRunnerWithoutEndingTheRun(t *testing.T) {
	t.Parallel()

	// Given G-1 whose turn's job runner remote-1 of 1 place took, with a job lease of an hour
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	announce(t, f.engine, "remote-1")
	fakeClaude(t, f.engine, "")
	f.engine.JobLease = time.Hour
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(ctx) }()
	jobID, _, ok, err := f.engine.TakeJob(ctx, "remote-1")
	if err != nil || !ok {
		t.Fatalf("take = %t, %v; want a job", ok, err)
	}

	// When remote-2 sends a report on the job with an output of a kind the engine does not know, then remote-1 sends
	// the turn's last report
	stored, _, _, err := f.engine.ReportJob(t.Context(), "remote-2", jobID, 1,
		[]runner.Output{{Kind: runner.Kind(99), Text: "?"}}, "", nil)
	if stored || !errors.Is(err, factory.ErrJobRefused) {
		t.Errorf("remote-2's report = %t, %v; want refused with ErrJobRefused", stored, err)
	}
	stored, _, _, err = f.engine.ReportJob(t.Context(), "remote-1", jobID, 1,
		[]runner.Output{{Kind: runner.Text, Text: "Labelled the button."}}, "", &runner.TurnEnd{SawResult: true})

	// Then remote-1's report is stored and the run's end does not name the refusal
	if !stored || err != nil {
		t.Errorf("remote-1's report = %t, %v; want stored", stored, err)
	}
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if d := detail(t, f.store); d.Run == nil || strings.Contains(d.Run.FailureReason, "refused") {
		t.Errorf("run = %+v, want an end that does not name the refused report", d.Run)
	}
}

// startCommand takes the turn's job as remote-1 and stores report 1 of it, a started command whose answer has not come.
func startCommand(t *testing.T, f fixture) int64 {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	jobID, _, ok, err := f.engine.TakeJob(ctx, "remote-1")
	if err != nil || !ok {
		t.Fatalf("take = %t, %v; want a job", ok, err)
	}
	started := runner.ToolCall{ID: "t1", Name: "Bash", Arg: "go test ./...", State: factory.ToolOK, Waiting: true}
	stored, _, _, err := f.engine.ReportJob(ctx, "remote-1", jobID, 1,
		[]runner.Output{{Kind: runner.Tools, Tools: []runner.ToolCall{started}, At: time.Now()}}, "", nil)
	if !stored || err != nil {
		t.Fatalf("report = %t, %v; want stored", stored, err)
	}
	return jobID
}

func callsOf(t *testing.T, entries []factory.Entry) []factory.ToolCall {
	t.Helper()
	var calls []factory.ToolCall
	for _, e := range entries {
		if e.Kind != factory.KindTools {
			continue
		}
		var d factory.ToolsData
		if err := json.Unmarshal(e.Data, &d); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, d.Tools...)
	}
	return calls
}

func TestRunOnce_FailsTheCallsStillWaitingOfATurnWhoseRunnerDoesNotExtendTheJobInTime(t *testing.T) {
	t.Parallel()

	// Given G-1, whose runner remote-1 reported a started command, and a clock past the end of its job's lease
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	clock := &testClock{at: time.Now()}
	f.engine.JobLease = time.Hour
	f.engine.Now = clock.now
	announce(t, f.engine, "remote-1")
	fakeClaude(t, f.engine, "")
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(t.Context()) }()
	jobID := startCommand(t, f)
	clock.set(clock.now().Add(2 * time.Hour))

	// When remote-1 sends its next report too late
	if _, _, _, err := f.engine.ReportJob(t.Context(), "remote-1", jobID, 2, nil, "", nil); !errors.Is(err, factory.ErrJobRefused) {
		t.Errorf("late report = %v, want refused with ErrJobRefused", err)
	}
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the command is failed, no longer waiting, saying its answer never came because remote-1 went away
	want := []factory.ToolCall{{
		Name: "Bash", Arg: "go test ./...", State: factory.ToolFailed, ID: "t1",
		Detail: "no answer: runner remote-1 did not extend its job in time",
	}}
	if diff := cmp.Diff(want, callsOf(t, detail(t, f.store).Entries)); diff != "" {
		t.Errorf("calls (-want +got):\n%s", diff)
	}
}

func TestRunOnce_FailsTheCallsStillWaitingOfATurnWhoseLastReportIsAStartFailure(t *testing.T) {
	t.Parallel()

	// Given G-1, whose runner remote-1 reported a started command, and a live chat of it
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	f.engine.Events = &engine.Events{}
	announce(t, f.engine, "remote-1")
	fakeClaude(t, f.engine, "")
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(t.Context()) }()
	jobID := startCommand(t, f)
	events, unsubscribe := f.engine.Events.Subscribe("G-1")
	defer unsubscribe()

	// When remote-1 ends the turn in place of report 2, which the engine refused
	refusal := "The engine refused report 2 of the turn: 413"
	stored, _, _, err := f.engine.ReportJob(t.Context(), "remote-1", jobID, 2, nil, "",
		&runner.TurnEnd{StartFailure: refusal})
	if !stored || err != nil {
		t.Errorf("end = %t, %v; want stored", stored, err)
	}
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the command is failed with the refusal, both in the store and in the live chat
	want := []factory.ToolCall{{
		Name: "Bash", Arg: "go test ./...", State: factory.ToolFailed, ID: "t1", Detail: "no answer: " + refusal,
	}}
	if diff := cmp.Diff(want, callsOf(t, detail(t, f.store).Entries)); diff != "" {
		t.Errorf("stored calls (-want +got):\n%s", diff)
	}
	var sent []factory.Entry
	for len(events) > 0 {
		if e := <-events; e.Entry != nil {
			sent = append(sent, *e.Entry)
		}
	}
	if diff := cmp.Diff(want, callsOf(t, sent)); diff != "" {
		t.Errorf("calls sent to the live chat (-want +got):\n%s", diff)
	}
}

func TestRunOnce_FailsTheCallsStillWaitingOfATurnWhoseReportCannotBeStored(t *testing.T) {
	t.Parallel()

	// Given G-1, whose runner remote-1 reported a started command, and a store that fails to store report 2
	diskFull := errors.New("disk full")
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), func(s *sqlite.Store) engine.Store {
		fs := &faultStore{Store: s}
		fs.storeJobReport = func(ctx context.Context, jobID int64, holder string, number int64, entries []factory.Entry,
			session string, last bool,
		) (factory.JobReceipt, error) {
			if number == 2 {
				return factory.JobReceipt{}, diskFull
			}
			return s.StoreJobReport(ctx, jobID, holder, number, entries, session, last)
		}
		return fs
	})
	announce(t, f.engine, "remote-1")
	fakeClaude(t, f.engine, "")
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(t.Context()) }()
	jobID := startCommand(t, f)

	// When remote-1 sends report 2
	if _, _, _, err := f.engine.ReportJob(t.Context(), "remote-1", jobID, 2, nil, "", nil); !errors.Is(err, diskFull) {
		t.Errorf("report 2 = %v, want %v", err, diskFull)
	}
	if err := <-ran; !errors.Is(err, diskFull) {
		t.Errorf("RunOnce = %v, want %v", err, diskFull)
	}

	// Then the command is failed, no longer waiting, with the store's failure
	want := []factory.ToolCall{{
		Name: "Bash", Arg: "go test ./...", State: factory.ToolFailed, ID: "t1",
		Detail: "no answer: Could not store the run's output: disk full",
	}}
	if diff := cmp.Diff(want, callsOf(t, detail(t, f.store).Entries)); diff != "" {
		t.Errorf("calls (-want +got):\n%s", diff)
	}
}
