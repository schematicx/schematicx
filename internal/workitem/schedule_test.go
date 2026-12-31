package workitem_test

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/sqlite/sqlitetest"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/sqlite"
	"github.com/schematicx/schematicx/internal/workitem"
)

// Recreates ScheduledTicksTest of the old engine. 17 December 2026 is a Thursday.

func at(day, hour, minute int) time.Time {
	return time.Date(2026, 12, day, hour, minute, 0, 0, time.UTC)
}

type scheduleFixture struct {
	poller *workitem.Poller
	store  *sqlite.Store
	logs   *bytes.Buffer
	clock  *time.Time
}

// newSchedulePoller returns a poller over acme/widgets and acme/gadgets and factory g whose station sweep runs on
// "0 9 * * *" in UTC, limited to repos when any are given.
func newSchedulePoller(t *testing.T, repos ...string) scheduleFixture {
	t.Helper()
	s := sqlitetest.Open(t)
	return scheduleFixtureOn(s, repos...)
}

func scheduleFixtureOn(s *sqlite.Store, repos ...string) scheduleFixture {
	var logs bytes.Buffer
	clock := new(time.Time)
	def := factory.Definition{Factories: []factory.Factory{{
		Key: "g", Letter: "G",
		Stations: []factory.Station{{
			Name:     "sweep",
			StartsOn: factory.StartsOn{Schedule: "0 9 * * *", Repos: repos},
		}},
	}}}
	p := &workitem.Poller{
		Store:      s,
		Definition: definition.Fixed(def),
		Repos:      []string{"acme/widgets", "acme/gadgets"},
		Logger:     slog.New(slog.NewTextHandler(&logs, nil)),
		Now:        func() time.Time { return *clock },
	}
	return scheduleFixture{poller: p, store: s, logs: &logs, clock: clock}
}

func (f scheduleFixture) passAt(t *testing.T, now time.Time) {
	t.Helper()
	*f.clock = now
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatalf("PollOnce at %s: %v", now, err)
	}
}

type scheduled struct {
	Number      int
	Repo        string
	Station     string
	ScheduledBy string
	Issue       int
	Title       string
}

