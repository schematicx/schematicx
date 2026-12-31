package sqlite

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/schematicx/schematicx/internal/factory"
)

func TestSpawnRun_LeavesTheWorkItemsShownRunAndRetryOnItsMainLine(t *testing.T) {
	// Given G-1 whose run failed and spawned a run that is queued
	s := openRunStore(t)
	failed := failedRun(t, s)
	if _, _, err := s.SpawnRun(t.Context(), failed, "review", "Review it", "Check it.", 0, admitted); err != nil {
		t.Fatalf("spawn: %v", err)
	}

	// When reading G-1, the waiting work items and the work items with runs, then retrying G-1 and starting it
	d := detail(t, s)
	waiting, err := s.ListWaitingWorkItems(t.Context())
	if err != nil {
		t.Fatalf("list waiting: %v", err)
	}
	withRuns, err := s.ListWorkItemsWithRuns(t.Context())
	if err != nil {
		t.Fatalf("list with runs: %v", err)
	}
	if _, err := s.QueueRun(t.Context(), "G", 1, factory.RunFailed, admitted); err != nil {
		t.Fatalf("retry: %v", err)
	}
	started, _, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}

	// Then the failed run is G-1's shown run, G-1 is not waiting, the retry queues and starts a main-line run and the
	// spawn stays queued
	if d.Run == nil || d.Run.ID != failed {
		t.Errorf("shown run = %+v, want the failed run %d", d.Run, failed)
	}
	if len(waiting) != 0 {
		t.Errorf("waiting = %+v, want none", waiting)
	}
	if len(withRuns) != 1 || withRuns[0].Run == nil || withRuns[0].Run.ID != failed {
		t.Errorf("work items with runs = %+v, want G-1 with the failed run", withRuns)
	}
	spawns, err := s.ListQueuedSpawns(t.Context())
	if err != nil {
		t.Fatalf("list spawns: %v", err)
	}
	if len(spawns) != 1 || spawns[0].ID == started {
		t.Errorf("queued spawns = %+v, want the spawn still queued apart from run %d", spawns, started)
	}
}

func TestSpawnRun_QueuesTheNextAgentAtTheStationOneLevelDeeperUntilStarted(t *testing.T) {
	// Given G-1 with a running run at its station, agent 1
	s := openRunStore(t)
	parent, _, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}

	// When it spawns a run at review and the spawn is started
	runID, number, err := s.SpawnRun(t.Context(), parent, "review", "Review it", "Check it.", 0, admitted)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	queued, err := s.ListQueuedSpawns(t.Context())
	if err != nil {
		t.Fatalf("list spawns: %v", err)
	}
	startErr := s.StartQueuedSpawn(t.Context(), runID, admitted)
	again := s.StartQueuedSpawn(t.Context(), runID, admitted)
	left, err := s.ListQueuedSpawns(t.Context())
	if err != nil {
		t.Fatalf("list spawns: %v", err)
	}

	// Then the spawn is agent 1 at review, listed queued with its spawner, title, message and depth 1 until it starts,
	// once
	want := []factory.QueuedSpawn{{
		ID: runID, Station: "review", Number: 1,
		SpawnedBy: factory.SpawnedBy{RunID: parent, Station: detail(t, s).Item.Station, Number: 1},
		Title:     "Review it", Message: "Check it.", Depth: 1,
	}}
	if number != 1 {
		t.Errorf("number = %d, want 1", number)
	}
	if diff := cmp.Diff(want, queued, cmpopts.IgnoreFields(factory.QueuedSpawn{}, "Item")); diff != "" {
		t.Errorf("queued spawns (-want +got):\n%s", diff)
	}
	if startErr != nil || !errors.Is(again, ErrNotFound) || len(left) != 0 {
		t.Errorf("start = %v, again = %v, left = %+v; want started once and none left", startErr, again, left)
	}
}

