package engine_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/sqlite"
)

// Recreates the move cases of FactoryToolsTest, TriageEndToEndTest, RenamedStationsTest and the re-entry case of
// FailureHandlingTest of the old engine at 723c29a5.

// withStations makes f's factory the stations, G-1 waiting at the first.
func withStations(t *testing.T, f fixture, stations ...factory.Station) {
	t.Helper()
	for i := range stations {
		stations[i].Prompt = "At station " + stations[i].Name + "."
	}
	stations[0].StartsOn = factory.StartsOn{Label: "ready"}
	f.engine.Definition.Current().Factories[0].Stations = stations
	setStation(t, f, stations[0].Name)
}

// setStation puts G-1 at station in SQL, as the store admits work items only at their factory's first station.
func setStation(t *testing.T, f fixture, station string) {
	t.Helper()
	db, err := sql.Open("sqlite", rawDSN(f.dbPath))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(t.Context(), "UPDATE work_items SET station = ? WHERE number = 1", station); err != nil {
		t.Fatalf("set station of G-1: %v", err)
	}
}

func station(name string, next factory.Next) factory.Station {
	return factory.Station{Name: name, Next: next}
}

func to(name string) factory.Next { return factory.Next{Station: name} }

// scriptedClaude puts a claude on PATH whose nth start runs the nth script, then prints the recorded successful
// stream. It returns a reader of the station each start was at, read from its prompt.
func scriptedClaude(t *testing.T, eng *engine.Engine, scripts ...string) func() []string {
	t.Helper()
	out := t.TempDir()
	var cases strings.Builder
	for i, s := range scripts {
		cases.WriteString(strconv.Itoa(i+1) + ")\n" + s + "\n;;\n")
	}
	fakeClaudeScript(t, eng, `n=$(( $(ls '`+out+`' | wc -l) + 1 ))
prompt=; prev=
for a in "$@"; do [ "$prev" = -p ] && prompt=$a; prev=$a; done
printf '%s' "$prompt" | head -n 1 > '`+out+`/'$n
case $n in
`+cases.String()+`esac
cat '`+testdataPath(t, "success.jsonl")+`'`)
	return func() []string {
		t.Helper()
		files, err := os.ReadDir(out)
		if err != nil {
			t.Fatal(err)
		}
		stations := make([]string, len(files))
		for i := range files {
			raw, err := os.ReadFile(filepath.Join(out, strconv.Itoa(i+1)))
			if err != nil {
				t.Fatal(err)
			}
			stations[i] = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(string(raw)), "At station "), ".")
		}
		return stations
	}
}

func finishWith(outcome string) string {
	return `finish '{"outcome":"` + outcome + `","summary":"Did it.","short":"did it"}'`
}

type visit struct {
	Station string
	Number  int
	Status  factory.Status
	Outcome string
	Next    string
}

func visitsOf(t *testing.T, f fixture, number int) []visit {
	t.Helper()
	runs, err := f.store.Runs(t.Context(), "G", number)
	if err != nil {
		t.Fatalf("runs of G-%d: %v", number, err)
	}
	visits := make([]visit, 0, len(runs))
	for _, r := range runs {
		visits = append(visits, visit{
			Station: r.Station, Number: r.Number, Status: r.Status, Outcome: r.Finish.Outcome, Next: r.Finish.Next,
		})
	}
	return visits
}

