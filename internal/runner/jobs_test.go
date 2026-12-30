package runner_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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
	"github.com/schematicx/schematicx/internal/process"
	"github.com/schematicx/schematicx/internal/runner"
)

// fakeJobs hands out one job of turn req, then answers none, and stores its reports by the job rule: a number at or
// below the last stored is confirmed, one past the next is refused with the next. Each number in lose is answered
// confirmed the first time without being stored, as a report that never arrived.
type fakeJobs struct {
	req  runner.TurnRequest
	lose map[int64]bool
	// refuseExtensions refuses every extension of the job's lease once a report was stored.
	refuseExtensions bool
	// stop is answered to every extension once a report was stored.
	stop *runner.TurnStop
	// holdFirst, when set, runs before report 1 is stored, as a store that is slow to answer.
	holdFirst func()
	// failTakes is how many takes fail before one gives the job.
	failTakes int
	// actions are handed out in order, job ids from 100 up, before TakeAction waits for its context to end.
	actions []runner.ActionRequest
	// refuseAnswers refuses every action's answer.
	refuseAnswers bool

	mu      sync.Mutex
	given   bool
	last    int64
	texts   []string
	end     *runner.TurnEnd
	refused []int64
	// announced are the announcements, as holder:places; takenAfter those made before the first take.
	announced []string
	// unavailable is the Unavailable of each announcement.
	unavailable []map[string]string
	takenAfter  []string
	// givenActions counts the actions handed out; answers are the answers stored, by job id, and answered gets a
	// value as each arrives.
	givenActions int
	answers      map[int64]runner.ActionAnswer
	answered     chan struct{}
}

func (f *fakeJobs) TakeAction(ctx context.Context, _ string) (int64, runner.ActionRequest, bool, error) {
	f.mu.Lock()
	if f.givenActions < len(f.actions) {
		req := f.actions[f.givenActions]
		f.givenActions++
		id := int64(99 + f.givenActions)
		f.mu.Unlock()
		return id, req, true, nil
	}
	f.mu.Unlock()
	<-ctx.Done()
	return 0, runner.ActionRequest{}, false, nil
}

func (f *fakeJobs) AnswerAction(_ context.Context, _ string, jobID int64, answer runner.ActionAnswer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuseAnswers {
		return errors.New("job refused")
	}
	if f.answers == nil {
		f.answers = map[int64]runner.ActionAnswer{}
	}
	f.answers[jobID] = answer
	if f.answered != nil {
		f.answered <- struct{}{}
	}
	return nil
}

func (f *fakeJobs) Announce(_ context.Context, holder string, a runner.Announcement) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.announced = append(f.announced, fmt.Sprintf("%s:%d", holder, a.Places))
	f.unavailable = append(f.unavailable, a.Unavailable)
	return nil
}

func (f *fakeJobs) HeldPlaces(context.Context, string) (int, error) { return 0, nil }

func (f *fakeJobs) TakeJob(context.Context, string) (int64, runner.TurnRequest, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.takenAfter == nil {
		f.takenAfter = append([]string{}, f.announced...)
	}
	if f.failTakes > 0 {
		f.failTakes--
		return 0, runner.TurnRequest{}, false, errors.New("disk I/O error")
	}
	if f.given {
		return 0, runner.TurnRequest{}, false, nil
	}
	f.given = true
	return 1, f.req, true, nil
}

func (f *fakeJobs) ExtendJob(context.Context, string, int64) (time.Time, bool, *runner.TurnStop, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.last == 0 {
		return time.Now().Add(time.Minute), true, nil, nil
	}
	if f.refuseExtensions {
		return time.Time{}, false, nil, nil
	}
	return time.Now().Add(time.Minute), true, f.stop, nil
}

func (f *fakeJobs) ReportJob(_ context.Context, _ string, _, number int64, outputs []runner.Output, _ string,
	end *runner.TurnEnd,
) (bool, int64, *runner.TurnStop, error) {
	if number == 1 && f.holdFirst != nil {
		f.holdFirst()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case f.lose[number]:
		delete(f.lose, number)
		return false, 0, nil, nil
	case number <= f.last:
		return false, 0, nil, nil
	case number > f.last+1:
		f.refused = append(f.refused, number)
		return false, f.last + 1, nil, nil
	}
	f.last = number
	for _, o := range outputs {
		if o.Kind == runner.Text {
			f.texts = append(f.texts, o.Text)
		}
	}
	if end != nil {
		f.end = end
	}
	return true, 0, nil, nil
}