// spawnerWithTwoSpawns is G-1 with a running main-line run that spawned two running review runs, returned in order.
func spawnerWithTwoSpawns(t *testing.T, s *Store) (spawner, first, second int64) {
	t.Helper()
	spawner, _, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	spawned := make([]int64, 2)
	for i, title := range []string{"Review the label", "Review the docs"} {
		id, _, err := s.SpawnRun(t.Context(), spawner, "review", title, "Check it.", 0, admitted)
		if err != nil {
			t.Fatalf("spawn: %v", err)
		}
		if err := s.StartQueuedSpawn(t.Context(), id, admitted); err != nil {
			t.Fatalf("start spawn: %v", err)
		}
		spawned[i] = id
	}
	return spawner, spawned[0], spawned[1]
}

func endSpawn(t *testing.T, s *Store, runID int64, status factory.Status, reason string, finish factory.Finish) {
	t.Helper()
	if _, _, err := s.EndRunWithEntry(t.Context(), runID, newEntry(t, string(status)), status, reason, finish,
		admitted); err != nil {
		t.Fatalf("end spawn %d: %v", runID, err)
	}
}

func collectable(t *testing.T, s *Store) []int64 {
	t.Helper()
	spawners, err := s.ListCollectableSpawners(t.Context())
	if err != nil {
		t.Fatalf("list collectable spawners: %v", err)
	}
	ids := make([]int64, 0, len(spawners))
	for _, sp := range spawners {
		ids = append(ids, sp.ID)
	}
	return ids
}

func TestCollectSpawns_ResumesTheSpawnerWithEachEndedSpawnsResultOnce(t *testing.T) {
	// Given a spawner parked on its spawns, one of which ended done approved and the other failed
	s := openRunStore(t)
	spawner, first, second := spawnerWithTwoSpawns(t, s)
	if _, err := s.ParkRunOnSpawns(t.Context(), spawner); err != nil {
		t.Fatalf("park: %v", err)
	}
	endSpawn(t, s, first, factory.RunDone, "", factory.Finish{Summary: "Reads well.", Short: "approved", Outcome: "approved"})
	endSpawn(t, s, second, factory.RunFailed, "stopped at the time limit of 1h", factory.Finish{})

	// When listing the collectable spawners, collecting the spawner's spawns, then collecting again
	listed := collectable(t, s)
	collected, err := s.CollectSpawns(t.Context(), spawner)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	_, again := s.CollectSpawns(t.Context(), spawner)

	// Then the spawner is listed, both results come back in order, the spawner runs again no longer waiting on
	// spawns, it is no longer listed, it has no spawn left to collect and a second collect finds nothing
	if diff := cmp.Diff([]int64{spawner}, listed); diff != "" {
		t.Errorf("collectable (-want +got):\n%s", diff)
	}
	want := []factory.SpawnResult{
		{
			Station: "review", Number: 1, Title: "Review the label", Status: factory.RunDone, Outcome: "approved",
			Summary: "Reads well.",
		},
		{
			Station: "review", Number: 2, Title: "Review the docs", Status: factory.RunFailed,
			Reason: "stopped at the time limit of 1h",
		},
	}
	if diff := cmp.Diff(want, collected.Results); diff != "" {
		t.Errorf("results (-want +got):\n%s", diff)
	}
	if d := detail(t, s); d.Run.Status != factory.RunRunning || d.Run.WaitsOnSpawns {
		t.Errorf("spawner = %+v, want running and not waiting on spawns", d.Run)
	}
	if ids := collectable(t, s); len(ids) != 0 {
		t.Errorf("collectable after = %v, want none", ids)
	}
	if n, err := s.CountUncollectedSpawns(t.Context(), spawner); err != nil || n != 0 {
		t.Errorf("uncollected = %d, %v; want 0", n, err)
	}
	if !errors.Is(again, ErrNotFound) {
		t.Errorf("second collect = %v, want ErrNotFound", again)
	}
}

func TestCollectSpawns_WaitsUntilEveryUncollectedSpawnHasEnded(t *testing.T) {
	// Given a spawner parked on two spawns, only the first of which has ended
	s := openRunStore(t)
	spawner, first, _ := spawnerWithTwoSpawns(t, s)
	if _, err := s.ParkRunOnSpawns(t.Context(), spawner); err != nil {
		t.Fatalf("park: %v", err)
	}
	endSpawn(t, s, first, factory.RunDone, "", factory.Finish{Summary: "Reads well.", Short: "approved"})

	// When listing the collectable spawners and collecting the spawner
	listed := collectable(t, s)
	_, err := s.CollectSpawns(t.Context(), spawner)

	// Then it is not listed, the collect finds nothing and the spawner still waits on its spawns
	if len(listed) != 0 {
		t.Errorf("collectable = %v, want none", listed)
	}
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("collect = %v, want ErrNotFound", err)
	}
	if d := detail(t, s); d.Run.Status != factory.RunWaiting || !d.Run.WaitsOnSpawns {
		t.Errorf("spawner = %+v, want waiting on spawns", d.Run)
	}
}