func TestRunOnce_TakesAWorkItemThroughEveryStationToEnd(t *testing.T) {
	t.Parallel()

	// Given G-1 at station a of a factory a → b → c → end, and a claude that finishes at every station
	f := newFixture(t, "")
	withStations(t, f, station("a", to("b")), station("b", to("c")), station("c", to(factory.End)))
	started := scriptedClaude(t, f.engine, "finish_ok", "finish_ok", "finish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then an agent ran at a, b and c, each run is done as number 1, and G-1 reads done at c with nothing waiting
	if diff := cmp.Diff([]string{"a", "b", "c"}, started()); diff != "" {
		t.Errorf("stations of claude's starts (-want +got):\n%s", diff)
	}
	want := []visit{
		{Station: "a", Number: 1, Status: factory.RunDone, Next: "b"},
		{Station: "b", Number: 1, Status: factory.RunDone, Next: "c"},
		{Station: "c", Number: 1, Status: factory.RunDone, Next: factory.End},
	}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	d := detail(t, f.store)
	if d.Item.Station != "c" || d.Run.Status != factory.RunDone {
		t.Errorf("G-1 at %q with latest run %s, want c and done", d.Item.Station, d.Run.Status)
	}
	if waiting, err := f.store.ListWaitingWorkItems(t.Context()); err != nil || len(waiting) != 0 {
		t.Errorf("waiting work items = %v, %v; want none", waiting, err)
	}
}

func TestRunOnce_SendsTheWorkItemWhereTheChosenOutcomeLeadsAndNumbersEachRevisit(t *testing.T) {
	t.Parallel()

	for _, names := range [][3]string{{"build", "review", "merge"}, {"make_it", "look_over", "ship_it"}} {
		build, review, merge := names[0], names[1], names[2]
		t.Run(build, func(t *testing.T) {
			// Given G-1 at build of a factory build → review, whose review leads to merge on pass and back to build on
			// changes, and a claude that asks for changes once and then passes
			f := newFixture(t, "")
			withStations(t, f, station(build, to(review)),
				station(review, factory.Next{Outcomes: map[string]string{"pass": merge, "changes": build}}),
				station(merge, to(factory.End)))
			f.engine.Events = &engine.Events{}
			events, stop := f.engine.Events.Subscribe("G-1")
			defer stop()
			scriptedClaude(t, f.engine, "finish_ok", finishWith("changes"), "finish_ok", finishWith("pass"), "finish_ok")

			// When the engine runs once
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then changes queued build again as number 2 and pass went to merge, each review run holding its outcome
			// and exit, as its done entry does
			want := []visit{
				{Station: build, Number: 1, Status: factory.RunDone, Next: review},
				{Station: review, Number: 1, Status: factory.RunDone, Outcome: "changes", Next: build},
				{Station: build, Number: 2, Status: factory.RunDone, Next: review},
				{Station: review, Number: 2, Status: factory.RunDone, Outcome: "pass", Next: merge},
				{Station: merge, Number: 1, Status: factory.RunDone, Next: factory.End},
			}
			if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
				t.Errorf("runs (-want +got):\n%s", diff)
			}
			var exits []visit
			for _, e := range drain(events) {
				if e.Entry == nil || e.Entry.Kind != factory.KindDone {
					continue
				}
				var data factory.EndData
				if err := json.Unmarshal(e.Entry.Data, &data); err != nil {
					t.Fatalf("done entry %s: %v", e.Entry.Data, err)
				}
				exits = append(exits, visit{Outcome: data.Outcome, Next: data.Next})
			}
			wantExits := []visit{
				{Next: review},
				{Outcome: "changes", Next: build},
				{Next: review},
				{Outcome: "pass", Next: merge},
				{Next: factory.End},
			}
			if diff := cmp.Diff(wantExits, exits); diff != "" {
				t.Errorf("done entries' outcome and next (-want +got):\n%s", diff)
			}
		})
	}
}

// drain returns the events already published on events.
func drain(events <-chan engine.Event) []engine.Event {
	var got []engine.Event
	for {
		select {
		case e := <-events:
			got = append(got, e)
		default:
			return got
		}
	}
}

func TestRetry_QueuesTheSameAgentAsTheFailedVisit(t *testing.T) {
	t.Parallel()

	// Given G-1 that went from a to b, whose agent at b failed
	f := newFixture(t, "")
	withStations(t, f, station("a", to("b")), station("b", to(factory.End)))
	scriptedClaude(t, f.engine, "finish_ok", "exit 1")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// When retrying G-1
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}

	// Then a run is queued at b as number 1, the agent that failed
	visits := visitsOf(t, f, 1)
	want := visit{Station: "b", Number: 1, Status: factory.RunQueued}
	if diff := cmp.Diff(want, visits[len(visits)-1]); len(visits) != 3 || diff != "" {
		t.Errorf("runs %+v; latest (-want +got):\n%s", visits, diff)
	}
}

func TestRunOnce_ANextStationsRunWaitsForAWorkingSlot(t *testing.T) {
	t.Parallel()

	// Given a runner of 1 place, G-1 at a of a factory a → b → end, G-2 admitted after it at a, and a claude that logs when
	// it starts and when it is about to exit
	f := newFixture(t, "")
	withStations(t, f, station("a", to("b")), station("b", to(factory.End)))
	_, err := f.store.InsertWorkItem(t.Context(), factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 8, Author: "octocat", CreatedAt: now.Add(-time.Hour),
		}, factory.InProgress),
		Title:   "Colour the button",
		Body:    "The save button is grey.",
		Station: "a", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("insert G-2: %v", err)
	}
	f.setPlaces(t, 1)
	log := filepath.Join(t.TempDir(), "log")
	logged := "echo start >> '" + log + "'\nfinish_ok\necho end >> '" + log + "'"
	scriptedClaude(t, f.engine, logged, logged, logged, logged)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the four runs went one at a time, and both items ended done
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Repeat("start\nend\n", 4)
	if string(raw) != want {
		t.Errorf("log = %q, want four starts each followed by its end", raw)
	}
	for _, n := range []int{1, 2} {
		visits := visitsOf(t, f, n)
		if last := visits[len(visits)-1]; last.Status != factory.RunDone || last.Next != factory.End {
			t.Errorf("G-%d runs %+v, want its last done at end", n, visits)
		}
	}
}

