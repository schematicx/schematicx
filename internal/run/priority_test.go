package run_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/store"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/workitem"
)

// newPriorityFixture is newFixture with max_working 1, a merge station of the given priority next to implement, and G-2
// waiting at merge, newer than G-1 at implement.
func newPriorityFixture(t *testing.T, mergePriority int) fixture {
	t.Helper()
	f := newFixture(t, "")
	f.runner.MaxWorking = 1
	factory := &f.runner.Definition.Current().Factories[0]
	merge := factory.Stations[0]
	merge.Name, merge.StartsOn, merge.Priority = "merge", definition.StartsOn{}, mergePriority
	factory.Stations = append(factory.Stations, merge)
	insertWaiting(t, f, "merge")
	return f
}

// insertWaiting stores G-2 for issue 8 at station, created after G-1.
func insertWaiting(t *testing.T, f fixture, station string) {
	t.Helper()
	if err := insertG2(t.Context(), f.store, station); err != nil {
		t.Fatalf("insert work item: %v", err)
	}
}

func insertG2(ctx context.Context, s *store.Store, station string) error {
	_, err := s.InsertWorkItem(ctx, workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 8, Author: "octocat", CreatedAt: now.Add(-time.Hour),
		}, ticket.InProgress),
		Title: "Another", Body: "More.",
		Station: station, CreatedAt: now,
	})
	return err
}

func TestRunOnce_StartsTheVisitOfTheHigherPriorityStationFirst(t *testing.T) {
	t.Parallel()

	// Given max_working 1, G-1 waiting at implement without a priority, and newer G-2 waiting at merge with priority 10
	f := newPriorityFixture(t, 10)
	order := orderLoggingClaude(t, f.runner)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-2 starts first and G-1 only once G-2's run has ended
	if diff := cmp.Diff("start G-2\nend G-2\nstart G-1\nend G-1\n", order()); diff != "" {
		t.Errorf("run order (-want +got):\n%s", diff)
	}
}

func TestRunOnce_StartsTheOldestWorkItemFirstWithoutPriorities(t *testing.T) {
	t.Parallel()

	// Given max_working 1, G-1 waiting at implement and newer G-2 waiting at merge, neither station with a priority
	f := newPriorityFixture(t, 0)
	order := orderLoggingClaude(t, f.runner)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1 starts first and G-2 only once G-1's run has ended
	if diff := cmp.Diff("start G-1\nend G-1\nstart G-2\nend G-2\n", order()); diff != "" {
		t.Errorf("run order (-want +got):\n%s", diff)
	}
}

func TestRunOnce_KeepsAStationsPriorityAfterItsFactoryChangesLetter(t *testing.T) {
	t.Parallel()

	// Given max_working 1, G-1 at implement and newer G-2 at merge with priority 10, after which the factory's letter
	// changes to H in the held definition
	f := newPriorityFixture(t, 10)
	f.runner.Definition.Current().Factories[0].Letter = "H"
	order := orderLoggingClaude(t, f.runner)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-2 still starts first, with its station's priority
	if diff := cmp.Diff("start G-2\nend G-2\nstart G-1\nend G-1\n", order()); diff != "" {
		t.Errorf("run order (-want +got):\n%s", diff)
	}
}

func TestRunOnce_FollowsAPriorityChangedWhileTheVisitsWait(t *testing.T) {
	t.Parallel()

	// Given max_working 1, G-1 at implement with priority 10 and newer G-2 at merge without one, both kept waiting by a
	// pass while paused, after which the priorities change in the held definition to merge 10 and implement none
	f := newPriorityFixture(t, 0)
	stations := f.runner.Definition.Current().Factories[0].Stations
	stations[0].Priority = 10
	if err := f.runner.Pause(t.Context(), now, "ops", "updating"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("paused RunOnce: %v", err)
	}
	if _, err := f.runner.Resume(t.Context(), now, "ops", "updated"); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	stations[0].Priority, stations[1].Priority = 0, 10
	order := orderLoggingClaude(t, f.runner)

	// When the same runner runs once more
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-2 starts first, as the changed priorities say
	if diff := cmp.Diff("start G-2\nend G-2\nstart G-1\nend G-1\n", order()); diff != "" {
		t.Errorf("run order (-want +got):\n%s", diff)
	}
}