func TestCollectSpawns_CollectsTheSpawnsAnEarlierRunOfTheSameAgentMade(t *testing.T) {
	// Given G-1 whose first run spawned two reviews and failed before wait, and whose retry waits on spawns while
	// both reviews have ended
	s := openRunStore(t)
	first, review1, review2 := spawnerWithTwoSpawns(t, s)
	if _, err := s.EndRun(t.Context(), first, factory.RunFailed, "stopped by a restart", admitted); err != nil {
		t.Fatalf("end run: %v", err)
	}
	if _, err := s.QueueRun(t.Context(), "G", 1, factory.RunFailed, admitted); err != nil {
		t.Fatalf("retry: %v", err)
	}
	retry, _, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start retry: %v", err)
	}
	uncollected, err := s.CountUncollectedSpawns(t.Context(), retry)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if _, err := s.ParkRunOnSpawns(t.Context(), retry); err != nil {
		t.Fatalf("park: %v", err)
	}
	endSpawn(t, s, review1, factory.RunDone, "", factory.Finish{Summary: "Fine.", Short: "fine"})
	endSpawn(t, s, review2, factory.RunDone, "", factory.Finish{Summary: "Fine too.", Short: "fine"})

	// When listing the collectable spawners and collecting the retry
	listed := collectable(t, s)
	collected, err := s.CollectSpawns(t.Context(), retry)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}

	// Then the retry had both reviews to wait on, is listed, and collects both results
	if uncollected != 2 {
		t.Errorf("uncollected before wait = %d, want 2", uncollected)
	}
	if diff := cmp.Diff([]int64{retry}, listed); diff != "" {
		t.Errorf("collectable (-want +got):\n%s", diff)
	}
	if len(collected.Results) != 2 {
		t.Errorf("results = %+v, want both reviews", collected.Results)
	}
}

func TestReplyToRun_RefusesARunWaitingOnItsSpawns(t *testing.T) {
	// Given a spawner parked on its spawns
	s := openRunStore(t)
	spawner, _, _ := spawnerWithTwoSpawns(t, s)
	if _, err := s.ParkRunOnSpawns(t.Context(), spawner); err != nil {
		t.Fatalf("park: %v", err)
	}
	station := detail(t, s).Item.Station

	// When a person replies to it
	_, _, err := s.ReplyToRun(t.Context(), "G", 1, station, 1, newEntry(t, factory.KindReply), "Blue.", nil)

	// Then the reply is refused as for a run not waiting on the person
	if !errors.Is(err, factory.ErrStatusDiffers) {
		t.Errorf("reply = %v, want ErrStatusDiffers", err)
	}
}

func TestSpawnTally_CountsTheSpawnsOfEveryRunOfTheAgentButNotThoseOfItsSpawns(t *testing.T) {
	// Given G-1 whose first run of agent 1 spawned two reviews and a docs run and failed, whose retry of the same agent
	// spawned one review, and whose first review spawned a docs run of its own
	s := openRunStore(t)
	first, _, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	spawn := func(parent int64, station string) int64 {
		t.Helper()
		id, _, err := s.SpawnRun(t.Context(), parent, station, "Look", "Look at it.", 0, admitted)
		if err != nil {
			t.Fatalf("spawn: %v", err)
		}
		return id
	}
	review := spawn(first, "review")
	spawn(first, "review")
	spawn(first, "docs")
	spawn(review, "docs")
	if _, err := s.EndRun(t.Context(), first, factory.RunFailed, "boom", admitted); err != nil {
		t.Fatalf("end run: %v", err)
	}
	if _, err := s.QueueRun(t.Context(), "G", 1, factory.RunFailed, admitted); err != nil {
		t.Fatalf("retry: %v", err)
	}
	second, _, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start retry: %v", err)
	}
	spawn(second, "review")

	// When tallying the spawns of the retry's agent
	got, err := s.SpawnTally(t.Context(), second)
	if err != nil {
		t.Fatalf("tally: %v", err)
	}

	// Then the agent has four uncollected spawns: three at review and one at docs
	want := factory.SpawnTally{Uncollected: 4, ByStation: map[string]int{"review": 3, "docs": 1}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("tally (-want +got):\n%s", diff)
	}
}

