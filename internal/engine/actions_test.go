package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/runner"
)

// gatedActions are Jobs whose actions' answers a test holds or drops. hold, when it gives a channel for an action, is
// waited on before the action's answer is sent; drop tells which answers never reach the engine, given how many
// actions of the kind were taken so far; beforeAnswer runs right before an answer is sent. log records each action
// taken and each answer sent, in order; taken gets each action taken and answers each sent answer's error.
type gatedActions struct {
	runner.Jobs
	hold         func(req runner.ActionRequest) <-chan struct{}
	drop         func(req runner.ActionRequest, nth int) bool
	fail         func(req runner.ActionRequest, nth int) string
	beforeAnswer func(jobID int64)

	mu     sync.Mutex
	reqs   map[int64]runner.ActionRequest
	nth    map[int64]int
	counts map[runner.ActionKind]int
	log    []string

	taken   chan runner.ActionRequest
	answers chan error
}

func newGatedActions(eng *engine.Engine) *gatedActions {
	return &gatedActions{
		Jobs: eng, reqs: map[int64]runner.ActionRequest{}, nth: map[int64]int{}, counts: map[runner.ActionKind]int{},
		taken: make(chan runner.ActionRequest, 16), answers: make(chan error, 16),
	}
}

func actionName(req runner.ActionRequest) string {
	return fmt.Sprintf("%s %s/%d", req.Kind, req.Ref, req.SpawnRunID)
}

func (g *gatedActions) TakeAction(ctx context.Context, holder string) (int64, runner.ActionRequest, bool, error) {
	id, req, ok, err := g.Jobs.TakeAction(ctx, holder)
	if ok {
		g.mu.Lock()
		g.reqs[id] = req
		g.counts[req.Kind]++
		g.nth[id] = g.counts[req.Kind]
		g.log = append(g.log, "take "+actionName(req))
		g.mu.Unlock()
		offer(g.taken, req)
	}
	return id, req, ok, err
}

func (g *gatedActions) AnswerAction(ctx context.Context, holder string, jobID int64, answer runner.ActionAnswer) error {
	g.mu.Lock()
	req, nth := g.reqs[jobID], g.nth[jobID]
	g.mu.Unlock()
	if g.hold != nil {
		if held := g.hold(req); held != nil {
			<-held
		}
	}
	if g.drop != nil && g.drop(req, nth) {
		return nil
	}
	if g.fail != nil {
		if failure := g.fail(req, nth); failure != "" {
			answer = runner.ActionAnswer{Failure: failure}
		}
	}
	if g.beforeAnswer != nil {
		g.beforeAnswer(jobID)
	}
	// Logged before the engine has the answer, which may let the work item's next action be taken at once.
	g.mu.Lock()
	g.log = append(g.log, "answer "+actionName(req))
	g.mu.Unlock()
	err := g.Jobs.AnswerAction(ctx, holder, jobID, answer)
	offer(g.answers, err)
	return err
}

// offer sends v on ch unless ch's buffer is full, so a test that reads none of many actions never blocks the runner.
func offer[T any](ch chan<- T, v T) {
	select {
	case ch <- v:
	default:
	}
}

func (g *gatedActions) takes(kind runner.ActionKind) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.counts[kind]
}

func (g *gatedActions) logged() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.log)
}

// releaser is a channel closed by its release, which also runs when the test ends.
func releaser(t *testing.T) (<-chan struct{}, func()) {
	t.Helper()
	ch := make(chan struct{})
	release := sync.OnceFunc(func() { close(ch) })
	t.Cleanup(release)
	return ch, release
}

// receive waits up to 30 s for a value on ch.
func receive[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(30 * time.Second):
		t.Fatalf("no %s in 30 s", what)
		var zero T
		return zero
	}
}