// items are the stored work items, oldest first.
func (f scheduleFixture) items(t *testing.T) []scheduled {
	t.Helper()
	items, err := f.store.ListWorkItems(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := []scheduled{}
	for i := len(items) - 1; i >= 0; i-- {
		w := items[i]
		got = append(got, scheduled{w.Number, w.Repo, w.Station, w.ScheduledBy, github.IssueNumber(w.Ticket), w.Title})
	}
	return got
}

// closeItem runs G-<number> done to end.
func (f scheduleFixture) closeItem(t *testing.T, number int) {
	t.Helper()
	entry := func(kind string) factory.Entry {
		e, err := factory.NewEntry(kind, factory.MessageData{Text: kind}, *f.clock)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	runID, _, err := f.store.StartRun(t.Context(), "G", number, *f.clock, entry(factory.KindIssue))
	if err != nil {
		t.Fatalf("start run of G-%d: %v", number, err)
	}
	_, _, _, err = f.store.FinishRunAndMove(t.Context(), runID, entry(factory.KindDone), factory.Finish{Next: factory.End},
		factory.Arrival{Station: factory.End}, *f.clock)
	if err != nil {
		t.Fatalf("finish G-%d to end: %v", number, err)
	}
}

func TestPollOnce_StartsNothingBeforeTheScheduleIsDue(t *testing.T) {
	// Given a sweep station on 0 9 * * * first seen on the 16th at 10:00
	f := newSchedulePoller(t)
	f.passAt(t, at(16, 10, 0))

	// When polling on the 17th at 08:59
	f.passAt(t, at(17, 8, 59))

	// Then no work item is started
	if got := f.items(t); len(got) != 0 {
		t.Errorf("items = %+v, want none", got)
	}
}

func TestPollOnce_StartsOneScheduledItemPerServedRepoWhenDue(t *testing.T) {
	// Given a sweep station on 0 9 * * * over two served repos, first seen on the 16th at 10:00
	f := newSchedulePoller(t)
	f.passAt(t, at(16, 10, 0))

	// When polling on Thursday the 17th at 09:00
	f.passAt(t, at(17, 9, 0))

	// Then one item per repo is started at sweep, scheduled by sweep, with no issue and the tick in its title
	want := []scheduled{
		{1, "acme/widgets", "sweep", "sweep", 0, "Sweep · Thu 09:00"},
		{2, "acme/gadgets", "sweep", "sweep", 0, "Sweep · Thu 09:00"},
	}
	if diff := cmp.Diff(want, f.items(t)); diff != "" {
		t.Errorf("items (-want +got):\n%s", diff)
	}
}

func TestPollOnce_TitlesTheItemWithTheTickInTheScheduleZone(t *testing.T) {
	// Given a sweep station on 0 9 * * * in a zone an hour ahead of UTC, first seen on the 16th at 10:00 UTC
	f := newSchedulePoller(t, "acme/widgets")
	f.poller.Zone = time.FixedZone("CET", 3600)
	f.passAt(t, at(16, 10, 0))

	// When polling on the 17th at 08:00 UTC
	f.passAt(t, at(17, 8, 0))

	// Then one item is started, titled with 09:00 in the zone
	want := []scheduled{{1, "acme/widgets", "sweep", "sweep", 0, "Sweep · Thu 09:00"}}
	if diff := cmp.Diff(want, f.items(t)); diff != "" {
		t.Errorf("items (-want +got):\n%s", diff)
	}
}

func TestPollOnce_StartsNothingForAStationFirstSeenUntilItsNextRun(t *testing.T) {
	// Given a sweep station on 0 9 * * * with no stored tick, first seen on the 17th at 10:00
	f := newSchedulePoller(t)
	f.passAt(t, at(17, 10, 0))

	// When polling on the 18th at 08:59
	f.passAt(t, at(18, 8, 59))

	// Then no work item is started
	if got := f.items(t); len(got) != 0 {
		t.Errorf("items = %+v, want none", got)
	}
}

func TestPollOnce_StartsScheduledItemsOnlyInTheStationsReposIgnoringCase(t *testing.T) {
	// Given a sweep station limited to ACME/Gadgets, first seen on the 16th at 10:00
	f := newSchedulePoller(t, "ACME/Gadgets")
	f.passAt(t, at(16, 10, 0))

	// When polling on the 17th at 09:00
	f.passAt(t, at(17, 9, 0))

	// Then only acme/gadgets gets an item
	want := []scheduled{{1, "acme/gadgets", "sweep", "sweep", 0, "Sweep · Thu 09:00"}}
	if diff := cmp.Diff(want, f.items(t)); diff != "" {
		t.Errorf("items (-want +got):\n%s", diff)
	}
}

func TestPollOnce_SkipsATickWhileThePreviousItemIsOpenAndLogsIt(t *testing.T) {
	// Given the 17th's 09:00 items still open
	f := newSchedulePoller(t)
	f.passAt(t, at(16, 10, 0))
	f.passAt(t, at(17, 9, 0))

	// When polling on the 18th at 09:00
	f.passAt(t, at(18, 9, 0))

	// Then no further item is started and the skip is logged for each repo
	if got := f.items(t); len(got) != 2 {
		t.Errorf("items = %+v, want the first two only", got)
	}
	for _, repo := range []string{"acme/widgets", "acme/gadgets"} {
		msg := "skipping the tick of sweep on " + repo + ": its previous work item is still open"
		if !strings.Contains(f.logs.String(), msg) {
			t.Errorf("logs = %q, want %q", f.logs.String(), msg)
		}
	}
}

func TestPollOnce_StartsANewItemOnceThePreviousOneIsDone(t *testing.T) {
	// Given the 17th's 09:00 item on acme/widgets done to end
	f := newSchedulePoller(t, "acme/widgets")
	f.passAt(t, at(16, 10, 0))
	f.passAt(t, at(17, 9, 0))
	f.closeItem(t, 1)

	// When polling on the 18th at 09:00
	f.passAt(t, at(18, 9, 0))

	// Then a second item is started for the 18th
	want := []scheduled{
		{1, "acme/widgets", "sweep", "sweep", 0, "Sweep · Thu 09:00"},
		{2, "acme/widgets", "sweep", "sweep", 0, "Sweep · Fri 09:00"},
	}
	if diff := cmp.Diff(want, f.items(t)); diff != "" {
		t.Errorf("items (-want +got):\n%s", diff)
	}
}

func TestPollOnce_ASkippedTickWaitsForTheNextRun(t *testing.T) {
	// Given the 18th's tick skipped while the 17th's item was open, which closed on the 18th at 10:00
	f := newSchedulePoller(t, "acme/widgets")
	f.passAt(t, at(16, 10, 0))
	f.passAt(t, at(17, 9, 0))
	f.passAt(t, at(18, 9, 0))
	*f.clock = at(18, 10, 0)
	f.closeItem(t, 1)

	// When polling on the 18th at 10:00 and on the 19th at 08:59
	f.passAt(t, at(18, 10, 0))
	f.passAt(t, at(19, 8, 59))

	// Then the skipped tick starts nothing
	if got := f.items(t); len(got) != 1 {
		t.Errorf("items after the skipped tick = %+v, want the first only", got)
	}

	// When polling on the 19th at 09:00
	f.passAt(t, at(19, 9, 0))

	// Then the next run starts one item
	want := []scheduled{
		{1, "acme/widgets", "sweep", "sweep", 0, "Sweep · Thu 09:00"},
		{2, "acme/widgets", "sweep", "sweep", 0, "Sweep · Sat 09:00"},
	}
	if diff := cmp.Diff(want, f.items(t)); diff != "" {
		t.Errorf("items (-want +got):\n%s", diff)
	}
}

func TestPollOnce_StartsOneItemPerRepoAfterBeingDownAcrossThreeTicks(t *testing.T) {
	// Given a tick stored on the 17th at 09:00, both items done, and the poller stopped
	s := newSchedulePoller(t)
	s.passAt(t, at(16, 10, 0))
	s.passAt(t, at(17, 9, 0))
	s.closeItem(t, 1)
	s.closeItem(t, 2)

	// When a new poller on the same store polls on the 20th at 12:00, after the ticks of the 18th, 19th and 20th, and
	// again a minute later
	f := scheduleFixtureOn(s.store)
	f.passAt(t, at(20, 12, 0))
	f.passAt(t, at(20, 12, 1))

	// Then exactly one more item per repo is started
	if got := f.items(t); len(got) != 4 || got[2].Repo != "acme/widgets" || got[3].Repo != "acme/gadgets" {
		t.Errorf("items = %+v, want one more on each repo", got)
	}
}

func TestPollOnce_AFailedStartAfterTheStoredTickIsNotRetriedOnRestart(t *testing.T) {
	// Given a sweep station on acme/widgets seen on the 16th, and a store that fails to insert work items
	f := newSchedulePoller(t, "acme/widgets")
	f.passAt(t, at(16, 10, 0))
	f.poller.Store = failingStore{Store: f.store, failInsert: true}

	// When polling on the 17th at 09:00
	*f.clock = at(17, 9, 0)
	err := f.poller.PollOnce(t.Context())

	// Then the pass fails naming the station, repo and why
	if err == nil || err.Error() != "sweep on acme/widgets: cannot start the work item: disk full" {
		t.Errorf("PollOnce error = %v, want sweep on acme/widgets: cannot start the work item: disk full", err)
	}

	// When a restarted poller on the working store polls at 09:01
	restarted := scheduleFixtureOn(f.store, "acme/widgets")
	restarted.passAt(t, at(17, 9, 1))

	// Then nothing is started for that tick
	if got := restarted.items(t); len(got) != 0 {
		t.Errorf("items = %+v, want none", got)
	}
}

func TestPollOnce_TellsCreatedOfEachScheduledWorkItem(t *testing.T) {
	// Given a sweep station on 0 9 * * * first seen on the 16th at 10:00, and a poller noting what it created
	f := newSchedulePoller(t)
	var created []string
	f.poller.Created = func(workItem string) { created = append(created, workItem) }
	f.passAt(t, at(16, 10, 0))

	// When a pass runs after 09:00 on the 17th
	f.passAt(t, at(17, 9, 1))

	// Then it is told G-1 and G-2, the work items started on acme/widgets and acme/gadgets
	if diff := cmp.Diff([]string{"G-1", "G-2"}, created); diff != "" {
		t.Errorf("created (-want +got):\n%s", diff)
	}
}

func TestPollOnce_StartsNothingWhilePausedAndOneItemPerRepoAfterResume(t *testing.T) {
	// Given a sweep station on 0 9 * * * first seen on the 16th at 10:00, then a pause over the ticks of the 17th
	// to the 19th
	f := newSchedulePoller(t)
	f.passAt(t, at(16, 10, 0))
	paused := true
	f.poller.Paused = func() bool { return paused }
	f.passAt(t, at(17, 9, 0))
	f.passAt(t, at(19, 9, 0))
	whilePaused := f.items(t)

	// When the pause ends and the poller polls on the 19th at 12:00 and again a minute later
	paused = false
	f.passAt(t, at(19, 12, 0))
	f.passAt(t, at(19, 12, 1))

	// Then nothing started while paused, and exactly one item per repo started after resume, titled with the first
	// missed tick
	if len(whilePaused) != 0 {
		t.Errorf("items while paused = %+v, want none", whilePaused)
	}
	want := []scheduled{
		{1, "acme/widgets", "sweep", "sweep", 0, "Sweep · Thu 09:00"},
		{2, "acme/gadgets", "sweep", "sweep", 0, "Sweep · Thu 09:00"},
	}
	if diff := cmp.Diff(want, f.items(t)); diff != "" {
		t.Errorf("items (-want +got):\n%s", diff)
	}
}

func TestPollOnce_StartsNoLaterTickOfThePassOnceThePauseComes(t *testing.T) {
	// Given a sweep station on 0 9 * * * on two repos, first seen on the 16th at 10:00, and a factory paused as soon
	// as the first tick of a pass is admitted
	f := newSchedulePoller(t)
	f.passAt(t, at(16, 10, 0))
	gate := &pauseGate{}
	f.poller.Admit = func(start func() error) (bool, error) {
		admitted, err := gate.admit(start)
		gate.pause()
		return admitted, err
	}

	// When the poller polls on the 17th at 9:00
	f.passAt(t, at(17, 9, 0))

	// Then only the first repo's item started
	want := []scheduled{{1, "acme/widgets", "sweep", "sweep", 0, "Sweep · Thu 09:00"}}
	if diff := cmp.Diff(want, f.items(t)); diff != "" {
		t.Errorf("items (-want +got):\n%s", diff)
	}
}

func TestPollOnce_TicksNoScheduleForAPollerOfScopes(t *testing.T) {
	// Given a sweep station on 0 9 * * * first seen on the 16th at 10:00 by a poller whose Repos are scopes
	f := newSchedulePoller(t)
	f.poller.RepoOf = map[string]string{"acme/widgets": "acme/widgets", "acme/gadgets": "acme/gadgets"}
	f.passAt(t, at(16, 10, 0))

	// When polling on the 17th at 09:00
	f.passAt(t, at(17, 9, 0))

	// Then no work item is started
	if got := f.items(t); len(got) != 0 {
		t.Errorf("items = %+v, want none", got)
	}
}