func TestRunOnce_TheNextStationsWorktreeHoldsWhatTheFirstStationCommitted(t *testing.T) {
	t.Parallel()

	// Given G-1 at a of a factory a → b → end, and a claude that commits a file at a and copies it out at b
	f := newFixture(t, "")
	withStations(t, f, station("a", to("b")), station("b", to(factory.End)))
	seen := filepath.Join(t.TempDir(), "seen")
	scriptedClaude(t, f.engine,
		"echo from-a > handed.txt && git add handed.txt && "+
			"git -c user.name=test -c user.email=test commit --quiet -m handed || exit 1\nfinish_ok",
		"cp handed.txt '"+seen+"'\nfinish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then b's agent found the file a's agent committed on the branch
	raw, err := os.ReadFile(seen)
	if err != nil || string(raw) != "from-a\n" {
		t.Errorf("b saw %q, %v; want from-a", raw, err)
	}
	if out := gitIn(t, f.clone, "log", "--format=%s", branch); !strings.HasPrefix(out, "handed\n") {
		t.Errorf("the branch log = %q, want the commit handed on top", out)
	}
}

func TestRunOnce_TheNextStationsIssueEntryCarriesTheLabelTheWorkItemEnteredOn(t *testing.T) {
	t.Parallel()

	// Given G-1 at a, which starts on the label ready, of a factory a → b → end, where b starts on no label
	f := newFixture(t, "")
	withStations(t, f, station("a", to("b")), station("b", to(factory.End)))
	f.engine.Events = &engine.Events{}
	events, stop := f.engine.Events.Subscribe("G-1")
	defer stop()
	scriptedClaude(t, f.engine, "finish_ok", "finish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then both runs' issue entries carry the label ready
	var labels []string
	for _, e := range drain(events) {
		if e.Entry == nil || e.Entry.Kind != factory.KindIssue {
			continue
		}
		var data factory.IssueData
		if err := json.Unmarshal(e.Entry.Data, &data); err != nil {
			t.Fatalf("issue entry %s: %v", e.Entry.Data, err)
		}
		labels = append(labels, data.Label)
	}
	if diff := cmp.Diff([]string{"ready", "ready"}, labels); diff != "" {
		t.Errorf("issue entries' labels (-want +got):\n%s", diff)
	}
}

// moveHeldStore holds each move after its commit until the work item's next run has published its issue entry, or
// until a short wait shows the engine keeps that run back.
type moveHeldStore struct {
	*sqlite.Store
	engine *engine.Engine
	events <-chan engine.Event
}

func (s moveHeldStore) FinishRunAndMove(ctx context.Context, runID int64, last factory.Entry, finish factory.Finish,
	to factory.Arrival, at time.Time,
) (int64, int64, *factory.Move, error) {
	entrySeq, endSeq, moved, err := s.Store.FinishRunAndMove(ctx, runID, last, finish, to, at)
	if err != nil || moved == nil {
		return entrySeq, endSeq, moved, err
	}
	drain(s.events)
	s.engine.Wake()
	held := time.After(300 * time.Millisecond)
	for {
		select {
		case e := <-s.events:
			if e.Entry != nil && e.Entry.Kind == factory.KindIssue {
				return entrySeq, endSeq, moved, err
			}
		case <-held:
			return entrySeq, endSeq, moved, err
		}
	}
}

func TestRunOnce_PublishesTheMoveBeforeTheNextStationsRunPublishesAnything(t *testing.T) {
	t.Parallel()

	// Given G-1 at a of a factory a → b → end with a spare working slot, and a store that, right after the move
	// commits, wakes the engine and holds back the move's events until b's run published its issue entry
	f := newFixture(t, "")
	withStations(t, f, station("a", to("b")), station("b", to(factory.End)))
	f.engine.Events = &engine.Events{}
	barrier, stopBarrier := f.engine.Events.Subscribe("G-1")
	defer stopBarrier()
	f.engine.Store = moveHeldStore{Store: f.store, engine: f.engine, events: barrier}
	events, stop := f.engine.Events.Subscribe("G-1")
	defer stop()
	scriptedClaude(t, f.engine, "finish_ok", "finish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then every event of G-1 came out with a seq above the one before
	var last int64
	for _, e := range drain(events) {
		if e.Seq <= last {
			t.Fatalf("event %+v has seq %d after seq %d", e, e.Seq, last)
		}
		last = e.Seq
	}
}