// actFixture is a fixture whose runner of one place reaches its engine through gate, set up by setUp, with actions
// answered within limit, and the id of a running run of G-1.
func actFixture(t *testing.T, limit time.Duration, setUp func(*gatedActions)) (fixture, *gatedActions, int64) {
	t.Helper()
	f := newFixture(t, "")
	f.engine.ActionLimit = limit
	gate := newGatedActions(f.engine)
	if setUp != nil {
		setUp(gate)
	}
	f.stopJobs()
	f.stopJobs = runJobsThrough(t, f.engine, 1, gate)
	return f, gate, startRunOf(t, f, 1)
}

// startRunOf starts a run of G-number and returns its id.
func startRunOf(t *testing.T, f fixture, number int) int64 {
	t.Helper()
	issue, err := factory.NewEntry(factory.KindIssue, factory.IssueData{Title: "Label the button"}, now)
	if err != nil {
		t.Fatal(err)
	}
	runID, _, err := f.store.StartRun(t.Context(), "G", number, now, issue)
	if err != nil {
		t.Fatalf("start run of G-%d: %v", number, err)
	}
	return runID
}

func TestAct_RefusesARunThatHasEndedAndStoresNoJob(t *testing.T) {
	t.Parallel()

	// Given a run of G-1 that has ended
	f, _, runID := actFixture(t, time.Minute, nil)
	if _, err := f.store.EndRun(t.Context(), runID, factory.RunDone, "", now); err != nil {
		t.Fatal(err)
	}

	// When an action is asked for it
	_, err := f.engine.Act(t.Context(), "G-1", runID, runner.ActionRequest{Kind: runner.ActionExists, Ref: "G-1"})

	// Then it is refused as a run that ended, and no job is stored
	if !errors.Is(err, engine.ErrRunEnded) {
		t.Errorf("act = %v, want %v", err, engine.ErrRunEnded)
	}
	jobs, err := f.store.JobsOfRun(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 0 {
		t.Errorf("jobs = %+v, want none", jobs)
	}
}

func TestAnswerAction_RefusesARunnerThatDidNotTakeTheActionAndStoresNothing(t *testing.T) {
	t.Parallel()

	// Given a runner whose answers are first sent as runner other's
	type refusal struct {
		err error
		job factory.Job
	}
	refusals := make(chan refusal, 1)
	var f fixture
	f, _, runID := actFixture(t, time.Minute, func(g *gatedActions) {
		g.beforeAnswer = func(jobID int64) {
			err := f.engine.AnswerAction(t.Context(), "other", jobID, runner.ActionAnswer{Bool: true})
			job, jobErr := f.store.Job(t.Context(), jobID)
			if jobErr != nil {
				t.Error(jobErr)
			}
			refusals <- refusal{err: err, job: job}
		}
	})

	// When an action is asked for
	if _, err := f.engine.Act(t.Context(), "G-1", runID,
		runner.ActionRequest{Kind: runner.ActionExists, Ref: "G-1"}); err != nil {
		t.Fatalf("act: %v", err)
	}

	// Then other's answer was refused and left the job unanswered and going
	got := receive(t, refusals, "answer from other")
	if !errors.Is(got.err, factory.ErrJobRefused) {
		t.Errorf("other's answer = %v, want %v", got.err, factory.ErrJobRefused)
	}
	if got.job.Answer != nil || got.job.Ended {
		t.Errorf("job after other's answer = %+v, want no answer and not ended", got.job)
	}
}

func TestAnswerAction_RefusesAnAnswerAfterTheDeadlineAndStoresNothing(t *testing.T) {
	t.Parallel()

	// Given a runner whose answers are held until the test releases them, and actions answered within 300 ms
	held, release := releaser(t)
	f, gate, runID := actFixture(t, 300*time.Millisecond, func(g *gatedActions) {
		g.hold = func(runner.ActionRequest) <-chan struct{} { return held }
	})

	// When a changing action is asked for, and its answer is sent once the action gave up
	_, actErr := f.engine.Act(t.Context(), "G-1", runID, runner.ActionRequest{Kind: runner.ActionPrepareTmp, RunID: runID})
	release()
	answerErr := receive(t, gate.answers, "answer")

	// Then the action gave up with an unknown outcome, the late answer is refused and the job holds no answer
	if !errors.Is(actErr, engine.ErrOutcomeUnknown) {
		t.Errorf("act = %v, want %v", actErr, engine.ErrOutcomeUnknown)
	}
	if !errors.Is(answerErr, factory.ErrJobRefused) {
		t.Errorf("late answer = %v, want %v", answerErr, factory.ErrJobRefused)
	}
	jobs, err := f.store.JobsOfRun(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0].Answer != nil || !jobs[0].Ended {
		t.Errorf("jobs = %+v, want one ended without an answer", jobs)
	}
}

func TestAct_RunsAWorkItemsActionsInOrderAndAnotherWorkItemsAtOnce(t *testing.T) {
	t.Parallel()

	// Given a runner holding the answer of G-1's first action until the test releases it, and a run of G-2
	held, release := releaser(t)
	f, gate, runID := actFixture(t, time.Minute, func(g *gatedActions) {
		g.hold = func(req runner.ActionRequest) <-chan struct{} {
			if req.Ref == "G-1" && req.SpawnRunID == 1 {
				return held
			}
			return nil
		}
	})
	if _, err := f.store.InsertWorkItem(t.Context(), factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{Number: 8, Author: "octocat", CreatedAt: now}, factory.InProgress),
		Title:  "Another", Body: "More.", Station: "implement", CreatedAt: now,
	}); err != nil {
		t.Fatalf("insert G-2: %v", err)
	}
	otherRunID := startRunOf(t, f, 2)
	asked := make(chan string, 3)
	f.engine.AfterActionAsked(func(ref string) { asked <- ref })
	acted := make(chan error, 2)
	actOn := func(ref string, runID, spawnRunID int64) {
		_, err := f.engine.Act(t.Context(), ref, runID,
			runner.ActionRequest{Kind: runner.ActionExists, Ref: ref, SpawnRunID: spawnRunID})
		acted <- err
	}

	// When G-1's first action is taken and held, G-1's second is asked, then G-2's, and then G-1's first is released
	go actOn("G-1", runID, 1)
	receive(t, asked, "G-1's first action")
	receive(t, gate.taken, "take of G-1's first action")
	go actOn("G-1", runID, 2)
	receive(t, asked, "G-1's second action")
	_, otherErr := f.engine.Act(t.Context(), "G-2", otherRunID,
		runner.ActionRequest{Kind: runner.ActionExists, Ref: "G-2"})
	logBeforeRelease := gate.logged()
	release()
	for range 2 {
		if err := receive(t, acted, "G-1 action's end"); err != nil {
			t.Errorf("G-1 act: %v", err)
		}
	}

	// Then G-2's action was answered while G-1's first was held, and G-1's second was taken only after the first's
	// answer
	if otherErr != nil {
		t.Errorf("G-2 act: %v", otherErr)
	}
	wantBefore := []string{"take exists G-1/1", "take exists G-2/0", "answer exists G-2/0"}
	if diff := cmp.Diff(wantBefore, logBeforeRelease); diff != "" {
		t.Errorf("log before the release (-want +got):\n%s", diff)
	}
	log := gate.logged()
	answered, second := slices.Index(log, "answer exists G-1/1"), slices.Index(log, "take exists G-1/2")
	if answered < 0 || second < answered {
		t.Errorf("log = %v, want G-1's second action taken after G-1's first was answered", log)
	}
}