func TestSpawnTally_CountsCollectedSpawnsByStationButNotAsUncollected(t *testing.T) {
	// Given a spawner whose two review spawns ended and were collected
	s := openRunStore(t)
	spawner, first, second := spawnerWithTwoSpawns(t, s)
	if _, err := s.ParkRunOnSpawns(t.Context(), spawner); err != nil {
		t.Fatalf("park: %v", err)
	}
	endSpawn(t, s, first, factory.RunDone, "", factory.Finish{Summary: "Fine.", Short: "fine"})
	endSpawn(t, s, second, factory.RunDone, "", factory.Finish{Summary: "Fine.", Short: "fine"})
	if _, err := s.CollectSpawns(t.Context(), spawner); err != nil {
		t.Fatalf("collect: %v", err)
	}

	// When tallying its spawns
	got, err := s.SpawnTally(t.Context(), spawner)
	if err != nil {
		t.Fatalf("tally: %v", err)
	}

	// Then none is uncollected, and both count at review
	if diff := cmp.Diff(factory.SpawnTally{ByStation: map[string]int{"review": 2}}, got); diff != "" {
		t.Errorf("tally (-want +got):\n%s", diff)
	}
}

func TestCountLiveSpawns_CountsRunningAndQueuedSpawnsOfTheLettersOpenWorkItemsByStation(t *testing.T) {
	// Given G-1 running with a running and a queued implement spawn, a running and a done review spawn; G-2 done
	// with a running implement spawn; and H-1 of another factory with a running implement spawn
	s := openRunStore(t)
	for _, item := range []factory.WorkItem{
		newWorkItem("g", "acme/widgets", 8, admitted), newWorkItem("h", "acme/widgets", 9, admitted),
	} {
		if _, err := s.InsertWorkItem(t.Context(), item); err != nil {
			t.Fatalf("insert work item: %v", err)
		}
	}
	g1 := startMainRun(t, s, "G", 1)
	spawnRunning(t, s, g1, "implement")
	if _, _, err := s.SpawnRun(t.Context(), g1, "implement", "Implement it", "Do it.", 0, admitted); err != nil {
		t.Fatalf("spawn: %v", err)
	}
	spawnRunning(t, s, g1, "review")
	if _, err := s.EndRun(t.Context(), spawnRunning(t, s, g1, "review"), factory.RunDone, "", admitted); err != nil {
		t.Fatalf("end spawn: %v", err)
	}
	g2 := startMainRun(t, s, "G", 2)
	spawnRunning(t, s, g2, "implement")
	if _, err := s.EndRun(t.Context(), g2, factory.RunDone, "", admitted); err != nil {
		t.Fatalf("end G-2: %v", err)
	}
	spawnRunning(t, s, startMainRun(t, s, "H", 1), "implement")

	// When counting the live spawns of letter G
	counts, err := s.CountLiveSpawns(t.Context(), "G")
	if err != nil {
		t.Fatalf("count: %v", err)
	}

	// Then only G-1's running and queued spawns count, by station
	if diff := cmp.Diff(map[string]int{"implement": 2, "review": 1}, counts); diff != "" {
		t.Errorf("counts (-want +got):\n%s", diff)
	}
}

func startMainRun(t *testing.T, s *Store, letter string, number int) int64 {
	t.Helper()
	id, _, err := s.StartRun(t.Context(), letter, number, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start %s-%d: %v", letter, number, err)
	}
	return id
}

func spawnRunning(t *testing.T, s *Store, parent int64, station string) int64 {
	t.Helper()
	id, _, err := s.SpawnRun(t.Context(), parent, station, "Do a part", "Do it.", 0, admitted)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if err := s.StartQueuedSpawn(t.Context(), id, admitted); err != nil {
		t.Fatalf("start spawn: %v", err)
	}
	return id
}

