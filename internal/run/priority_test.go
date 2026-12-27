package run_test

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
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
	insertWaiting(t, f, 8, "merge")
	return f
}

// insertWaiting stores G-2 for issue number at station, created after G-1.
func insertWaiting(t *testing.T, f fixture, number int, station string) {
	t.Helper()
	_, err := f.store.InsertWorkItem(t.Context(), workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: number, Author: "octocat", CreatedAt: now.Add(-time.Hour),
		}, ticket.InProgress),
		Title: "Another", Body: "More.",
		Station: station, CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("insert work item: %v", err)
	}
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
	insertWaiting(t, f, 8, "implement")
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