func TestAct_AsksAReadOnlyActionWhoseAnswerIsLostOnceMore(t *testing.T) {
	t.Parallel()

	// Given a runner that loses the answer of the first action of each kind, with actions answered within 300 ms
	f, gate, runID := actFixture(t, 300*time.Millisecond, func(g *gatedActions) {
		g.drop = func(_ runner.ActionRequest, nth int) bool { return nth == 1 }
	})

	// When a read-only action is asked
	_, err := f.engine.Act(t.Context(), "G-1", runID, runner.ActionRequest{Kind: runner.ActionExists, Ref: "G-1"})
	// Then it was answered on its second asking
	if err != nil {
		t.Errorf("act: %v", err)
	}
	if n := gate.takes(runner.ActionExists); n != 2 {
		t.Errorf("the runner took the action %d times, want 2", n)
	}
}

func TestAct_AsksAChangingActionWhoseAnswerIsLostOnceAndAnswersAnUnknownOutcome(t *testing.T) {
	t.Parallel()

	// Given a runner that loses the answer of the first action of each kind, with actions answered within 300 ms
	f, gate, runID := actFixture(t, 300*time.Millisecond, func(g *gatedActions) {
		g.drop = func(_ runner.ActionRequest, nth int) bool { return nth == 1 }
	})

	// When a changing action is asked
	_, err := f.engine.Act(t.Context(), "G-1", runID, runner.ActionRequest{Kind: runner.ActionPrepareTmp, RunID: runID})

	// Then its outcome is unknown and the runner was asked once
	if !errors.Is(err, engine.ErrOutcomeUnknown) {
		t.Errorf("act = %v, want %v", err, engine.ErrOutcomeUnknown)
	}
	if n := gate.takes(runner.ActionPrepareTmp); n != 1 {
		t.Errorf("the runner took the action %d times, want 1", n)
	}
}