func TestRunOnce_AVisitAtARemovedStationDoesNotStopTheOthers(t *testing.T) {
	t.Parallel()

	// Given max_working 1, G-1 waiting at a station no longer in the definition, and newer G-2 waiting at implement
	f := newFixture(t, "")
	f.runner.MaxWorking = 1
	setStation(t, f, "removed")
	insertWaiting(t, f, "implement")
	order := orderLoggingClaude(t, f.runner)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1's run failed and G-2 still ran to done
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != run.Failed {
		t.Errorf("G-1 run = %+v, want failed", d.Run)
	}
	if diff := cmp.Diff("start G-2\nend G-2\n", order()); diff != "" {
		t.Errorf("run order (-want +got):\n%s", diff)
	}
	d, err := f.store.WorkItemDetail(t.Context(), "G", 2)
	if err != nil {
		t.Fatalf("read G-2: %v", err)
	}
	if d.Run == nil || d.Run.Status != run.Done {
		t.Errorf("G-2 run = %+v, want done", d.Run)
	}
}

// spawnPriorities are the priorities of the stations of newArrivingFixture.
type spawnPriorities struct{ build, review, merge int }

// newArrivingFixture is a fixture with max_working 1, a build station that may spawn at review, a review station and a
// merge station with priorities p, G-1 waiting at build, and G-2 arriving at merge once the first pass has listed the
// waiting work items, so it waits while build runs.
func newArrivingFixture(t *testing.T, p spawnPriorities) fixture {
	t.Helper()
	var once sync.Once
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.listWaitingWorkItems = func(ctx context.Context) ([]workitem.WorkItem, error) {
			items, err := fs.Store.ListWaitingWorkItems(ctx)
			if err != nil {
				return nil, err
			}
			once.Do(func() { err = insertG2(ctx, fs.Store, "merge") })
			return items, err
		}
	})
	f.runner.MaxWorking = 1
	withStations(t, f,
		definition.Station{Name: "build", Next: to(run.End), Spawns: []string{"review"}, Priority: p.build},
		definition.Station{Name: "review", Priority: p.review, Next: definition.Next{
			Outcomes: map[string]string{"approved": run.End, "changes": "build"},
		}},
		definition.Station{Name: "merge", Next: to(run.End), Priority: p.merge},
	)
	return f
}

// spawnOrderClaude puts a claude first on PATH whose build agent spawns a review and finishes, whose review agent
// finishes approved and whose other agents finish, each logging "start <agent>" and "end <agent>" around its turn, the
// agent being the work item's ref or "review" for the spawned one. It returns the log's lines.
func spawnOrderClaude(t *testing.T, runner *run.Runner, beforeSpawn string) func() string {
	t.Helper()
	log := filepath.Join(t.TempDir(), "order")
	fakeClaudeStream(t, runner, "success.jsonl", `case "$prompt" in
*'<spawn_message>'*) agent=review ;;
*) agent=$(basename "$PWD") ;;
esac
echo "start $agent" >> '`+log+`'
case "$prompt" in
*'<spawn_message>'*) finish '`+approvedArgs+`' ;;
*'At station build.'*)
`+beforeSpawn+`
tool spawn '`+spawnArgs+`'
finish_ok ;;
*) finish_ok ;;
esac
echo "end $agent" >> '`+log+`'`)
	return func() string { return readFile(t, log) }
}

