package sqlite

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/schematicx/schematicx/internal/factory"
)

var writeTime = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// jiraItem stores a work item of factory g from Jira ticket key and answers its number.
func jiraItem(t *testing.T, s *Store, key string) int {
	t.Helper()
	number, err := s.InsertWorkItem(t.Context(), factory.WorkItem{
		Factory: "g", Letter: "G", Repo: "acme/widgets", Title: key, Station: "build", CreatedAt: writeTime,
		Ticket: &factory.Ticket{Tracker: factory.JiraTracker, Key: key, State: factory.InProgress, CreatedAt: writeTime},
	})
	if err != nil {
		t.Fatal(err)
	}
	return number
}

func TestAddTicketStateWrite_KeepsNoSecondWriteToTheStationOfTheLatestOne(t *testing.T) {
	// Given G-1 from ABC-7 whose in progress write for build was kept and then marked done
	s := openMigrated(t)
	number := jiraItem(t, s, "ABC-7")
	first, err := s.AddTicketStateWrite(t.Context(), "G", number, factory.InProgress, "build", writeTime)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetTicketWriteOutcome(t.Context(), first.ID, factory.WriteDone, "", writeTime); err != nil {
		t.Fatal(err)
	}

	// When keeping an in progress write of G-1 for build again
	again, err := s.AddTicketStateWrite(t.Context(), "G", number, factory.InProgress, "build", writeTime.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	// Then it answers the first write, done after one try
	want := factory.TicketWrite{
		ID: first.ID, Letter: "G", Number: number, Tracker: factory.JiraTracker, Ticket: "ABC-7",
		Kind: factory.TicketStateWrite, State: factory.InProgress, Station: "build", CreatedAt: writeTime,
		Status: factory.WriteDone, Attempts: 1, NextTry: writeTime,
	}
	if diff := cmp.Diff(want, again); diff != "" {
		t.Errorf("kept write (-want +got):\n%s", diff)
	}
}

func TestAddTicketStateWrite_KeepsANewWriteForAStationTheWorkItemReturnsTo(t *testing.T) {
	// Given G-1 from ABC-7, admitted at build with its in progress write
	s := openMigrated(t)
	number := jiraItem(t, s, "ABC-7")

	// When keeping in progress writes for review, build, build again and review
	for _, station := range []string{"review", "build", "build", "review"} {
		if _, err := s.AddTicketStateWrite(t.Context(), "G", number, factory.InProgress, station, writeTime); err != nil {
			t.Fatal(err)
		}
	}

	// Then the pending writes are for build, review, build and review
	pending, err := s.PendingTicketWrites(t.Context(), factory.JiraTracker)
	if err != nil {
		t.Fatal(err)
	}
	var stations []string
	for _, w := range pending {
		stations = append(stations, w.Station)
	}
	if diff := cmp.Diff([]string{"build", "review", "build", "review"}, stations); diff != "" {
		t.Errorf("stations of the pending writes (-want +got):\n%s", diff)
	}
}

func TestAddTicketStateWrite_KeepsOneDoneWritePerWorkItem(t *testing.T) {
	// Given G-1 from ABC-7 with a done write, then an in progress write for review
	s := openMigrated(t)
	number := jiraItem(t, s, "ABC-7")
	done, err := s.AddTicketStateWrite(t.Context(), "G", number, factory.Done, "", writeTime)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTicketStateWrite(t.Context(), "G", number, factory.InProgress, "review", writeTime); err != nil {
		t.Fatal(err)
	}

	// When keeping a done write again
	again, err := s.AddTicketStateWrite(t.Context(), "G", number, factory.Done, "", writeTime.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	// Then it answers the first done write, and G-1 has one done write pending
	if again.ID != done.ID {
		t.Errorf("kept write %d, want the first done write %d", again.ID, done.ID)
	}
	pending, err := s.PendingTicketWrites(t.Context(), factory.JiraTracker)
	if err != nil {
		t.Fatal(err)
	}
	var dones int
	for _, w := range pending {
		if w.State == factory.Done {
			dones++
		}
	}
	if dones != 1 {
		t.Errorf("pending done writes = %d, want 1", dones)
	}
}

func TestPendingTicketWrites_ListsThePendingWritesOfTheTrackerOldestFirst(t *testing.T) {
	// Given G-1 from ABC-7 with a pending in progress and a pending done write, and G-2 from ABC-8 whose in progress
	// write was given up after a failed try
	s := openMigrated(t)
	g1, g2 := jiraItem(t, s, "ABC-7"), jiraItem(t, s, "ABC-8")
	keep := func(number int, state factory.State) factory.TicketWrite {
		t.Helper()
		w, err := s.AddTicketStateWrite(t.Context(), "G", number, state, "build", writeTime)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	keep(g1, factory.InProgress)
	given := keep(g2, factory.InProgress)
	keep(g1, factory.Done)
	if err := s.SetTicketWriteOutcome(t.Context(), given.ID, factory.WriteGivenUp, "no move", writeTime); err != nil {
		t.Fatal(err)
	}

	// When listing the pending writes of Jira tickets and of GitHub's
	jira, err := s.PendingTicketWrites(t.Context(), factory.JiraTracker)
	if err != nil {
		t.Fatal(err)
	}
	gitHub, err := s.PendingTicketWrites(t.Context(), "github")
	if err != nil {
		t.Fatal(err)
	}

	// Then Jira's are ABC-7's in progress and then its done write, and GitHub has none
	type write struct {
		Ticket string
		State  factory.State
	}
	var got []write
	for _, w := range jira {
		got = append(got, write{w.Ticket, w.State})
	}
	want := []write{{"ABC-7", factory.InProgress}, {"ABC-7", factory.Done}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("pending Jira writes (-want +got):\n%s", diff)
	}
	if len(gitHub) != 0 {
		t.Errorf("pending GitHub writes = %v, want none", gitHub)
	}
}

func TestSetTicketWriteOutcome_CountsEachTryAndKeepsTheLatestError(t *testing.T) {
	// Given G-1's pending in progress write
	s := openMigrated(t)
	number := jiraItem(t, s, "ABC-7")
	w, err := s.AddTicketStateWrite(t.Context(), "G", number, factory.InProgress, "build", writeTime)
	if err != nil {
		t.Fatal(err)
	}

	// When two tries fail, the second with "Jira answered 503"
	for _, msg := range []string{"timeout", "Jira answered 503"} {
		if err := s.SetTicketWriteOutcome(t.Context(), w.ID, factory.WritePending, msg, writeTime.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}

	// Then the write is still pending after two tries, with the second error and next try
	pending, err := s.PendingTicketWrites(t.Context(), factory.JiraTracker)
	if err != nil {
		t.Fatal(err)
	}
	want := []factory.TicketWrite{{
		Status: factory.WritePending, Attempts: 2, LastError: "Jira answered 503",
		NextTry: writeTime.Add(time.Hour),
	}}
	only := cmpopts.IgnoreFields(factory.TicketWrite{}, "ID", "Letter", "Number", "Tracker", "Ticket", "Kind", "State",
		"Station", "CreatedAt")
	if diff := cmp.Diff(want, pending, only); diff != "" {
		t.Errorf("pending writes (-want +got):\n%s", diff)
	}
}

func TestAddTicketCommentWrite_KeepsOneCommentPerWorkItemAndLink(t *testing.T) {
	// Given G-1 from ABC-7 whose comment about PR 5 was sent and is done as Jira's comment 10001
	s := openMigrated(t)
	number := jiraItem(t, s, "ABC-7")
	link := "https://github.com/acme/widgets/pull/5"
	first, err := s.AddTicketCommentWrite(t.Context(), "G", number, link, "Pull request: [#5]("+link+")", writeTime)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MarkTicketWriteSent(t.Context(), first.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTicketCommentDone(t.Context(), first.ID, "10001"); err != nil {
		t.Fatal(err)
	}

	// When keeping a comment of G-1 about PR 5 again, and one about PR 6
	again, err := s.AddTicketCommentWrite(t.Context(), "G", number, link, "other text", writeTime.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.AddTicketCommentWrite(t.Context(), "G", number, link[:len(link)-1]+"6", "PR 6", writeTime)
	if err != nil {
		t.Fatal(err)
	}

	// Then the one about PR 5 is the first write, sent and done as 10001 after one try, and the one about PR 6 is new
	want := factory.TicketWrite{
		ID: first.ID, Letter: "G", Number: number, Tracker: factory.JiraTracker, Ticket: "ABC-7",
		Kind: factory.TicketCommentWrite, Text: "Pull request: [#5](" + link + ")", Link: link, CreatedAt: writeTime,
		Status: factory.WriteDone, Attempts: 1, Sent: true, TrackerCommentID: "10001",
	}
	if diff := cmp.Diff(want, again); diff != "" {
		t.Errorf("kept write (-want +got):\n%s", diff)
	}
	if other.ID == first.ID || other.Status != factory.WritePending || other.Sent {
		t.Errorf("write about PR 6 = %+v, want a new pending one", other)
	}
}

func TestPullRequestsMissingTicketWrites_ListsAReplacedPRToo(t *testing.T) {
	// Given a run of G-1 from ABC-7 whose PR 5 was replaced by PR 6 before either was commented
	s := openMigrated(t)
	number := jiraItem(t, s, "ABC-7")
	run, _, err := s.StartRun(t.Context(), "G", number, writeTime, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatal(err)
	}
	const pulls = "https://github.com/acme/widgets/pull/"
	for pr, url := range map[int]string{5: pulls + "5", 6: pulls + "6"} {
		if err := s.SetPullRequest(t.Context(), run, pr, url); err != nil {
			t.Fatal(err)
		}
	}

	// When listing the PRs missing writes
	got, err := s.PullRequestsMissingTicketWrites(t.Context(), factory.JiraTracker, writeTime)
	if err != nil {
		t.Fatal(err)
	}

	// Then both lack their comment, and not yet the move to done, as G-1 has not ended
	pull := func(pr int, url string) factory.TicketPullRequest {
		return factory.TicketPullRequest{
			Letter: "G", Number: number, Repo: "acme/widgets", PR: pr, URL: url, NeedsComment: true,
		}
	}
	if diff := cmp.Diff([]factory.TicketPullRequest{pull(5, pulls+"5"), pull(6, pulls+"6")}, got); diff != "" {
		t.Errorf("PRs (-want +got):\n%s", diff)
	}
}

// stationsOfPendingWrites is the station of each pending write to tracker's tickets, oldest first.
func stationsOfPendingWrites(t *testing.T, s *Store, tracker string) []string {
	t.Helper()
	pending, err := s.PendingTicketWrites(t.Context(), tracker)
	if err != nil {
		t.Fatal(err)
	}
	var stations []string
	for _, w := range pending {
		stations = append(stations, w.Station)
	}
	return stations
}

func TestMovingAWorkItem_KeepsItsJiraTicketsWriteOverARestartRightAfterTheMove(t *testing.T) {
	finish := func(to factory.Arrival) func(*testing.T, *Store, int64) error {
		return func(t *testing.T, s *Store, runID int64) error {
			_, _, _, err := s.FinishRunAndMove(t.Context(), runID, newEntry(t, factory.KindDone),
				factory.Finish{Next: to.Station}, to, writeTime)
			return err
		}
	}
	for _, c := range []struct {
		name string
		move func(*testing.T, *Store, int64) error
	}{
		{"a finished run", finish(toReview)},
		{"a finished run to a wait station", finish(factory.Arrival{
			Station: "review", Wait: factory.WaitStation{WaitFor: factory.WaitPRMerged, Next: factory.End},
		})},
		{"a settled wait", func(t *testing.T, s *Store, runID int64) error {
			if _, _, err := s.FinishRunAndHold(t.Context(), runID, newEntry(t, factory.KindDone),
				factory.Finish{Next: "review"}, factory.WaitPRMerged, writeTime); err != nil {
				return err
			}
			_, _, _, err := s.SettleWait(t.Context(), runID, eventEntry(t), toReview, writeTime)
			return err
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Given G-1 from ABC-7, admitted at build with its run there started
			path := filepath.Join(t.TempDir(), "schematicx.db")
			s := reopen(t, path)
			number := jiraItem(t, s, "ABC-7")
			runID, _, err := s.StartRun(t.Context(), "g", number, writeTime, newEntry(t, factory.KindIssue))
			if err != nil {
				t.Fatal(err)
			}

			// When the store moves it to review and the database is opened again
			if err := c.move(t, s, runID); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			s = reopen(t, path)

			// Then the writes for build and review are pending
			if diff := cmp.Diff([]string{"build", "review"}, stationsOfPendingWrites(t, s, factory.JiraTracker)); diff != "" {
				t.Errorf("stations of the pending writes (-want +got):\n%s", diff)
			}
		})
	}
}

func TestFinishRunAndMove_KeepsNoWriteToAGitHubTicket(t *testing.T) {
	// Given G-1 from a GitHub issue with its run at implement started
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatal(err)
	}

	// When it moves to review
	finishAndMove(t, s, runID, "review")

	// Then no write to a GitHub ticket is pending
	if got := stationsOfPendingWrites(t, s, "github"); len(got) != 0 {
		t.Errorf("stations of the pending writes = %v, want none", got)
	}
}

func TestTicketWriteStationsMigration_GivesAPendingInProgressWriteItsWorkItemsStation(t *testing.T) {
	// Given a database at migration 0058 holding G-1 from ABC-7 at build with a pending in progress write
	path := filepath.Join(t.TempDir(), "schematicx.db")
	s, _, err := open(t.Context(), path, migrationsUpTo(t, 58))
	if err != nil {
		t.Fatalf("open at 0058: %v", err)
	}
	item := newWorkItem("g", "acme/widgets", 7, writeTime)
	item.Station = "build"
	item.Ticket.Tracker, item.Ticket.Key, item.Ticket.State = factory.JiraTracker, "ABC-7", factory.ToDo
	if _, err := s.InsertWorkItem(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	if _, err := s.writer.ExecContext(t.Context(), "INSERT INTO ticket_writes (work_item_id, kind, state, created_at) "+
		"SELECT id, 'state', 'in_progress', ? FROM work_items", formatTime(writeTime)); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// When opening it with every migration
	s, _ = openFS(t, path, migrationFiles)

	// Then the pending write is for build
	if diff := cmp.Diff([]string{"build"}, stationsOfPendingWrites(t, s, factory.JiraTracker)); diff != "" {
		t.Errorf("stations of the pending writes (-want +got):\n%s", diff)
	}
}
