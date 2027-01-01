package runner_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/runner"
)

// failingJobs takes the runner's first announcement, then fails every take and announcement with fail.
type failingJobs struct {
	runner.Jobs
	fail error

	mu        sync.Mutex
	announces int
	takes     int
	actions   int
}

func (f *failingJobs) Announce(context.Context, string, runner.Announcement) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.announces++
	if f.announces == 1 {
		return nil
	}
	return fmt.Errorf("announce: %w", f.fail)
}

func (f *failingJobs) TakeJob(context.Context, string) (int64, runner.TurnRequest, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.takes++
	return 0, runner.TurnRequest{}, false, fmt.Errorf("take: %w", f.fail)
}

func (f *failingJobs) TakeAction(context.Context, string) (int64, runner.ActionRequest, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actions++
	return 0, runner.ActionRequest{}, false, fmt.Errorf("take action: %w", f.fail)
}

// triedAtLeast reports whether every loop failed at least n more times than the counts in since.
func (f *failingJobs) triedAtLeast(n int, since [3]int) func() bool {
	return func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.announces-since[0] >= n && f.takes-since[1] >= n && f.actions-since[2] >= n
	}
}

func (f *failingJobs) counts() [3]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return [3]int{f.announces, f.takes, f.actions}
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// failingRunner starts a Local at jobs, retrying every millisecond, whose Work's clock is clock, which drains once
// drain closes and which logs into the answered function's text.
func failingRunner(t *testing.T, jobs *failingJobs, clock *fakeClock, drain <-chan struct{}) (logged func() string, returned chan error,
	cancel context.CancelFunc,
) {
	t.Helper()
	var logs strings.Builder
	var logsMu sync.Mutex
	local := &runner.Local{
		Jobs: jobs, Work: &runner.Work{Home: t.TempDir(), Now: clock.Now}, KeyEnv: "SCHEMATICX_RUNNER_KEY",
		TakeRetry: time.Millisecond, AnnounceEvery: time.Millisecond, Drain: drain,
		Logger: slog.New(slog.NewTextHandler(lockedWriter{w: &logs, mu: &logsMu}, nil)),
	}
	ctx, cancel := context.WithCancel(t.Context())
	returned = make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		returned <- local.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return func() string {
		logsMu.Lock()
		defer logsMu.Unlock()
		return logs.String()
	}, returned, cancel
}

func TestLocal_LogsARefusedKeyOnceAMinuteNamingItsVariable(t *testing.T) {
	// Given a runner, not draining, whose every take and announcement after the first is refused for its key
	jobs := &failingJobs{fail: fmt.Errorf("%w: %w: answered 401", runner.ErrCallRefused, runner.ErrWrongKey)}
	clock := &fakeClock{now: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	logged, returned, _ := failingRunner(t, jobs, clock, nil)

	// When every loop tries many times within a minute, and then again after a minute passed on its clock
	waitUntil(t, "many refused tries", jobs.triedAtLeast(20, [3]int{}))
	withinAMinute := logged()
	clock.advance(time.Minute + time.Second)
	waitUntil(t, "many refused tries after a minute", jobs.triedAtLeast(20, jobs.counts()))
	afterAMinute := logged()

	// Then one line names SCHEMATICX_RUNNER_KEY within the minute and one more after it, no loop logs its own retry,
	// and Run goes on
	if n := strings.Count(withinAMinute, "SCHEMATICX_RUNNER_KEY"); n != 1 {
		t.Errorf("lines naming SCHEMATICX_RUNNER_KEY within a minute = %d, want 1; log:\n%s", n, withinAMinute)
	}
	if n := strings.Count(afterAMinute, "SCHEMATICX_RUNNER_KEY"); n != 2 {
		t.Errorf("lines naming SCHEMATICX_RUNNER_KEY after a minute = %d, want 2; log:\n%s", n, afterAMinute)
	}
	for _, line := range []string{"take a job", "take an action", "announce the runner again"} {
		if strings.Contains(afterAMinute, line) {
			t.Errorf("the log has %q for a refused key; log:\n%s", line, afterAMinute)
		}
	}
	select {
	case err := <-returned:
		t.Errorf("Run returned %v while not draining; want it to go on", err)
	default:
	}
}

func TestLocal_DrainDoesNotLogARefusedKeyAgainWithinAMinute(t *testing.T) {
	// Given a runner that logged within this minute that the engine refused its key
	jobs := &failingJobs{fail: fmt.Errorf("%w: %w: answered 401", runner.ErrCallRefused, runner.ErrWrongKey)}
	clock := &fakeClock{now: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	drain := make(chan struct{})
	logged, returned, _ := failingRunner(t, jobs, clock, drain)
	waitUntil(t, "the logged refusal", func() bool { return strings.Contains(logged(), "SCHEMATICX_RUNNER_KEY") })

	// When it drains and the engine refuses its key again
	close(drain)
	select {
	case err := <-returned:
		if !errors.Is(err, runner.ErrWrongKey) {
			t.Fatalf("Run: %v, want runner.ErrWrongKey", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the engine refused the key")
	}

	// Then the log still has one line of the refusal, whether or not a line names the variable
	if n := strings.Count(logged(), "answered 401"); n != 1 {
		t.Errorf("lines with the refusal = %d, want 1; log:\n%s", n, logged())
	}
}

func TestLocal_LogsEveryFailureThatIsNotARefusedKey(t *testing.T) {
	// Given a runner whose every take and announcement after the first fails as the engine is away
	jobs := &failingJobs{fail: errors.New("connection refused")}
	clock := &fakeClock{now: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	logged, returned, cancel := failingRunner(t, jobs, clock, nil)

	// When every loop tries several times within a minute
	// Seven tries give five logged failures: the first announcement succeeds and the last try may not be logged yet.
	waitUntil(t, "several failed tries", jobs.triedAtLeast(7, [3]int{}))
	cancel()
	err := <-returned

	// Then each loop logs its own retry for each failure, none names the key, and Run returns only as ctx ends
	log := logged()
	for _, line := range []string{
		"take a job; trying again", "take an action; trying again",
		"announce the runner again; trying at the next round",
	} {
		if n := strings.Count(log, line); n < 5 {
			t.Errorf("lines %q = %d, want at least 5; log:\n%s", line, n, log)
		}
	}
	if strings.Contains(log, "SCHEMATICX_RUNNER_KEY") {
		t.Errorf("the log names SCHEMATICX_RUNNER_KEY for failures that are no refused key; log:\n%s", log)
	}
	if err != nil {
		t.Errorf("Run: %v, want nil", err)
	}
}
