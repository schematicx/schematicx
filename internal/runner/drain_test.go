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

	"github.com/schematicx/schematicx/internal/runner"
)

// drainingJobs hands out one job of turn req, then waits for the context of each take to end, stores its reports in
// order, and answers that held runs hold the runner's places.
type drainingJobs struct {
	req runner.TurnRequest

	mu        sync.Mutex
	held      int
	takes     int
	draining  bool
	texts     []string
	end       *runner.TurnEnd
	ended     chan struct{}
	askedHeld chan struct{}
}

func newDrainingJobs(req runner.TurnRequest) *drainingJobs {
	return &drainingJobs{req: req, held: 1, ended: make(chan struct{}), askedHeld: make(chan struct{}, 1)}
}

func (d *drainingJobs) Announce(_ context.Context, _ string, a runner.Announcement) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.draining = a.Draining
	return nil
}

func (d *drainingJobs) HeldPlaces(context.Context, string) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.end != nil {
		select {
		case d.askedHeld <- struct{}{}:
		default:
		}
	}
	return d.held, nil
}

func (d *drainingJobs) setHeld(n int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.held = n
}

func (d *drainingJobs) TakeJob(ctx context.Context, _ string) (int64, runner.TurnRequest, bool, error) {
	d.mu.Lock()
	d.takes++
	first := d.takes == 1
	d.mu.Unlock()
	if first {
		return 1, d.req, true, nil
	}
	<-ctx.Done()
	return 0, runner.TurnRequest{}, false, nil
}

func (d *drainingJobs) ExtendJob(context.Context, string, int64) (time.Time, bool, *runner.TurnStop, error) {
	return time.Now().Add(time.Minute), true, nil, nil
}

func (d *drainingJobs) ReportJob(_ context.Context, _ string, _, _ int64, outputs []runner.Output, _ string,
	end *runner.TurnEnd,
) (bool, int64, *runner.TurnStop, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, o := range outputs {
		if o.Kind == runner.Text {
			d.texts = append(d.texts, o.Text)
		}
	}
	if end != nil {
		d.end = end
		close(d.ended)
	}
	return true, 0, nil, nil
}

func (d *drainingJobs) TakeAction(ctx context.Context, _ string) (int64, runner.ActionRequest, bool, error) {
	<-ctx.Done()
	return 0, runner.ActionRequest{}, false, nil
}

func (d *drainingJobs) AnswerAction(context.Context, string, int64, runner.ActionAnswer) error {
	return nil
}

func (d *drainingJobs) isDraining() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.draining
}

// gatedClaude is Work for G-1's run 1 whose claude says one, touches started, waits for release to exist, then says
// two.
func gatedClaude(t *testing.T, started, release string) *runner.Work {
	t.Helper()
	program := filepath.Join(t.TempDir(), "agent")
	script := "#!/bin/sh\ncat >/dev/null\ncat <<'EOF'\n" + claudeSaying("one") + "EOF\ntouch '" + started +
		"'\nwhile [ ! -e '" + release + "' ]; do sleep 0.01; done\ncat <<'EOF'\n" + claudeSaying("two") + "EOF\n"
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

func waitUntil(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen in 10 s", what)
		}
	}
}