func TestRunOnce_OrdersAWaitingSpawnAndAVisitByTheirStationsPriority(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		priorities spawnPriorities
		want       string
	}{
		{
			name:       "a visit at a priority 10 station starts before a helper at a station without one",
			priorities: spawnPriorities{merge: 10},
			want:       "start G-1\nend G-1\nstart G-2\nend G-2\nstart review\nend review\n",
		},
		{
			name:       "a helper at a priority 10 station starts before a priority 5 visit though its spawner has none",
			priorities: spawnPriorities{review: 10, merge: 5},
			want:       "start G-1\nend G-1\nstart review\nend review\nstart G-2\nend G-2\n",
		},
		{
			name:       "without priorities the helper starts before the visit",
			priorities: spawnPriorities{},
			want:       "start G-1\nend G-1\nstart review\nend review\nstart G-2\nend G-2\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given max_working 1, G-1's build agent spawning a review and finishing, and G-2 arriving at merge while
			// build runs, with the stations' priorities of the case
			f := newArrivingFixture(t, tt.priorities)
			order := spawnOrderClaude(t, f.runner, "")

			// When the runner runs once
			if err := f.runner.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then build ran to its end, and the review and G-2 each started alone once the one before had ended
			if diff := cmp.Diff(tt.want, order()); diff != "" {
				t.Errorf("run order (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRunOnce_OrdersACollectingSpawnerAndAVisitByTheirStationsPriority(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		buildPriority int
		want          string
	}{
		{
			"a spawner at a priority 10 station collects before a priority 5 visit", 10,
			"start G-1\nend G-1\nstart review\nend review\nstart G-1\nend G-1\nstart G-2\nend G-2\n",
		},
		{
			"a priority 5 visit starts before a spawner collecting at a station without one", 0,
			"start G-1\nend G-1\nstart review\nend review\nstart G-2\nend G-2\nstart G-1\nend G-1\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given max_working 1, G-1's build agent at the case's priority spawning a priority 20 review and waiting
			// for it, and G-2 arriving at a priority 5 merge while build runs
			f := newArrivingFixture(t, spawnPriorities{build: tt.buildPriority, review: 20, merge: 5})
			log := filepath.Join(t.TempDir(), "order")
			fakeClaudeStream(t, f.runner, "success.jsonl", `case "$prompt" in
*'<spawn_message>'*) agent=review ;;
*) agent=$(basename "$PWD") ;;
esac
echo "start $agent" >> '`+log+`'
case "$prompt" in
*'<spawn_message>'*) finish '`+approvedArgs+`' ;;
*'At station build.'*) if [ -n "$resume" ]; then finish_ok; else tool spawn '`+spawnArgs+`'; tool wait '{}'; fi ;;
*) finish_ok ;;
esac
echo "end $agent" >> '`+log+`'`)

			// When the runner runs once
			if err := f.runner.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then the review runs first, and the collecting build and G-2 start in the case's order, each alone
			if diff := cmp.Diff(tt.want, readFile(t, log)); diff != "" {
				t.Errorf("run order (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRunOnce_NeverStopsARunningAgentForAHigherPriority(t *testing.T) {
	t.Parallel()

	// Given max_working 1, G-1's build agent without a priority spawning a review and finishing, and G-2 arriving
	// at a merge station with priority 10 while build runs
	f := newArrivingFixture(t, spawnPriorities{merge: 10})
	spawnOrderClaude(t, f.runner, "")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1's build run ended done, not stopped
	if runs := runsOfG1(t, f); len(runs) == 0 || runs[0].Station != "build" || runs[0].Status != run.Done {
		t.Errorf("runs of G-1 = %+v, want build done first", runs)
	}
}

func TestRunOnce_OrdersARepliedAgentAndAVisitByTheirStationsPriority(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name              string
		implementPriority int
		mergePriority     int
		want              string
	}{
		{
			"a priority 10 visit starts before a replied agent at a station without one", 0, 10,
			"start G-2\nend G-2\nstart G-1\nend G-1\n",
		},
		{
			"a replied agent at a priority 10 station starts before a priority 5 visit", 10, 5,
			"start G-1\nend G-1\nstart G-2\nend G-2\n",
		},
		{
			"without priorities the replied agent starts before the visit", 0, 0,
			"start G-1\nend G-1\nstart G-2\nend G-2\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given max_working 1, G-1's agent at implement replied to, and G-2 waiting at merge, with the case's priorities
			f := newFixture(t, "")
			f.runner.MaxWorking = 1
			withAskPerson(f)
			factory := &f.runner.Definition.Current().Factories[0]
			merge := factory.Stations[0]
			merge.Name, merge.StartsOn, merge.Priority = "merge", definition.StartsOn{}, tt.mergePriority
			factory.Stations[0].Priority = tt.implementPriority
			factory.Stations = append(factory.Stations, merge)
			resumableClaude(t, f.runner, "finish_ok")
			parkG1(t, f)
			if err := f.runner.Reply(t.Context(), "G", 1, "implement", 1, "Blue.", nil); err != nil {
				t.Fatalf("Reply: %v", err)
			}
			insertWaiting(t, f, "merge")
			order := orderLoggingClaude(t, f.runner)

			// When the runner runs once
			if err := f.runner.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then the two start in the case's order, each alone once the one before had ended
			if diff := cmp.Diff(tt.want, order()); diff != "" {
				t.Errorf("run order (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRunOnce_WhilePausedHoldsAHighPriorityVisitAndStartsALowerPrioritySpawn(t *testing.T) {
	t.Parallel()

	// Given max_working 1, G-1's build agent spawning a review once the runner is paused and finishing, and G-2
	// arriving at a merge station with priority 10 while build runs
	f := newArrivingFixture(t, spawnPriorities{merge: 10})
	gate := newPauseGate(t)
	order := spawnOrderClaude(t, f.runner, gate.script())

	// When the runner is paused while the build agent runs
	if err := runOncePausedMidway(t, f, gate); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the review ran after build, and G-2 stays held without a run
	if diff := cmp.Diff("start G-1\nend G-1\nstart review\nend review\n", order()); diff != "" {
		t.Errorf("run order (-want +got):\n%s", diff)
	}
	d, err := f.store.WorkItemDetail(t.Context(), "G", 2)
	if err != nil {
		t.Fatalf("read G-2: %v", err)
	}
	if d.Run != nil {
		t.Errorf("G-2 run = %+v, want none", d.Run)
	}
}

func TestRunOnce_ARepliedRunAtARemovedStationDoesNotStopTheOthers(t *testing.T) {
	t.Parallel()

	// Given max_working 1, G-1's agent replied to and then its station gone from the definition, and G-2 waiting at
	// implement
	f := newFixture(t, "")
	f.runner.MaxWorking = 1
	withAskPerson(f)
	resumableClaude(t, f.runner, "finish_ok")
	parkG1(t, f)
	if err := f.runner.Reply(t.Context(), "G", 1, "implement", 1, "Blue.", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	setStation(t, f, "removed")
	insertWaiting(t, f, "implement")
	orderLoggingClaude(t, f.runner)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-2 still ran to done
	d, err := f.store.WorkItemDetail(t.Context(), "G", 2)
	if err != nil {
		t.Fatalf("read G-2: %v", err)
	}
	if d.Run == nil || d.Run.Status != run.Done {
		t.Errorf("G-2 run = %+v, want done", d.Run)
	}
}

// breakG2sHandoff gives G-2 a done run at merge whose last event cannot be read, and queues its next run there, so its
// start fails while its handoff is written.
func breakG2sHandoff(t *testing.T, f fixture) {
	t.Helper()
	db, err := sql.Open("sqlite", f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	at := now.UTC().Format(time.RFC3339)
	if _, err := db.ExecContext(t.Context(), `
INSERT INTO runs (id, work_item_id, status, started_at, ended_at, station, agent_number)
SELECT 901, id, 'done', ?1, ?1, 'merge', 1 FROM work_items WHERE number = 2;
INSERT INTO run_entries (run_id, seq, kind, data, created_at) VALUES (901, 1, 'event', '{"event":"conflict","pr":"x"}', ?1);
INSERT INTO runs (id, work_item_id, status, started_at, station, agent_number)
SELECT 902, id, 'queued', ?1, 'merge', 2 FROM work_items WHERE number = 2;`, at); err != nil {
		t.Fatalf("break G-2's handoff: %v", err)
	}
}

func TestRunOnce_AFailedStartOfAHigherPriorityVisitDoesNotStopTheOthers(t *testing.T) {
	t.Parallel()

	// Given max_working 1, G-1 waiting at implement without a priority, and newer G-2 queued at merge with priority 10,
	// whose start fails as its earlier run's event cannot be read
	f := newPriorityFixture(t, 10)
	breakG2sHandoff(t, f)
	order := orderLoggingClaude(t, f.runner)

	// When the runner runs once
	err := f.runner.RunOnce(t.Context())

	// Then RunOnce reports G-2's failed start, and G-1 still ran to done
	if err == nil {
		t.Error("RunOnce = nil, want G-2's failed start")
	}
	if diff := cmp.Diff("start G-1\nend G-1\n", order()); diff != "" {
		t.Errorf("run order (-want +got):\n%s", diff)
	}
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != run.Done {
		t.Errorf("G-1 run = %+v, want done", d.Run)
	}
}