func TestAct_AnswersAnUnknownOutcomeWhenTheCallersDeadlineEndsAfterARunnerTookAChangingAction(t *testing.T) {
	t.Parallel()

	// Given a runner that holds every answer, with actions answered within a minute
	held, release := releaser(t)
	f, gate, runID := actFixture(t, time.Minute, func(g *gatedActions) {
		g.hold = func(runner.ActionRequest) <-chan struct{} { return held }
	})

	// When a changing action is asked by a caller whose deadline ends once the runner took it
	ctx, cancel := context.WithCancelCause(t.Context())
	go func() {
		receive(t, gate.taken, "taken action")
		cancel(context.DeadlineExceeded)
	}()
	_, err := f.engine.Act(ctx, "G-1", runID, runner.ActionRequest{Kind: runner.ActionPrepareTmp, RunID: runID})
	release()

	// Then its outcome is unknown
	if !errors.Is(err, engine.ErrOutcomeUnknown) {
		t.Errorf("act = %v, want %v", err, engine.ErrOutcomeUnknown)
	}
}

func TestAct_TakesAWorkItemsNextActionOnlyOnceATakenActionWhoseCallerWasCancelledIsAnswered(t *testing.T) {
	t.Parallel()

	// Given a runner holding the answer of G-1's first action until the test releases it
	held, release := releaser(t)
	f, gate, runID := actFixture(t, time.Minute, func(g *gatedActions) {
		g.hold = func(req runner.ActionRequest) <-chan struct{} {
			if req.SpawnRunID == 1 {
				return held
			}
			return nil
		}
	})
	asked := make(chan string, 2)
	f.engine.AfterActionAsked(func(ref string) { asked <- ref })

	// When G-1's first action is taken and its caller cancelled, G-1's second is asked, and the first is released
	ctx, cancel := context.WithCancel(t.Context())
	first := make(chan error, 1)
	go func() {
		_, err := f.engine.Act(ctx, "G-1", runID, runner.ActionRequest{Kind: runner.ActionExists, Ref: "G-1", SpawnRunID: 1})
		first <- err
	}()
	receive(t, gate.taken, "take of G-1's first action")
	cancel()
	if err := receive(t, first, "first action's end"); !errors.Is(err, context.Canceled) {
		t.Fatalf("first act = %v, want %v", err, context.Canceled)
	}
	second := make(chan error, 1)
	go func() {
		_, err := f.engine.Act(t.Context(), "G-1", runID,
			runner.ActionRequest{Kind: runner.ActionExists, Ref: "G-1", SpawnRunID: 2})
		second <- err
	}()
	receive(t, asked, "G-1's first action")
	receive(t, asked, "G-1's second action")
	select {
	case req := <-gate.taken:
		t.Errorf("%s was taken while G-1's first action was still held", actionName(req))
	case <-time.After(time.Second):
	}
	release()
	if err := receive(t, second, "second action's end"); err != nil {
		t.Errorf("second act: %v", err)
	}

	// Then G-1's second action was taken only after the first's answer
	log := gate.logged()
	answered, taken := slices.Index(log, "answer exists G-1/1"), slices.Index(log, "take exists G-1/2")
	if answered < 0 || taken < answered {
		t.Errorf("log = %v, want G-1's second action taken after G-1's first was answered", log)
	}
}