// claudeSaying is the stream-json of a claude turn that says each of texts, one line each, and ends with a result.
func claudeSaying(texts ...string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `{"type":"system","subtype":"init","session_id":"%s","tools":["Read"]}`+"\n", claudeSession)
	for i, text := range texts {
		fmt.Fprintf(&b, `{"type":"assistant","message":{"id":"msg_%d","content":[{"type":"text","text":"%s"}]},`+
			`"session_id":"%s"}`+"\n", i, text, claudeSession)
	}
	fmt.Fprintf(&b, `{"type":"result","subtype":"success","is_error":false,"result":"Done.","session_id":"%s",`+
		`"usage":{"input_tokens":1,"output_tokens":1}}`+"\n", claudeSession)
	return b.String()
}

func TestLocal_AnnouncesItsHolderAndPlacesBeforeItTakesAJob(t *testing.T) {
	// Given Jobs with no job for a local runner laptop of 3 places
	jobs := &fakeJobs{given: true}
	local := &runner.Local{Jobs: jobs, Work: &runner.Work{Home: t.TempDir()}, Holder: "laptop", Places: 3}

	// When the local runner runs until Jobs have no job for it
	if err := local.Run(t.Context()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Then it announced itself once, with its 3 places, before it asked for a job
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if diff := cmp.Diff([]string{"laptop:3"}, jobs.takenAfter); diff != "" {
		t.Errorf("announced before the first take (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"laptop:3"}, jobs.announced); diff != "" {
		t.Errorf("announced (-want +got):\n%s", diff)
	}
}

func TestLocal_AnnouncesWhyAProvidersProgramCannotBeStarted(t *testing.T) {
	// Given a local runner whose claude is a program that exists and whose codex names none
	claude, _ := fakeProgram(t, "")
	missing := filepath.Join(t.TempDir(), "codex")
	jobs := &fakeJobs{given: true}
	local := &runner.Local{Jobs: jobs, Work: &runner.Work{Home: t.TempDir(), ClaudeCommand: claude, CodexCommand: missing}}

	// When the local runner runs until Jobs have no job for it
	if err := local.Run(t.Context()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Then its announcement names codex alone as unavailable, with why it cannot be started
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if len(jobs.unavailable) != 1 {
		t.Fatalf("announcements = %d, want 1", len(jobs.unavailable))
	}
	got := jobs.unavailable[0]
	if _, ok := got["claude"]; ok || len(got) != 1 || !strings.HasPrefix(got["codex"], "cannot start codex: ") {
		t.Errorf("unavailable = %q, want codex alone, starting %q", got, "cannot start codex: ")
	}
}

func TestLocal_SendsAgainFromTheNumberARefusalExpects(t *testing.T) {
	// Given a job of G-1's run 1 whose claude says five things, and Jobs that lose report 3 the first time, so they
	// refuse report 4 expecting 3
	texts := []string{"one", "two", "three", "four", "five"}
	program, _ := fakeProgram(t, claudeSaying(texts...))
	work := &runner.Work{Home: t.TempDir(), ClaudeCommand: program}
	if err := os.MkdirAll(work.WorktreePath("G-1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := work.PrepareTmp(1); err != nil {
		t.Fatal(err)
	}
	jobs := &fakeJobs{
		req:  runner.TurnRequest{RunID: 1, Ref: "G-1", Provider: "claude", Prompt: "Go."},
		lose: map[int64]bool{3: true},
	}

	// When the local runner runs until Jobs have no more jobs and its turn has ended
	if err := (&runner.Local{Jobs: jobs, Work: work}).Run(t.Context()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Then report 4 was refused once, and every text is stored once in the order claude said it, with the turn's end
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if diff := cmp.Diff([]int64{4}, jobs.refused); diff != "" {
		t.Errorf("refused (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(texts, jobs.texts); diff != "" {
		t.Errorf("stored texts (-want +got):\n%s", diff)
	}
	if jobs.end == nil || !jobs.end.SawResult || jobs.end.LastMessage != "five" {
		t.Errorf("end = %+v, want a result with the last message five", jobs.end)
	}
}

func TestLocal_TakesTheNextJobAfterATakeFailed(t *testing.T) {
	// Given a job of G-1's run 1 whose claude says one thing, and Jobs whose first take fails
	program, _ := fakeProgram(t, claudeSaying("one"))
	work := &runner.Work{Home: t.TempDir(), ClaudeCommand: program}
	if err := os.MkdirAll(work.WorktreePath("G-1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := work.PrepareTmp(1); err != nil {
		t.Fatal(err)
	}
	jobs := &fakeJobs{
		req:       runner.TurnRequest{RunID: 1, Ref: "G-1", Provider: "claude", Prompt: "Go."},
		failTakes: 1,
	}

	// When the local runner, trying a failed take again after 10 ms, runs until Jobs have no more jobs
	local := &runner.Local{Jobs: jobs, Work: work, TakeRetry: 10 * time.Millisecond}
	if err := local.Run(t.Context()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Then it ran G-1's turn and sent its end
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if diff := cmp.Diff([]string{"one"}, jobs.texts); diff != "" {
		t.Errorf("stored texts (-want +got):\n%s", diff)
	}
	if jobs.end == nil || !jobs.end.SawResult {
		t.Errorf("end = %+v, want a result", jobs.end)
	}
}

func TestLocal_SendsEveryLineOfAProgramThatExitedWhileItsFirstReportWasUnanswered(t *testing.T) {
	// Given a job of G-1's run 1 whose claude prints 50 lines one at a time and exits, and Jobs that answer report 1
	// only twice process.DrainDelay after claude exited, when output still unread would no longer be read
	texts := make([]string, 50)
	for i := range texts {
		texts[i] = fmt.Sprintf("line %d", i+1)
	}
	dir := t.TempDir()
	exited := filepath.Join(dir, "exited")
	program := filepath.Join(dir, "agent")
	var script strings.Builder
	script.WriteString("#!/bin/sh\ncat >/dev/null\n")
	for line := range strings.Lines(claudeSaying(texts...)) {
		fmt.Fprintf(&script, "echo '%s'\n", strings.TrimSuffix(line, "\n"))
	}
	fmt.Fprintf(&script, "touch '%s'\n", exited)
	if err := os.WriteFile(program, []byte(script.String()), 0o700); err != nil {
		t.Fatal(err)
	}
	work := &runner.Work{Home: t.TempDir(), ClaudeCommand: program}
	if err := os.MkdirAll(work.WorktreePath("G-1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := work.PrepareTmp(1); err != nil {
		t.Fatal(err)
	}
	jobs := &fakeJobs{
		req: runner.TurnRequest{RunID: 1, Ref: "G-1", Provider: "claude", Prompt: "Go."},
		holdFirst: func() {
			waitForFile(t, exited)
			// The drain delay is real time after the exit, so only a real wait past it shows output kept.
			time.Sleep(2 * process.DrainDelay)
		},
	}

	// When the local runner runs until Jobs have no more jobs and its turn has ended
	if err := (&runner.Local{Jobs: jobs, Work: work}).Run(t.Context()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Then every text is stored in the order claude said it, and the turn's end saw claude's result
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if diff := cmp.Diff(texts, jobs.texts); diff != "" {
		t.Errorf("stored texts (-want +got):\n%s", diff)
	}
	if jobs.end == nil || !jobs.end.SawResult {
		t.Errorf("end = %+v, want one that saw claude's result", jobs.end)
	}
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("%s never appeared", path)
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// pausingClaude is Work for G-1's run 1 whose claude says one, waits 20 s, then says two.
func pausingClaude(t *testing.T) *runner.Work {
	t.Helper()
	program := filepath.Join(t.TempDir(), "agent")
	script := "#!/bin/sh\ncat >/dev/null\ncat <<'EOF'\n" + claudeSaying("one") + "EOF\nsleep 20\ncat <<'EOF'\n" +
		claudeSaying("two") + "EOF\n"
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
	return work
}

func TestLocal_KillsTheTurnAndSendsItsLastReportWhenAnExtensionAnswersAStop(t *testing.T) {
	// Given a job of G-1's run 1 whose claude says one, waits 20 s, then says two, and Jobs that answer every
	// extension with a stop once claude said one
	work := pausingClaude(t)
	jobs := &fakeJobs{
		req:  runner.TurnRequest{RunID: 1, Ref: "G-1", Provider: "claude", Prompt: "Go."},
		stop: &runner.TurnStop{Cause: runner.StopRequested, Reason: "It loops"},
	}

	// When the local runner, extending at most every 10 ms, runs until Jobs have no more jobs and its turn has ended
	started := time.Now()
	if err := (&runner.Local{Jobs: jobs, Work: work, ExtendEvery: 10 * time.Millisecond}).Run(t.Context()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Then claude was killed before it said two, well inside its 20 s pause, and the turn's end was sent as the last
	// report
	if took := time.Since(started); took > 10*time.Second {
		t.Errorf("Run took %s, want claude killed well before its 20 s pause ended", took)
	}
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if diff := cmp.Diff([]string{"one"}, jobs.texts); diff != "" {
		t.Errorf("stored texts (-want +got):\n%s", diff)
	}
	if jobs.end == nil {
		t.Error("no last report with the turn's end was sent")
	}
}

func TestLocal_StopsTheTurnWhenAnExtensionOfItsLeaseIsRefused(t *testing.T) {
	// Given a job of G-1's run 1 whose claude says one, waits 20 s, then says two, and Jobs that refuse every
	// extension of the job's lease once claude said one
	work := pausingClaude(t)
	jobs := &fakeJobs{
		req:              runner.TurnRequest{RunID: 1, Ref: "G-1", Provider: "claude", Prompt: "Go."},
		refuseExtensions: true,
	}

	// When the local runner, extending every 10 ms, runs until Jobs have no more jobs and its turn has ended
	if err := (&runner.Local{Jobs: jobs, Work: work, ExtendEvery: 10 * time.Millisecond}).Run(t.Context()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Then the turn was stopped before claude said two
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if diff := cmp.Diff([]string{"one"}, jobs.texts); diff != "" {
		t.Errorf("stored texts (-want +got):\n%s", diff)
	}
}

// waitForAnswers waits up to 10 s for n answers to arrive at jobs.
func waitForAnswers(t *testing.T, jobs *fakeJobs, n int) {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for range n {
		select {
		case <-jobs.answered:
		case <-timeout:
			t.Errorf("fewer than %d actions were answered in 10 s", n)
			return
		}
	}
}

func TestLocal_AnswersActionsWhileATurnHoldsItsOnlyPlace(t *testing.T) {
	// Given a turn of G-1's run 1 holding Local's only place, whose first report waits for two actions' answers and
	// whose extensions then answer a stop, and two actions: whether G-1's worktree, holding a file, exists, and one of
	// an unknown kind
	work := pausingClaude(t)
	writeFile(t, filepath.Join(work.WorktreePath("G-1"), "a.txt"), "a\n")
	jobs := &fakeJobs{
		req:  runner.TurnRequest{RunID: 1, Ref: "G-1", Provider: "claude", Prompt: "Go."},
		stop: &runner.TurnStop{Cause: runner.StopRequested, Reason: "Done"},
		actions: []runner.ActionRequest{
			{Kind: runner.ActionExists, Ref: "G-1"},
			{Kind: "nope", Ref: "G-1"},
		},
		answered: make(chan struct{}, 2),
	}
	jobs.holdFirst = func() { waitForAnswers(t, jobs, 2) }

	// When the local runner of one place runs until Jobs have no more jobs and its turn has ended
	local := &runner.Local{Jobs: jobs, Work: work, Places: 1, ExtendEvery: 10 * time.Millisecond}
	if err := local.Run(t.Context()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Then both actions were answered with what Work did, while the turn was still going
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	want := map[int64]runner.ActionAnswer{100: {Bool: true}, 101: {Failure: `unknown action kind "nope"`}}
	if diff := cmp.Diff(want, jobs.answers); diff != "" {
		t.Errorf("answers (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"one"}, jobs.texts); diff != "" {
		t.Errorf("stored texts (-want +got):\n%s", diff)
	}
}

func TestLocal_EndsAnActionAtItsTimeLimit(t *testing.T) {
	// Given a summary whose claude sleeps 20 s, as an action of a 200 ms time limit
	program := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nsleep 20\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	work := &runner.Work{Home: t.TempDir(), ClaudeCommand: program}
	if err := os.MkdirAll(work.WorktreePath("G-1"), 0o700); err != nil {
		t.Fatal(err)
	}
	jobs := &fakeJobs{
		given: true,
		actions: []runner.ActionRequest{{
			Kind: runner.ActionSummarize, Ref: "G-1", TimeLimit: 200 * time.Millisecond,
			Summary: runner.SummaryRequest{Ref: "G-1", Prompt: []byte("Sum up."), TimeLimit: time.Minute},
		}},
		answered: make(chan struct{}, 1),
	}

	// When the local runner runs until the action is answered
	started := time.Now()
	if err := (&runner.Local{Jobs: jobs, Work: work}).Run(t.Context()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	waitForAnswers(t, jobs, 1)

	// Then the action was answered with a failure well inside claude's 20 s
	if took := time.Since(started); took > 10*time.Second {
		t.Errorf("the action took %s, want it ended at its 200 ms limit", took)
	}
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if a := jobs.answers[100]; a.Failure == "" {
		t.Errorf("answer = %+v, want a failure", a)
	}
}

func TestLocal_LogsARefusedAnswer(t *testing.T) {
	// Given an action whose answer Jobs refuse
	var logs strings.Builder
	var logsMu sync.Mutex
	jobs := &fakeJobs{given: true, refuseAnswers: true, actions: []runner.ActionRequest{{Kind: "nope", Ref: "G-1"}}}
	logger := slog.New(slog.NewTextHandler(lockedWriter{w: &logs, mu: &logsMu}, nil))

	// When the local runner runs until it has carried the action out
	local := &runner.Local{Jobs: jobs, Work: &runner.Work{Home: t.TempDir()}, Logger: logger}
	if err := local.Run(t.Context()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Then the refusal is logged
	logsMu.Lock()
	defer logsMu.Unlock()
	if !strings.Contains(logs.String(), "answer an action") || !strings.Contains(logs.String(), "job refused") {
		t.Errorf("logs = %q, want the refused answer", logs.String())
	}
}

type lockedWriter struct {
	w  *strings.Builder
	mu *sync.Mutex
}

func (l lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// unansweredReports hands out one job of turn req, extends its lease, and never answers a report: each waits until
// its context ends. attempts gets each report's number as it is sent, negative for one carrying the turn's end.
type unansweredReports struct {
	req      runner.TurnRequest
	given    bool
	attempts chan int64
}

func (u *unansweredReports) Announce(context.Context, string, runner.Announcement) error { return nil }

func (u *unansweredReports) HeldPlaces(context.Context, string) (int, error) { return 0, nil }

func (u *unansweredReports) TakeJob(ctx context.Context, _ string) (int64, runner.TurnRequest, bool, error) {
	if !u.given {
		u.given = true
		return 1, u.req, true, nil
	}
	<-ctx.Done()
	return 0, runner.TurnRequest{}, false, nil
}

func (u *unansweredReports) ExtendJob(context.Context, string, int64) (time.Time, bool, *runner.TurnStop, error) {
	return time.Now().Add(time.Minute), true, nil, nil
}

func (u *unansweredReports) ReportJob(ctx context.Context, _ string, _, number int64, _ []runner.Output, _ string,
	end *runner.TurnEnd,
) (bool, int64, *runner.TurnStop, error) {
	if end != nil {
		number = -number
	}
	u.attempts <- number
	<-ctx.Done()
	return false, 0, nil, ctx.Err()
}

func (u *unansweredReports) TakeAction(ctx context.Context, _ string) (int64, runner.ActionRequest, bool, error) {
	<-ctx.Done()
	return 0, runner.ActionRequest{}, false, nil
}

func (u *unansweredReports) AnswerAction(context.Context, string, int64, runner.ActionAnswer) error {
	return nil
}

func TestLocal_ReturnsWithinTheShutdownLimitAfterTryingTheLastReportWhenReportsAreNeverAnswered(t *testing.T) {
	// Given a job of G-1's run 1 whose claude says one, then waits 20 s, Jobs that never answer a report, and a local
	// runner with a shutdown report limit of 300 ms whose first report is under way
	work := pausingClaude(t)
	jobs := &unansweredReports{
		req:      runner.TurnRequest{RunID: 1, Ref: "G-1", Provider: "claude", Prompt: "Go."},
		attempts: make(chan int64, 16),
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ran := make(chan error, 1)
	go func() {
		ran <- (&runner.Local{Jobs: jobs, Work: work, ShutdownReportLimit: 300 * time.Millisecond}).Run(ctx)
	}()
	if first := <-jobs.attempts; first != 1 {
		t.Fatalf("first report sent = %d, want 1", first)
	}

	// When the runner's context ends
	cancel()
	ended := time.Now()

	// Then Run returns within a few limits, well before claude's pause ends, having tried the turn's end once, as
	// report 4 after the three lines claude printed, none of which is dropped
	select {
	case err := <-ran:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return within 10 s after its context ended")
	}
	if took := time.Since(ended); took > 5*time.Second {
		t.Errorf("Run returned %s after its context ended, want within a few shutdown limits", took)
	}
	close(jobs.attempts)
	var ends []int64
	for n := range jobs.attempts {
		if n < 0 {
			ends = append(ends, -n)
		}
	}
	if diff := cmp.Diff([]int64{4}, ends); diff != "" {
		t.Errorf("reports sent with the turn's end (-want +got):\n%s", diff)
	}
}

func TestLocal_StartsNoTurnOfAJobTakenAsItsContextEnded(t *testing.T) {
	// Given Jobs that hand out a job of G-1's run 1 to a take whose context has ended, and a local runner
	jobs := &unansweredReports{
		req:      runner.TurnRequest{RunID: 1, Ref: "G-1", Provider: "claude", Prompt: "Go."},
		attempts: make(chan int64, 16),
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	// When the runner runs on that ended context
	err := (&runner.Local{Jobs: jobs, Work: pausingClaude(t), ShutdownReportLimit: 300 * time.Millisecond}).Run(ctx)
	// Then it returns having sent no report
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	close(jobs.attempts)
	var sent []int64
	for n := range jobs.attempts {
		sent = append(sent, n)
	}
	if len(sent) != 0 {
		t.Errorf("reports sent = %v, want none", sent)
	}
}

// slowReports hand out one job and answer each of its reports after delay, the first only once released is closed.
// ended gets a value when the turn's end is sent.
type slowReports struct {
	unansweredReports
	delay    time.Duration
	released chan struct{}
	ended    chan struct{}
}

func (s *slowReports) ReportJob(ctx context.Context, _ string, _, number int64, _ []runner.Output, _ string,
	end *runner.TurnEnd,
) (bool, int64, *runner.TurnStop, error) {
	if end != nil {
		s.ended <- struct{}{}
	}
	if number == 1 {
		s.attempts <- number
		<-s.released
	}
	select {
	case <-time.After(s.delay):
		return true, 0, nil, nil
	case <-ctx.Done():
		return false, 0, nil, ctx.Err()
	}
}

func TestLocal_GivesTheReportsSentAfterShutdownOneLimitTogetherAndTheTurnsEndItsOwn(t *testing.T) {
	// Given a job whose claude says twelve things, then waits 20 s, Jobs that take 400 ms to answer each report, and a
	// local runner with a shutdown report limit of 500 ms whose first report is held until its context ended
	program := filepath.Join(t.TempDir(), "agent")
	texts := strings.Split("a b c d e f g h i j k l", " ")
	script := "#!/bin/sh\ncat >/dev/null\ncat <<'EOF'\n" + claudeSaying(texts...) + "EOF\nsleep 20\n"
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
	jobs := &slowReports{
		unansweredReports: unansweredReports{
			req:      runner.TurnRequest{RunID: 1, Ref: "G-1", Provider: "claude", Prompt: "Go."},
			attempts: make(chan int64, 64),
		},
		delay:    400 * time.Millisecond,
		released: make(chan struct{}),
		ended:    make(chan struct{}, 1),
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ran := make(chan error, 1)
	go func() {
		ran <- (&runner.Local{Jobs: jobs, Work: work, ShutdownReportLimit: 500 * time.Millisecond}).Run(ctx)
	}()
	<-jobs.attempts

	// When the runner's context ends and the first report is let through
	cancel()
	ended := time.Now()
	close(jobs.released)

	// Then Run returns within twice the limit and some slack, well before twelve slow reports could be answered,
	// having sent the turn's end
	select {
	case err := <-ran:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return within 10 s after its context ended")
	}
	if took := time.Since(ended); took > 2500*time.Millisecond {
		t.Errorf("Run returned %s after its context ended, want within twice the shutdown limit", took)
	}
	select {
	case <-jobs.ended:
	default:
		t.Error("the turn's end was never sent")
	}
}

// unansweredAnswers hand out one action and never answer its answer: it waits until its context ends, as an answer
// sent again to an engine that is gone. answering gets a value when the answer is sent.
type unansweredAnswers struct {
	given     bool
	answering chan struct{}
}

func (u *unansweredAnswers) Announce(context.Context, string, runner.Announcement) error { return nil }

func (u *unansweredAnswers) HeldPlaces(context.Context, string) (int, error) { return 0, nil }

func (u *unansweredAnswers) TakeJob(ctx context.Context, _ string) (int64, runner.TurnRequest, bool, error) {
	<-ctx.Done()
	return 0, runner.TurnRequest{}, false, nil
}

func (u *unansweredAnswers) ExtendJob(context.Context, string, int64) (time.Time, bool, *runner.TurnStop, error) {
	return time.Time{}, false, nil, nil
}

func (u *unansweredAnswers) ReportJob(context.Context, string, int64, int64, []runner.Output, string,
	*runner.TurnEnd,
) (bool, int64, *runner.TurnStop, error) {
	return true, 0, nil, nil
}

func (u *unansweredAnswers) TakeAction(ctx context.Context, _ string) (int64, runner.ActionRequest, bool, error) {
	if !u.given {
		u.given = true
		return 100, runner.ActionRequest{Kind: "nope", Ref: "G-1"}, true, nil
	}
	<-ctx.Done()
	return 0, runner.ActionRequest{}, false, nil
}

func (u *unansweredAnswers) AnswerAction(ctx context.Context, _ string, _ int64, _ runner.ActionAnswer) error {
	u.answering <- struct{}{}
	<-ctx.Done()
	return ctx.Err()
}

func TestLocal_ReturnsWithinTheShutdownLimitWhenAnActionsAnswerIsNeverAnswered(t *testing.T) {
	// Given Jobs that never answer an action's answer, and a local runner with a shutdown report limit of 300 ms whose
	// answer to its one action is under way
	jobs := &unansweredAnswers{answering: make(chan struct{}, 1)}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ran := make(chan error, 1)
	go func() {
		local := &runner.Local{Jobs: jobs, Work: &runner.Work{Home: t.TempDir()}, ShutdownReportLimit: 300 * time.Millisecond}
		ran <- local.Run(ctx)
	}()
	<-jobs.answering

	// When the runner's context ends
	cancel()

	// Then Run returns
	select {
	case err := <-ran:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return within 10 s after its context ended")
	}
}

func TestLocal_WithARelayGivesTheAgentOnlyTheRelaysAddressAndNoneOfItsHiddenVariables(t *testing.T) {
	for _, provider := range []string{factory.ProviderClaude, factory.ProviderCodex} {
		t.Run(provider, func(t *testing.T) {
			// Given a runner with a relay whose runner key and engine address are in hidden variables, and a job
			// whose MCP endpoint is at the engine
			t.Setenv("SCHEMATICX_RUNNER_KEY", "the-runners-key")
			t.Setenv("SCHEMATICX_TEST_ENGINE", "http://engine.invalid:8080")
			program, records := fakeProgram(t, claudeSaying("Hi."))
			work := &runner.Work{
				Home: t.TempDir(), ClaudeCommand: program, CodexCommand: program,
				HiddenEnvs: []string{"SCHEMATICX_RUNNER_KEY", "SCHEMATICX_TEST_ENGINE"},
			}
			if err := os.MkdirAll(work.WorktreePath("G-1"), 0o700); err != nil {
				t.Fatal(err)
			}
			jobs := &fakeJobs{req: runner.TurnRequest{
				RunID: 7, Ref: "G-1", Provider: provider, Prompt: "Do it.",
				MCPURL: "http://engine.invalid:8080/mcp/the-runs-token", TimeLimit: time.Minute,
			}}
			relay := &runner.Relay{Engine: "http://engine.invalid:8080"}
			local := &runner.Local{Jobs: jobs, Work: work, Relay: relay}

			// When the runner runs the job's turn
			if err := local.Run(t.Context()); err != nil {
				t.Fatalf("Run: %v", err)
			}

			// Then the agent's arguments name the relay's endpoint and not the engine's, and its environment holds
			// neither the runner key nor the engine's address
			args := readRecord(t, records, "args")
			if !strings.Contains(args, relay.URL()+"/mcp/") || strings.Contains(args, "engine.invalid") ||
				strings.Contains(args, "the-runs-token") {
				t.Errorf("args = %q, want the relay's endpoint at %s and nothing of the engine's", args, relay.URL())
			}
			env := readRecord(t, records, "env")
			for line := range strings.SplitSeq(env, "\n") {
				if strings.Contains(line, "the-runners-key") || strings.Contains(line, "engine.invalid") {
					t.Errorf("env holds %q, want neither the runner key nor the engine's address", line)
				}
			}
		})
	}
}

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
