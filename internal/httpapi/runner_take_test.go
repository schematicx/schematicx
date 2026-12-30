package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/httpapi"
	"github.com/schematicx/schematicx/internal/runner"
)

// countingJobs gives job or action 1, 2, … to each take, and gives one again while live says it lasts.
type countingJobs struct {
	httpapi.Jobs
	live func(id int64) bool

	mu   sync.Mutex
	next int64
}

func (c *countingJobs) give() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.next++
	return c.next
}

func (c *countingJobs) TakeJob(context.Context, string) (int64, runner.TurnRequest, bool, error) {
	return c.give(), runner.TurnRequest{}, true, nil
}

func (c *countingJobs) TakeAction(context.Context, string) (int64, runner.ActionRequest, bool, error) {
	return c.give(), runner.ActionRequest{}, true, nil
}

func (c *countingJobs) RetakeJob(_ context.Context, _ string, id int64) (runner.TurnRequest, bool, error) {
	return runner.TurnRequest{}, c.live(id), nil
}

func (c *countingJobs) RetakeAction(_ context.Context, _ string, id int64) (runner.ActionRequest, bool, error) {
	return runner.ActionRequest{}, c.live(id), nil
}

// takeServer serves the runner API over jobs.
func takeServer(t *testing.T, jobs httpapi.Jobs) string {
	t.Helper()
	server := httptest.NewServer(httpapi.NewRunner(jobs, runnerKey, slog.New(slog.DiscardHandler)))
	t.Cleanup(server.Close)
	return server.URL
}

// takeOf posts a take of kind as r1 in session numbered take and answers the job given, 0 for a 204 and ended for a
// 410.
func takeOf(t *testing.T, url, kind, session string, take int64) int64 {
	t.Helper()
	status, body := postRunner(t, url, kind+"/take", "Bearer "+runnerKey, currentProtocol,
		fmt.Sprintf(`{"holder":"r1","session":%q,"take":%d}`, session, take))
	switch status {
	case http.StatusNoContent:
		return 0
	case http.StatusGone:
		return ended
	case http.StatusOK:
		var taken struct{ Job int64 }
		if err := json.Unmarshal([]byte(body), &taken); err != nil {
			t.Fatal(err)
		}
		return taken.Job
	}
	t.Fatalf("take %d = %d %q", take, status, body)
	return 0
}

// ended is what takeOf answers for a take that has ended.
const ended = -1

func always(int64) bool { return true }

func TestRunnerAPI_AnswersAStaleCopyOfAnEarlierTakeWithNothingAndClaimsNothingForIt(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"jobs", "actions"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()

			// Given a runner API whose engine gives 1, 2, … to each take
			url := takeServer(t, &countingJobs{live: always})

			// When takes 1 and 2 are sent, then a late copy of take 1, then take 3
			got := []int64{
				takeOf(t, url, kind, "s1", 1), takeOf(t, url, kind, "s1", 2),
				takeOf(t, url, kind, "s1", 1), takeOf(t, url, kind, "s1", 3),
			}

			// Then the copy has ended and take 3 gets the next one, 3
			if diff := cmp.Diff([]int64{1, 2, ended, 3}, got); diff != "" {
				t.Errorf("given (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRunnerAPI_AnswersATakeOfASessionThatEndedWithNothing(t *testing.T) {
	t.Parallel()

	// Given a runner API whose engine gives 1, 2, … to each take, which gave take 5 of session s1 job 1 and take 1 of
	// a new session s2 job 2
	url := takeServer(t, &countingJobs{live: always})
	before := []int64{takeOf(t, url, "jobs", "s1", 5), takeOf(t, url, "jobs", "s2", 1)}

	// When a late take 6 of s1 comes, then take 2 of s2
	late, next := takeOf(t, url, "jobs", "s1", 6), takeOf(t, url, "jobs", "s2", 2)

	// Then s1's take has ended and s2's take gets job 3
	if diff := cmp.Diff([]int64{1, 2, ended, 3}, append(before, late, next)); diff != "" {
		t.Errorf("given (-want +got):\n%s", diff)
	}
}

func TestRunnerAPI_AnswersALateTakeOfASessionThatEndedManySessionsAgoWithNothing(t *testing.T) {
	t.Parallel()

	// Given a runner API whose engine gives 1, 2, … to each take, which gave take 1 of each of sessions s0 to s9 a job
	url := takeServer(t, &countingJobs{live: always})
	for i := range 10 {
		takeOf(t, url, "jobs", fmt.Sprintf("s%d", i), 1)
	}

	// When a late take 2 of s0 comes, then take 2 of s9
	late, next := takeOf(t, url, "jobs", "s0", 2), takeOf(t, url, "jobs", "s9", 2)

	// Then s0's take has ended and s9's take gets job 11
	if diff := cmp.Diff([]int64{ended, 11}, []int64{late, next}); diff != "" {
		t.Errorf("given (-want +got):\n%s", diff)
	}
}

func TestRunnerAPI_AnswersATakeSentAgainWithWhatItWasGivenWhileItLastsAndAsEndedOnceItEnded(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		live func(int64) bool
		want []int64
	}{
		{name: "lasts", live: always, want: []int64{1, 2}},
		{name: "ended", live: func(int64) bool { return false }, want: []int64{ended, 2}},
	}
	for _, c := range cases {
		for _, kind := range []string{"jobs", "actions"} {
			t.Run(c.name+"/"+kind, func(t *testing.T) {
				t.Parallel()

				// Given a runner API whose engine gives 1, 2, … to each take, which gave take 1 job 1
				url := takeServer(t, &countingJobs{live: c.live})
				takeOf(t, url, kind, "s1", 1)

				// When take 1 is sent again, then take 2
				got := []int64{takeOf(t, url, kind, "s1", 1), takeOf(t, url, kind, "s1", 2)}

				// Then the copy gets job 1 while that lasts and has ended once it ended, claiming nothing, and take 2
				// gets job 2
				if diff := cmp.Diff(c.want, got); diff != "" {
					t.Errorf("given (-want +got):\n%s", diff)
				}
			})
		}
	}
}

func TestRunnerAPI_RefusesATakeWithoutASessionOrANumber(t *testing.T) {
	t.Parallel()

	// Given a runner API whose engine gives 1, 2, … to each take
	url := takeServer(t, &countingJobs{live: always})
	auth := "Bearer " + runnerKey

	// When a take without a session and one without a number come
	noSession, _ := postRunner(t, url, "jobs/take", auth, currentProtocol, `{"holder":"r1","take":1}`)
	noNumber, _ := postRunner(t, url, "jobs/take", auth, currentProtocol, `{"holder":"r1","session":"s1"}`)

	// Then both are refused with 400
	if diff := cmp.Diff([]int{400, 400}, []int{noSession, noNumber}); diff != "" {
		t.Errorf("statuses (-want +got):\n%s", diff)
	}
}