func TestAct_TakesAWorkItemsNextActionAfterACallerCancelledWhileItsTimedOutActionWasEnded(t *testing.T) {
	t.Parallel()

	// Given a runner that loses every prepare_tmp answer, actions answered within 300 ms, and a caller cancelled while
	// its timed-out action's job is ended
	ctx, cancel := context.WithCancel(t.Context())
	f := newFaultFixture(t, func(s *faultStore) {
		s.endJob = func(endCtx context.Context, id int64) error {
			cancel()
			return s.Store.EndJob(endCtx, id)
		}
	})
	f.engine.ActionLimit = 300 * time.Millisecond
	gate := newGatedActions(f.engine)
	gate.drop = func(req runner.ActionRequest, _ int) bool { return req.Kind == runner.ActionPrepareTmp }
	f.stopJobs()
	f.stopJobs = runJobsThrough(t, f.engine, 1, gate)
	runID := startRunOf(t, f, 1)
	_, err := f.engine.Act(ctx, "G-1", runID, runner.ActionRequest{Kind: runner.ActionPrepareTmp, RunID: runID})
	if !errors.Is(err, engine.ErrOutcomeUnknown) {
		t.Fatalf("first act = %v, want %v", err, engine.ErrOutcomeUnknown)
	}

	// When G-1's next action is asked
	next := make(chan error, 1)
	go func() {
		_, err := f.engine.Act(t.Context(), "G-1", runID, runner.ActionRequest{Kind: runner.ActionExists, Ref: "G-1"})
		next <- err
	}()

	// Then it is answered
	if err := receive(t, next, "next action's end"); err != nil {
		t.Errorf("next act: %v", err)
	}
}

