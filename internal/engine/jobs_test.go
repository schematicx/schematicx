package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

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

	// Then the run holds the turn's message and has one job, taken by the local runner and ended
	d := detail(t, f.store)
	if texts := messageTexts(t, d.Entries); len(texts) == 0 || texts[0] != "Reading the issue." {
		t.Errorf("messages = %q, want Reading the issue. first", texts)
	}
	jobs, err := f.store.JobsOfRun(t.Context(), d.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || !jobs[0].Ended || jobs[0].Holder != "local" || jobs[0].LastReport == 0 {
		t.Errorf("%d jobs, the first held by %q with %d reports, ended %t; want one ended job of local with reports",
			len(jobs), jobs[0].Holder, jobs[0].LastReport, jobs[0].Ended)
	}
}

func TestRunOnce_StartsNoTurnWithoutARunnerToTakeItsJob(t *testing.T) {
	t.Parallel()

	// Given G-1, no runner taking jobs, and a claude that marks that it started and says a thing
	created := make(chan struct{})
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), func(s *sqlite.Store) engine.Store {
		return &faultStore{Store: s, createJob: func(ctx context.Context, runID int64, request []byte, at time.Time) (
			int64, error,
		) {
			defer close(created)
			return s.CreateJob(ctx, runID, request, at)
		}}
	})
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

	// Then claude never started, the run holds no message, and its one job was taken by nobody
	if _, err := os.Stat(started); !os.IsNotExist(err) {
		t.Errorf("claude started: stat = %v", err)
	}
	d := detail(t, f.store)
	if texts := messageTexts(t, d.Entries); len(texts) != 0 {
		t.Errorf("messages = %q, want none", texts)
	}
	jobs, err := f.store.JobsOfRun(t.Context(), d.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0].Holder != "" || jobs[0].LastReport != 0 {
		t.Errorf("%d jobs, the first held by %q with %d reports; want one job nobody took", len(jobs),
			jobs[0].Holder, jobs[0].LastReport)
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
	f.engine.MaxWorking = 3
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

	// Given G-1, a job lease of 100 ms on the real clock, and a runner "remote-1" that takes the turn's job and never
	// extends it
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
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
	stored, _, err := f.engine.ReportJob(t.Context(), "remote-1", jobID, 1,
		[]runner.Output{{Kind: runner.Text, Text: "Too late."}}, "", nil)
	if stored || !errors.Is(err, factory.ErrJobRefused) {
		t.Errorf("report = %t, %v; want refused with ErrJobRefused", stored, err)
	}
	if _, ok, err := f.engine.ExtendJob(t.Context(), "remote-1", jobID); ok || err != nil {
		t.Errorf("extend = %t, %v; want refused", ok, err)
	}
	if after := detail(t, f.store); len(after.Entries) != len(d.Entries) {
		t.Errorf("%d entries after the late report, want %d", len(after.Entries), len(d.Entries))
	}
}

func TestRunOnce_EndsATurnLongerThanTheJobLeaseNormallyWhenItsRunnerExtendsIt(t *testing.T) {
	t.Parallel()

	// Given G-1, a job lease of 150 ms on the real clock, the local runner extending it every 50 ms, and a claude that
	// takes 600 ms, then calls finish and prints the recorded successful stream
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	f.engine.JobLease = 150 * time.Millisecond
	f.engine.Now = time.Now
	runJobs(t, f.engine)
	fakeClaude(t, f.engine, "sleep 0.6")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}