func TestListSpawns_ReturnsTheSubissueEachSpawnBuilds(t *testing.T) {
	// Given G-1's running agent that spawned implement for sub-issue #8 and a review for none
	s := openRunStore(t)
	parent, _, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	implement, _, err := s.SpawnRun(t.Context(), parent, "implement", "Build #8", "Do it.", 8, admitted)
	if err != nil {
		t.Fatalf("spawn implement: %v", err)
	}
	review, _, err := s.SpawnRun(t.Context(), parent, "review", "Review it", "Check it.", 0, admitted)
	if err != nil {
		t.Fatalf("spawn review: %v", err)
	}

	// When listing the agent's spawns
	spawns, err := s.ListSpawns(t.Context(), parent)
	if err != nil {
		t.Fatalf("list spawns: %v", err)
	}

	// Then the implement spawn names #8 and the review none
	want := []factory.Spawn{
		{RunID: implement, Station: "implement", Number: 2, Subissue: 8},
		{RunID: review, Station: "review", Number: 1},
	}
	if diff := cmp.Diff(want, spawns); diff != "" {
		t.Errorf("spawns (-want +got):\n%s", diff)
	}
}

func TestCollectSpawns_NamesTheSubissueEachSpawnBuilt(t *testing.T) {
	// Given a spawner parked on an implement spawn for sub-issue #8 and a review for none, both done
	s := openRunStore(t)
	spawner, _, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	spawned := make([]int64, 0, 2)
	for _, sp := range []struct {
		station  string
		subissue int
	}{{"implement", 8}, {"review", 0}} {
		id, _, err := s.SpawnRun(t.Context(), spawner, sp.station, "Do "+sp.station, "Do it.", sp.subissue, admitted)
		if err != nil {
			t.Fatalf("spawn %s: %v", sp.station, err)
		}
		if err := s.StartQueuedSpawn(t.Context(), id, admitted); err != nil {
			t.Fatalf("start spawn: %v", err)
		}
		spawned = append(spawned, id)
	}
	if _, err := s.ParkRunOnSpawns(t.Context(), spawner); err != nil {
		t.Fatalf("park: %v", err)
	}
	for _, id := range spawned {
		endSpawn(t, s, id, factory.RunDone, "", factory.Finish{Summary: "Done.", Short: "done"})
	}

	// When collecting the spawner's spawns
	collected, err := s.CollectSpawns(t.Context(), spawner)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}

	// Then the implement result names #8 and the review result none
	got := make([]int, 0, len(collected.Results))
	for _, res := range collected.Results {
		got = append(got, res.Subissue)
	}
	if diff := cmp.Diff([]int{8, 0}, got); diff != "" {
		t.Errorf("subissues (-want +got):\n%s", diff)
	}
}

func TestCollectSpawns_ResumesTheSpawnerUnremindedWithoutAFallback(t *testing.T) {
	// Given a spawner that was reminded and keeps a fallback prompt, parked on its two spawns, both of which ended
	s := openRunStore(t)
	spawner, first, second := spawnerWithTwoSpawns(t, s)
	if err := s.SetRunReminded(t.Context(), spawner); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRunFallback(t.Context(), spawner, "Start afresh."); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ParkRunOnSpawns(t.Context(), spawner); err != nil {
		t.Fatalf("park: %v", err)
	}
	endSpawn(t, s, first, factory.RunDone, "", factory.Finish{Summary: "Reads well.", Short: "approved"})
	endSpawn(t, s, second, factory.RunDone, "", factory.Finish{Summary: "Reads well.", Short: "approved"})

	// When collecting the spawner's spawns
	if _, err := s.CollectSpawns(t.Context(), spawner); err != nil {
		t.Fatalf("collect: %v", err)
	}

	// Then the resumed spawner was not reminded and has no fallback
	got, err := s.RunResume(t.Context(), spawner)
	if err != nil {
		t.Fatal(err)
	}
	if got.Reminded || got.Fallback != "" {
		t.Errorf("reminded %v, fallback %q; want false and none", got.Reminded, got.Fallback)
	}
}