func TestAct_StoresASaveDesignFileRequestWithoutTheFilesContent(t *testing.T) {
	t.Parallel()

	// Given a runner of one place, with actions answered within a minute
	f, _, runID := actFixture(t, time.Minute, nil)

	// When a design file is saved
	content := []byte("a design file of its own content")
	_, _ = f.engine.Act(t.Context(), "G-1", runID, runner.ActionRequest{
		Kind: runner.ActionSaveDesignFile, Ref: "G-1", Name: "app.html", Content: content,
	})

	// Then the stored request holds no content
	jobs, err := f.store.JobsOfRun(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var stored runner.ActionRequest
	if len(jobs) != 1 || json.Unmarshal(jobs[0].Request, &stored) != nil || stored.Content != nil {
		t.Errorf("jobs = %+v, want one whose request holds no content", jobs)
	}
}

func TestAct_StoresASummarizeRequestWithoutItsPrompt(t *testing.T) {
	t.Parallel()

	// Given a runner of one place, with actions answered within a minute
	f, _, runID := actFixture(t, time.Minute, nil)

	// When a summary is asked for with a prompt holding a diff
	_, _ = f.engine.Act(t.Context(), "G-1", runID, runner.ActionRequest{
		Kind:    runner.ActionSummarize,
		Ref:     "G-1",
		Summary: runner.SummaryRequest{Ref: "G-1", Prompt: []byte("diff --git a/x b/x")},
	})

	// Then the stored request holds no prompt
	jobs, err := f.store.JobsOfRun(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var stored runner.ActionRequest
	if len(jobs) == 0 || json.Unmarshal(jobs[0].Request, &stored) != nil || stored.Summary.Prompt != nil {
		t.Errorf("stored requests of %d jobs, the first %q; want it without a prompt", len(jobs), firstRequest(jobs))
	}
}

func TestAct_StoresAKeyedRequestWithoutTheRunsKeyAndHandsTheRunnerTheKey(t *testing.T) {
	t.Parallel()

	const key = "Basic a-live-key"
	for _, req := range []runner.ActionRequest{
		{Kind: runner.ActionPrepare, Ref: "G-1", Folder: runner.FolderRequest{Ref: "G-1", Authorization: key}},
		{Kind: runner.ActionDiscard, Ref: "G-1", Folder: runner.FolderRequest{Ref: "G-1", Authorization: key}},
		{Kind: runner.ActionMergeSpawn, Ref: "G-1", Merge: runner.MergeRequest{Branch: "b", Authorization: key}},
		{Kind: runner.ActionHandOver, Ref: "G-1", HandOver: runner.HandOverRequest{Authorization: key}},
		{
			Kind: runner.ActionMeasureMerged, Ref: "G-1",
			Measure: runner.MeasureRequest{Repo: "acme/widgets", Numbers: []int{7}, Authorization: key},
		},
	} {
		t.Run(string(req.Kind), func(t *testing.T) {
			t.Parallel()

			// Given a runner of one place, with actions answered within a minute
			f, gate, runID := actFixture(t, time.Minute, nil)

			// When an action carrying the run's key is asked for and a runner takes it
			go func() { _, _ = f.engine.Act(t.Context(), "G-1", runID, req) }()
			taken := receive(t, gate.taken, "action")

			// Then the runner gets the key, and the stored request holds none
			got := taken.Folder.Authorization + taken.Merge.Authorization + taken.HandOver.Authorization +
				taken.Measure.Authorization
			if got != key {
				t.Errorf("runner got key %q, want %q", got, key)
			}
			jobs, err := f.store.JobsOfRun(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			if len(jobs) != 1 || strings.Contains(string(jobs[0].Request), key) {
				t.Errorf("stored requests of %d jobs, the first %q; want one without the key", len(jobs),
					firstRequest(jobs))
			}
		})
	}
}

func TestAct_GivesAPushAMergeOrAPrepareTheRunsDefaultTimeLimitWhenNoActionLimitIsSet(t *testing.T) {
	t.Parallel()

	for _, kind := range []runner.ActionKind{runner.ActionHandOver, runner.ActionMergeSpawn, runner.ActionPrepare} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()

			// Given a runner of one place and an engine with no action limit set
			f, gate, runID := actFixture(t, 0, nil)

			// When the action is asked for without a deadline of the caller's
			go func() { _, _ = f.engine.Act(t.Context(), "G-1", runID, runner.ActionRequest{Kind: kind, Ref: "G-1"}) }()

			// Then the runner has longer than DefaultActionLimit to carry it out, up to the run's default time limit
			got := receive(t, gate.taken, "action").TimeLimit
			if got <= engine.DefaultActionLimit || got > engine.DefaultTimeLimit {
				t.Errorf("time limit = %v, want over %v and at most %v", got, engine.DefaultActionLimit,
					engine.DefaultTimeLimit)
			}
		})
	}
}

func TestTakeAction_GivesATimeLimitThatEndsNoLaterThanTheStoredDeadline(t *testing.T) {
	t.Parallel()

	// Given an engine whose clock stands between two milliseconds, and actions answered within a minute
	f, gate, runID := actFixture(t, time.Minute, nil)
	asked := now.Add(300 * time.Microsecond)
	f.engine.Now = (&testClock{at: asked}).now

	// When an action is asked for and a runner takes it
	go func() {
		_, _ = f.engine.Act(t.Context(), "G-1", runID, runner.ActionRequest{Kind: runner.ActionExists, Ref: "G-1"})
	}()
	limit := receive(t, gate.taken, "action").TimeLimit

	// Then the runner's time limit ends no later than the deadline the store refuses answers at
	jobs, err := f.store.JobsOfRun(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 {
		t.Fatalf("jobs = %+v, want one", jobs)
	}
	if end := asked.Add(limit); end.After(jobs[0].Deadline) {
		t.Errorf("time limit ends at %v, after the stored deadline %v", end, jobs[0].Deadline)
	}
}

func firstRequest(jobs []factory.Job) string {
	if len(jobs) == 0 {
		return ""
	}
	return string(jobs[0].Request)
}