func TestLocal_DrainLetsTheRunningTurnFinishAndReturnsOnceNoPlaceIsHeld(t *testing.T) {
	// Given a local runner running a job of G-1's run 1 whose claude says one and waits to be released, and Jobs that
	// count one place held
	dir := t.TempDir()
	started, release := filepath.Join(dir, "started"), filepath.Join(dir, "release")
	jobs := newDrainingJobs(runner.TurnRequest{RunID: 1, Ref: "G-1", Provider: "claude", Prompt: "Go."})
	drain := make(chan struct{})
	local := &runner.Local{
		Jobs: jobs, Work: gatedClaude(t, started, release), Drain: drain, DrainPoll: 5 * time.Millisecond,
	}
	returned := make(chan error, 1)
	go func() { returned <- local.Run(t.Context()) }()
	waitForFile(t, started)

	// When it drains, claude is released, and Jobs count no place held only after the turn's end was reported
	close(drain)
	waitUntil(t, "the draining announcement", jobs.isDraining)
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	<-jobs.ended
	for range 2 {
		select {
		case <-jobs.askedHeld:
		case err := <-returned:
			t.Fatalf("Run returned %v while a place was still held", err)
		case <-time.After(10 * time.Second):
			t.Fatal("the draining runner stopped asking how many places are held while one was")
		}
	}
	jobs.setHeld(0)

	// Then the turn said both lines and reported its end, Run returns without error, and no other job was taken
	select {
	case err := <-returned:
		if err != nil {
			t.Errorf("Run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return once no place was held")
	}
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if diff := cmp.Diff([]string{"one", "two"}, jobs.texts); diff != "" {
		t.Errorf("stored texts (-want +got):\n%s", diff)
	}
	if jobs.end == nil || jobs.end.StartFailure != "" {
		t.Errorf("the turn's end = %+v, want one that started", jobs.end)
	}
}

func TestLocal_CancelDuringADrainStopsTheTurn(t *testing.T) {
	// Given a draining local runner whose job of G-1's run 1 has a claude that said one and waits 20 s before two
	jobs := newDrainingJobs(runner.TurnRequest{RunID: 1, Ref: "G-1", Provider: "claude", Prompt: "Go."})
	drain := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	local := &runner.Local{Jobs: jobs, Work: pausingClaude(t), Drain: drain, DrainPoll: 5 * time.Millisecond}
	returned := make(chan error, 1)
	go func() { returned <- local.Run(ctx) }()
	waitUntil(t, "claude saying one", func() bool {
		jobs.mu.Lock()
		defer jobs.mu.Unlock()
		return len(jobs.texts) == 1
	})
	close(drain)
	waitUntil(t, "the draining announcement", jobs.isDraining)

	// When Run's context is cancelled
	cancel()

	// Then Run returns well inside claude's 20 s pause, having reported the turn's end without two
	select {
	case err := <-returned:
		if err != nil {
			t.Errorf("Run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the cancel")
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

// unreachableJobs is drainingJobs whose announcements never arrive, as at an engine that is away: each waits for its
// context to end, after telling announcing it began.
type unreachableJobs struct {
	*drainingJobs
	announcing chan struct{}
}

func (u *unreachableJobs) Announce(ctx context.Context, _ string, _ runner.Announcement) error {
	select {
	case u.announcing <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestLocal_DrainBeforeTheFirstAnnouncementArrivedReturnsWithoutTakingAJob(t *testing.T) {
	// Given a local runner announcing itself to an engine that is away
	jobs := &unreachableJobs{
		drainingJobs: newDrainingJobs(runner.TurnRequest{RunID: 1, Ref: "G-1", Provider: "claude", Prompt: "Go."}),
		announcing:   make(chan struct{}, 1),
	}
	drain := make(chan struct{})
	local := &runner.Local{
		Jobs: jobs, Work: pausingClaude(t), Drain: drain, DrainPoll: 5 * time.Millisecond,
		ShutdownReportLimit: 50 * time.Millisecond,
	}
	returned := make(chan error, 1)
	go func() { returned <- local.Run(t.Context()) }()
	<-jobs.announcing

	// When it drains
	close(drain)

	// Then Run returns without error and without having taken a job
	select {
	case err := <-returned:
		if err != nil {
			t.Errorf("Run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the drain while its announcement was under way")
	}
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if jobs.takes != 0 {
		t.Errorf("takes = %d, want none", jobs.takes)
	}
}

// lostAnswerJobs is drainingJobs at an engine that stores the first announcement and never answers it, answers the
// later ones, and hands out no job.
type lostAnswerJobs struct {
	*drainingJobs
	announcing chan struct{}
	announces  int
}

func (l *lostAnswerJobs) Announce(ctx context.Context, holder string, a runner.Announcement) error {
	if err := l.drainingJobs.Announce(ctx, holder, a); err != nil {
		return err
	}
	l.mu.Lock()
	l.announces++
	first := l.announces == 1
	l.mu.Unlock()
	if !first {
		return nil
	}
	l.announcing <- struct{}{}
	<-ctx.Done()
	return ctx.Err()
}

func (l *lostAnswerJobs) TakeJob(ctx context.Context, _ string) (int64, runner.TurnRequest, bool, error) {
	<-ctx.Done()
	return 0, runner.TurnRequest{}, false, nil
}

func TestLocal_DrainWhileTheEngineHoldsTheAnswerToTheFirstAnnouncementAnnouncesTheRunnerDraining(t *testing.T) {
	// Given a local runner whose first announcement the engine took without its answer arriving
	jobs := &lostAnswerJobs{drainingJobs: newDrainingJobs(runner.TurnRequest{}), announcing: make(chan struct{}, 1)}
	jobs.setHeld(0)
	drain := make(chan struct{})
	local := &runner.Local{Jobs: jobs, Work: pausingClaude(t), Drain: drain, DrainPoll: 5 * time.Millisecond}
	returned := make(chan error, 1)
	go func() { returned <- local.Run(t.Context()) }()
	<-jobs.announcing

	// When it drains
	close(drain)

	// Then the engine learns that the runner drains, and Run returns without error
	select {
	case err := <-returned:
		if err != nil {
			t.Errorf("Run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the drain")
	}
	if !jobs.isDraining() {
		t.Error("the engine's last announcement of the runner is not draining; want draining")
	}
}

// keyRefusingJobs is drainingJobs at an engine that refuses the runner's key once it announces itself draining.
type keyRefusingJobs struct {
	*drainingJobs
	noJob bool
}

func (k *keyRefusingJobs) Announce(ctx context.Context, holder string, a runner.Announcement) error {
	if a.Draining {
		return fmt.Errorf("announce %s: %w: %w: announce answered 401: the runner key is missing or wrong", holder,
			runner.ErrCallRefused, runner.ErrWrongKey)
	}
	return k.drainingJobs.Announce(ctx, holder, a)
}

func (k *keyRefusingJobs) TakeJob(ctx context.Context, holder string) (int64, runner.TurnRequest, bool, error) {
	if k.noJob {
		k.mu.Lock()
		k.takes++
		k.mu.Unlock()
		<-ctx.Done()
		return 0, runner.TurnRequest{}, false, nil
	}
	return k.drainingJobs.TakeJob(ctx, holder)
}

func TestLocal_DrainWithNoTurnEndsWhenTheEngineRefusesTheKey(t *testing.T) {
	// Given a local runner taking jobs and running no turn, at an engine that refuses its key once it announces itself
	// draining
	jobs := &keyRefusingJobs{drainingJobs: newDrainingJobs(runner.TurnRequest{}), noJob: true}
	drain := make(chan struct{})
	local := &runner.Local{Jobs: jobs, Work: pausingClaude(t), Drain: drain, DrainPoll: 5 * time.Millisecond}
	returned := make(chan error, 1)
	go func() { returned <- local.Run(t.Context()) }()
	waitUntil(t, "the runner taking jobs", jobs.taking)

	// When it drains
	close(drain)

	// Then Run returns an error of the refused key
	select {
	case err := <-returned:
		if !errors.Is(err, runner.ErrWrongKey) {
			t.Errorf("Run: %v, want runner.ErrWrongKey", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the engine refused the key")
	}
}

// heldThenRefusingJobs is keyRefusingJobs at an engine that never answers the announcement without draining.
type heldThenRefusingJobs struct {
	*keyRefusingJobs
	announcing chan struct{}
}

func (h *heldThenRefusingJobs) Announce(ctx context.Context, holder string, a runner.Announcement) error {
	if a.Draining {
		return h.keyRefusingJobs.Announce(ctx, holder, a)
	}
	h.announcing <- struct{}{}
	<-ctx.Done()
	return ctx.Err()
}

func TestLocal_DrainDuringTheFirstAnnouncementEndsWithTheRefusedKey(t *testing.T) {
	// Given a local runner whose first announcement waits for its answer, at an engine that refuses its key once it
	// announces itself draining
	jobs := &heldThenRefusingJobs{
		keyRefusingJobs: &keyRefusingJobs{drainingJobs: newDrainingJobs(runner.TurnRequest{}), noJob: true},
		announcing:      make(chan struct{}, 1),
	}
	drain := make(chan struct{})
	local := &runner.Local{Jobs: jobs, Work: pausingClaude(t), Drain: drain, DrainPoll: 5 * time.Millisecond}
	returned := make(chan error, 1)
	go func() { returned <- local.Run(t.Context()) }()
	select {
	case <-jobs.announcing:
	case err := <-returned:
		t.Fatalf("Run returned %v before it announced the runner", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the runner did not announce itself")
	}

	// When it drains
	close(drain)

	// Then Run returns an error of the refused key
	select {
	case err := <-returned:
		if !errors.Is(err, runner.ErrWrongKey) {
			t.Errorf("Run: %v, want runner.ErrWrongKey", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the engine refused the key")
	}
}

// refusedAsDrainingJobs is drainingJobs at an engine whose refusal of the key in the first announcement arrives just as
// the drain cancels it, and that is away afterwards.
type refusedAsDrainingJobs struct {
	*drainingJobs
	announcing chan struct{}
}

func (r *refusedAsDrainingJobs) Announce(ctx context.Context, holder string, a runner.Announcement) error {
	if a.Draining {
		return fmt.Errorf("announce %s: %w", holder, context.DeadlineExceeded)
	}
	r.announcing <- struct{}{}
	<-ctx.Done()
	return fmt.Errorf("%w: %w: announce answered 401", runner.ErrCallRefused, runner.ErrWrongKey)
}

func TestLocal_DrainKeepsTheRefusedKeyOfTheFirstAnnouncementItCancels(t *testing.T) {
	// Given a local runner whose first announcement is refused for its key just as a drain cancels it, at an engine
	// that is away afterwards
	jobs := &refusedAsDrainingJobs{
		drainingJobs: newDrainingJobs(runner.TurnRequest{}), announcing: make(chan struct{}, 1),
	}
	drain := make(chan struct{})
	local := &runner.Local{Jobs: jobs, Work: pausingClaude(t), Drain: drain, DrainPoll: 5 * time.Millisecond}
	returned := make(chan error, 1)
	go func() { returned <- local.Run(t.Context()) }()
	select {
	case <-jobs.announcing:
	case err := <-returned:
		t.Fatalf("Run returned %v before it announced the runner", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the runner did not announce itself")
	}

	// When it drains
	close(drain)

	// Then Run returns an error of the refused key
	select {
	case err := <-returned:
		if !errors.Is(err, runner.ErrWrongKey) {
			t.Errorf("Run: %v, want runner.ErrWrongKey", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the engine refused the key")
	}
}

// lateActionJobs is keyRefusingJobs at an engine whose answer to a take, an action saving G-1's design file, arrives
// only once the take's context ended.
type lateActionJobs struct {
	*keyRefusingJobs
	asked   chan struct{}
	actions int
}

func newLateActionJobs() *lateActionJobs {
	return &lateActionJobs{
		keyRefusingJobs: &keyRefusingJobs{drainingJobs: newDrainingJobs(runner.TurnRequest{}), noJob: true},
		asked:           make(chan struct{}, 1),
	}
}

func (l *lateActionJobs) waitAsked(t *testing.T) {
	t.Helper()
	select {
	case <-l.asked:
	case <-time.After(10 * time.Second):
		t.Fatal("the runner did not ask for an action")
	}
}

func (l *lateActionJobs) answered() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.actions
}

func (l *lateActionJobs) TakeAction(ctx context.Context, _ string) (int64, runner.ActionRequest, bool, error) {
	select {
	case l.asked <- struct{}{}:
	default:
	}
	<-ctx.Done()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.actions++
	return 1, runner.ActionRequest{
		Kind: runner.ActionSaveDesignFile, Ref: "G-1", Name: "app.html", Content: []byte("late"),
	}, l.actions == 1, nil
}

func TestLocal_DrainCarriesOutNoActionTakenAsTheEngineRefusesTheKey(t *testing.T) {
	// Given a local runner with G-1's design folder, whose take of an action saving a design file is answered only
	// once the engine refused the key of its drain
	jobs := newLateActionJobs()
	work := pausingClaude(t)
	design := filepath.Join(work.WorktreePath("G-1"), "design")
	if err := os.MkdirAll(design, 0o700); err != nil {
		t.Fatal(err)
	}
	drain := make(chan struct{})
	local := &runner.Local{Jobs: jobs, Work: work, Drain: drain, DrainPoll: 5 * time.Millisecond}
	returned := make(chan error, 1)
	go func() { returned <- local.Run(t.Context()) }()
	jobs.waitAsked(t)

	// When it drains
	close(drain)
	select {
	case err := <-returned:
		if !errors.Is(err, runner.ErrWrongKey) {
			t.Fatalf("Run: %v, want runner.ErrWrongKey", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the engine refused the key")
	}

	// Then the design file was not saved, though the runner got the action
	if jobs.answered() == 0 {
		t.Error("the runner got no action")
	}
	if _, err := os.Stat(filepath.Join(design, "app.html")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stat of the design file: %v, want it not saved", err)
	}
}

func TestLocal_DrainLogsTheRefusedKeyOnceNamingItsVariable(t *testing.T) {
	// Given a local runner whose key came from SCHEMATICX_RUNNER_KEY, and whose take of an action is answered only once
	// the engine refused the key of its drain
	jobs := newLateActionJobs()
	var logs strings.Builder
	var logsMu sync.Mutex
	drain := make(chan struct{})
	local := &runner.Local{
		Jobs: jobs, Work: pausingClaude(t), Drain: drain, DrainPoll: 5 * time.Millisecond,
		KeyEnv: "SCHEMATICX_RUNNER_KEY", Logger: slog.New(slog.NewTextHandler(lockedWriter{w: &logs, mu: &logsMu}, nil)),
	}
	returned := make(chan error, 1)
	go func() { returned <- local.Run(t.Context()) }()
	jobs.waitAsked(t)

	// When it drains
	close(drain)
	select {
	case err := <-returned:
		if !errors.Is(err, runner.ErrWrongKey) {
			t.Fatalf("Run: %v, want runner.ErrWrongKey", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the engine refused the key")
	}

	// Then one line tells of the refused key, and it names the variable
	logsMu.Lock()
	defer logsMu.Unlock()
	var refusals []string
	for line := range strings.Lines(logs.String()) {
		if strings.Contains(line, "the engine refused") {
			refusals = append(refusals, line)
		}
	}
	if len(refusals) != 1 || !strings.Contains(refusals[0], "SCHEMATICX_RUNNER_KEY") {
		t.Errorf("lines of the refused key = %q, want one naming SCHEMATICX_RUNNER_KEY", refusals)
	}
}

func TestLocal_DrainStopsTheRunningTurnWhenTheEngineRefusesTheKey(t *testing.T) {
	// Given a local runner whose job of G-1's run 1 has a claude that says one and then waits until it is ended, at an
	// engine that refuses its key once it announces itself draining
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	work := claudeRunning(t, "echo $$ > '"+pidFile+"'\ncat <<'EOF'\n"+claudeSaying("one")+
		"EOF\nwhile true; do sleep 0.01; done\n")
	jobs := &keyRefusingJobs{
		drainingJobs: newDrainingJobs(runner.TurnRequest{RunID: 1, Ref: "G-1", Provider: "claude", Prompt: "Go."}),
	}
	drain := make(chan struct{})
	local := &runner.Local{
		Jobs: jobs, Work: work, Drain: drain, DrainPoll: 5 * time.Millisecond,
		ShutdownReportLimit: 100 * time.Millisecond,
	}
	returned := make(chan error, 1)
	go func() { returned <- local.Run(t.Context()) }()
	waitUntil(t, "claude saying one", func() bool {
		jobs.mu.Lock()
		defer jobs.mu.Unlock()
		return len(jobs.texts) == 1
	})

	// When it drains
	close(drain)

	// Then Run returns an error of the refused key, and the turn's program has ended
	select {
	case err := <-returned:
		if !errors.Is(err, runner.ErrWrongKey) {
			t.Errorf("Run: %v, want runner.ErrWrongKey", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the engine refused the key")
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the turn's program ending", func() bool {
		return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
	})
}

// placesRefusingJobs is drainingJobs at an engine that refuses the runner's key after it took the draining announcement.
type placesRefusingJobs struct{ *drainingJobs }

func (p *placesRefusingJobs) HeldPlaces(context.Context, string) (int, error) {
	return 0, fmt.Errorf("%w: %w: places answered 401", runner.ErrCallRefused, runner.ErrWrongKey)
}

func TestLocal_DrainStopsASilentTurnWhenTheKeyIsRefusedAfterTheDrainingAnnouncement(t *testing.T) {
	// Given a local runner whose claude said one and then waits in silence, at an engine that takes the draining
	// announcement and refuses the key after it
	dir := t.TempDir()
	started, release := filepath.Join(dir, "started"), filepath.Join(dir, "release")
	jobs := &placesRefusingJobs{
		drainingJobs: newDrainingJobs(runner.TurnRequest{RunID: 1, Ref: "G-1", Provider: "claude", Prompt: "Go."}),
	}
	drain := make(chan struct{})
	local := &runner.Local{
		Jobs: jobs, Work: gatedClaude(t, started, release), Drain: drain, DrainPoll: 5 * time.Millisecond,
		ShutdownReportLimit: 100 * time.Millisecond,
	}
	returned := make(chan error, 1)
	go func() { returned <- local.Run(t.Context()) }()
	waitUntil(t, "claude starting", func() bool {
		_, err := os.Stat(started)
		return err == nil
	})

	// When it drains
	close(drain)

	// Then Run returns an error of the refused key, though claude was never released
	select {
	case err := <-returned:
		if !errors.Is(err, runner.ErrWrongKey) {
			t.Errorf("Run: %v, want runner.ErrWrongKey", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the engine refused the key")
	}
}

// awayWhileDrainingJobs is drainingJobs at an engine that is away while the runner drains, until answer is called:
// each draining announcement until then fails as a call whose time ran out.
type awayWhileDrainingJobs struct {
	*drainingJobs
	answering bool
	failed    int
}

func (a *awayWhileDrainingJobs) Announce(ctx context.Context, holder string, an runner.Announcement) error {
	a.mu.Lock()
	if an.Draining && !a.answering {
		a.failed++
		a.mu.Unlock()
		return fmt.Errorf("announce %s: %w", holder, context.DeadlineExceeded)
	}
	a.mu.Unlock()
	return a.drainingJobs.Announce(ctx, holder, an)
}

func (a *awayWhileDrainingJobs) TakeJob(ctx context.Context, _ string) (int64, runner.TurnRequest, bool, error) {
	a.mu.Lock()
	a.takes++
	a.mu.Unlock()
	<-ctx.Done()
	return 0, runner.TurnRequest{}, false, nil
}

func (a *awayWhileDrainingJobs) failures() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.failed
}

func (a *awayWhileDrainingJobs) answer() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.answering = true
}

func TestLocal_DrainKeepsTryingWhileTheEngineIsAway(t *testing.T) {
	// Given a local runner taking jobs and running no turn, with no place held, at an engine that is away once it drains
	jobs := &awayWhileDrainingJobs{drainingJobs: newDrainingJobs(runner.TurnRequest{})}
	jobs.setHeld(0)
	drain := make(chan struct{})
	local := &runner.Local{Jobs: jobs, Work: pausingClaude(t), Drain: drain, DrainPoll: 5 * time.Millisecond}
	returned := make(chan error, 1)
	go func() { returned <- local.Run(t.Context()) }()
	waitUntil(t, "the runner taking jobs", jobs.taking)

	// When it drains, and the engine answers only after three draining announcements failed
	close(drain)
	waitUntil(t, "three failed draining announcements", func() bool { return jobs.failures() >= 3 })
	select {
	case err := <-returned:
		t.Fatalf("Run returned %v while the engine was away", err)
	default:
	}
	jobs.answer()

	// Then Run returns without error once the engine took the draining announcement
	select {
	case err := <-returned:
		if err != nil {
			t.Errorf("Run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return once the engine answered")
	}
	if !jobs.isDraining() {
		t.Error("the engine's last announcement of the runner is not draining; want draining")
	}
}

func (d *drainingJobs) taking() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.takes > 0
}
