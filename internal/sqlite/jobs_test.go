package sqlite

import (
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
)

// takenJob is a job of a running run of G-1, taken by "local", and the run's id.
func takenJob(t *testing.T) (s *Store, runID, jobID int64) {
	t.Helper()
	s = openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	jobID, err = s.CreateJob(t.Context(), runID, []byte(`{"RunID":1}`), admitted)
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	if _, ok, err := s.TakeJob(t.Context(), "local", []int64{runID}, admitted); err != nil || !ok {
		t.Fatalf("take job = %v, %v; want it taken", ok, err)
	}
	return s, runID, jobID
}

func entryKinds(t *testing.T, s *Store, runID int64) []string {
	t.Helper()
	entries, err := s.RunEntries(t.Context(), runID)
	if err != nil {
		t.Fatalf("read entries: %v", err)
	}
	kinds := make([]string, 0, len(entries))
	for _, e := range entries {
		kinds = append(kinds, e.Kind)
	}
	return kinds
}

func TestStoreJobReport_StoresAReportSentTwiceOnceAndConfirmsTheSecond(t *testing.T) {
	// Given a taken job of a run holding its issue entry
	s, runID, jobID := takenJob(t)
	report := []factory.Entry{newEntry(t, factory.KindMessage), newEntry(t, factory.KindReport)}

	// When report 1 is sent twice
	first, err := s.StoreJobReport(t.Context(), jobID, "local", 1, report, "", false)
	if err != nil {
		t.Fatalf("first report 1: %v", err)
	}
	second, err := s.StoreJobReport(t.Context(), jobID, "local", 1, report, "", false)
	if err != nil {
		t.Fatalf("second report 1: %v", err)
	}

	// Then the first is stored, the second confirmed, and the run holds the report's entries once
	if !first.Stored || len(first.Seqs) != 2 {
		t.Errorf("first = %+v, want stored with two seqs", first)
	}
	if second.Stored || second.Refused() {
		t.Errorf("second = %+v, want confirmed", second)
	}
	want := []string{factory.KindIssue, factory.KindMessage, factory.KindReport}
	if diff := cmp.Diff(want, entryKinds(t, s, runID)); diff != "" {
		t.Errorf("entries (-want +got):\n%s", diff)
	}
}

func TestStoreJobReport_RefusesAGapWithTheExpectedNumberAndStoresNothing(t *testing.T) {
	// Given a taken job whose last report stored is 1
	s, runID, jobID := takenJob(t)
	if _, err := s.StoreJobReport(t.Context(), jobID, "local", 1, []factory.Entry{newEntry(t, factory.KindMessage)}, "",
		false); err != nil {
		t.Fatalf("report 1: %v", err)
	}

	// When report 3 is sent, naming a session and being the last
	got, err := s.StoreJobReport(t.Context(), jobID, "local", 3, []factory.Entry{newEntry(t, factory.KindReport)},
		"sess-1", true)
	if err != nil {
		t.Fatalf("report 3: %v", err)
	}

	// Then it is refused with 2, and neither its entry, its session nor its end is stored
	if diff := cmp.Diff(factory.JobReceipt{Expected: 2}, got); diff != "" {
		t.Errorf("receipt (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{factory.KindIssue, factory.KindMessage}, entryKinds(t, s, runID)); diff != "" {
		t.Errorf("entries (-want +got):\n%s", diff)
	}
	j, err := s.Job(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	if j.LastReport != 1 || j.Ended {
		t.Errorf("job = %+v, want last report 1, not ended", j)
	}
	if session := runSession(t, s, runID); session != "" {
		t.Errorf("session = %q, want none", session)
	}
}

func TestStoreJobReport_EndsTheJobAndStoresTheSessionOnTheLastReport(t *testing.T) {
	// Given a taken job
	s, runID, jobID := takenJob(t)

	// When report 1 names session sess-1 and is the last
	if _, err := s.StoreJobReport(t.Context(), jobID, "local", 1, nil, "sess-1", true); err != nil {
		t.Fatalf("report 1: %v", err)
	}

	// Then the job is ended after report 1 and the run has session sess-1
	jobs, err := s.JobsOfRun(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	want := []factory.Job{{
		ID: jobID, RunID: runID, Kind: factory.JobTurn, Request: []byte(`{"RunID":1}`), Holder: "local",
		LeaseUntil: admitted, LastReport: 1, Ended: true,
	}}
	if diff := cmp.Diff(want, jobs); diff != "" {
		t.Errorf("jobs (-want +got):\n%s", diff)
	}
	if session := runSession(t, s, runID); session != "sess-1" {
		t.Errorf("session = %q, want sess-1", session)
	}
}

func TestStoreJobReport_RefusesAReportFromAnotherHolder(t *testing.T) {
	// Given a job taken by "local"
	s, runID, jobID := takenJob(t)

	// When "other" sends report 1
	_, err := s.StoreJobReport(t.Context(), jobID, "other", 1, []factory.Entry{newEntry(t, factory.KindMessage)}, "",
		false)

	// Then it is refused and nothing is stored
	if !errors.Is(err, factory.ErrJobRefused) {
		t.Errorf("err = %v, want ErrJobRefused", err)
	}
	if diff := cmp.Diff([]string{factory.KindIssue}, entryKinds(t, s, runID)); diff != "" {
		t.Errorf("entries (-want +got):\n%s", diff)
	}
}

func TestStoreJobReport_RefusesAReportOnAnEndedJobAndStoresNothing(t *testing.T) {
	// Given a taken job that was ended before any report
	s, runID, jobID := takenJob(t)
	if err := s.EndJob(t.Context(), jobID); err != nil {
		t.Fatal(err)
	}

	// When its holder sends report 1
	_, err := s.StoreJobReport(t.Context(), jobID, "local", 1, []factory.Entry{newEntry(t, factory.KindMessage)}, "",
		true)

	// Then it is refused, nothing is stored and the job's last report is still 0
	if !errors.Is(err, factory.ErrJobRefused) {
		t.Errorf("err = %v, want ErrJobRefused", err)
	}
	if diff := cmp.Diff([]string{factory.KindIssue}, entryKinds(t, s, runID)); diff != "" {
		t.Errorf("entries (-want +got):\n%s", diff)
	}
	if j, err := s.Job(t.Context(), jobID); err != nil || j.LastReport != 0 {
		t.Errorf("job = %+v, %v; want last report 0", j, err)
	}
}

func TestExtendJobLease_MovesTheLeaseOfTheHolder(t *testing.T) {
	// Given a job taken by "local" until admitted
	s, _, jobID := takenJob(t)
	later := admitted.Add(1500 * time.Millisecond)

	// When "local" extends it to 1.5 s later
	ok, err := s.ExtendJobLease(t.Context(), jobID, "local", later)
	if err != nil {
		t.Fatal(err)
	}

	// Then it is extended and the job's lease ends then
	j, err := s.Job(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	if !ok || !j.LeaseUntil.Equal(later) {
		t.Errorf("extended = %t, lease until %v; want extended until %v", ok, j.LeaseUntil, later)
	}
}

func TestExtendJobLease_RefusesAnotherHolderOrAnEndedJobAndLeavesTheJobAsItWas(t *testing.T) {
	for _, tc := range []struct {
		name   string
		holder string
		ended  bool
	}{
		{name: "another holder", holder: "other"},
		{name: "ended job", holder: "local", ended: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a job taken by "local" until admitted, ended or not
			s, _, jobID := takenJob(t)
			if tc.ended {
				if err := s.EndJob(t.Context(), jobID); err != nil {
					t.Fatal(err)
				}
			}
			before, err := s.Job(t.Context(), jobID)
			if err != nil {
				t.Fatal(err)
			}

			// When the holder of the case extends it by a minute
			ok, err := s.ExtendJobLease(t.Context(), jobID, tc.holder, admitted.Add(time.Minute))
			if err != nil {
				t.Fatal(err)
			}

			// Then it is refused and the job is unchanged
			after, err := s.Job(t.Context(), jobID)
			if err != nil {
				t.Fatal(err)
			}
			if ok {
				t.Error("extended, want refused")
			}
			if diff := cmp.Diff(before, after); diff != "" {
				t.Errorf("job (-before +after):\n%s", diff)
			}
		})
	}
}

func TestTakeJob_TakesTheOldestUntakenJobOnce(t *testing.T) {
	// Given two jobs of a run, the second created after the first
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for range 2 {
		id, err := s.CreateJob(t.Context(), runID, []byte(`{}`), admitted)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}

	// When jobs are taken three times
	var taken []int64
	for range 3 {
		j, ok, err := s.TakeJob(t.Context(), "local", []int64{runID}, admitted)
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			taken = append(taken, j.ID)
		}
	}

	// Then the first and then the second are taken, and the third take finds none
	if diff := cmp.Diff(ids, taken); diff != "" {
		t.Errorf("taken (-want +got):\n%s", diff)
	}
}

func runSession(t *testing.T, s *Store, runID int64) string {
	t.Helper()
	var session string
	if err := s.reader.QueryRowContext(t.Context(), "SELECT session_id FROM runs WHERE id = ?", runID).Scan(&session); err != nil {
		t.Fatal(err)
	}
	return session
}

func TestTakeJob_TakesOnlyAJobOfTheRunsNamed(t *testing.T) {
	// Given G-1 and G-2 running, and a job of G-1's run created before one of G-2's
	s := openRunStore(t)
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 8, admitted)); err != nil {
		t.Fatal(err)
	}
	var runs, jobs []int64
	for number := 1; number <= 2; number++ {
		runID, _, err := s.StartRun(t.Context(), "g", number, admitted, newEntry(t, factory.KindIssue))
		if err != nil {
			t.Fatal(err)
		}
		id, err := s.CreateJob(t.Context(), runID, []byte(`{}`), admitted)
		if err != nil {
			t.Fatal(err)
		}
		runs, jobs = append(runs, runID), append(jobs, id)
	}

	// When a job of G-2's run is taken twice
	var taken []int64
	for range 2 {
		j, ok, err := s.TakeJob(t.Context(), "remote", runs[1:], admitted)
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			taken = append(taken, j.ID)
		}
	}

	// Then only G-2's job is taken, and G-1's stays untaken
	if diff := cmp.Diff(jobs[1:], taken); diff != "" {
		t.Errorf("taken (-want +got):\n%s", diff)
	}
	if j, err := s.Job(t.Context(), jobs[0]); err != nil || j.Holder != "" {
		t.Errorf("G-1's job held by %q, %v; want untaken", j.Holder, err)
	}
}

// actionDeadline is the deadline of the action jobs the tests create, a minute after admitted.
var actionDeadline = admitted.Add(time.Minute)

// runningRun is the id of a running run of G-1.
func runningRun(t *testing.T, s *Store) int64 {
	t.Helper()
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	return runID
}

// takenAction is an action job of a running run of G-1, taken by "local".
func takenAction(t *testing.T) (s *Store, jobID int64) {
	t.Helper()
	s = openRunStore(t)
	runID := runningRun(t, s)
	jobID, err := s.CreateActionJob(t.Context(), runID, "G-1", []byte(`{"Kind":"head"}`), actionDeadline, admitted)
	if err != nil {
		t.Fatalf("create action: %v", err)
	}
	if _, ok, err := s.TakeActionJob(t.Context(), "local", []string{"G-1"}); err != nil || !ok {
		t.Fatalf("take action = %v, %v; want it taken", ok, err)
	}
	return s, jobID
}

func TestCreateActionJob_StoresAnUntakenActionOfTheWorkItem(t *testing.T) {
	// Given a running run of G-1
	s := openRunStore(t)
	runID := runningRun(t, s)

	// When an action of G-1 is created
	jobID, err := s.CreateActionJob(t.Context(), runID, "G-1", []byte(`{"Kind":"head"}`), actionDeadline, admitted)
	if err != nil {
		t.Fatal(err)
	}

	// Then the job is an untaken, unanswered action of G-1 with its deadline
	got, err := s.Job(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	want := factory.Job{
		ID: jobID, RunID: runID, Kind: factory.JobAction, WorkItem: "G-1", Request: []byte(`{"Kind":"head"}`),
		Deadline: actionDeadline,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("job (-want +got):\n%s", diff)
	}
}

func TestTakeActionJob_TakesTheOldestActionOfTheWorkItemsNamedOnce(t *testing.T) {
	// Given G-1 and G-2 running, an action of G-1 created before two of G-2's, and a turn of G-2
	s := openRunStore(t)
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 8, admitted)); err != nil {
		t.Fatal(err)
	}
	var runs []int64
	for number := 1; number <= 2; number++ {
		runID, _, err := s.StartRun(t.Context(), "g", number, admitted, newEntry(t, factory.KindIssue))
		if err != nil {
			t.Fatal(err)
		}
		runs = append(runs, runID)
	}
	if _, err := s.CreateActionJob(t.Context(), runs[0], "G-1", []byte(`{}`), actionDeadline, admitted); err != nil {
		t.Fatal(err)
	}
	var g2 []int64
	for range 2 {
		id, err := s.CreateActionJob(t.Context(), runs[1], "G-2", []byte(`{}`), actionDeadline, admitted)
		if err != nil {
			t.Fatal(err)
		}
		g2 = append(g2, id)
	}
	if _, err := s.CreateJob(t.Context(), runs[1], []byte(`{}`), admitted); err != nil {
		t.Fatal(err)
	}

	// When actions of G-2 are taken three times
	var taken []int64
	for range 3 {
		j, ok, err := s.TakeActionJob(t.Context(), "remote", []string{"G-2"})
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			taken = append(taken, j.ID)
		}
	}

	// Then G-2's two actions are taken in order, and neither G-1's action nor the turn
	if diff := cmp.Diff(g2, taken); diff != "" {
		t.Errorf("taken (-want +got):\n%s", diff)
	}
}

func TestTakeJob_TakesNoAction(t *testing.T) {
	// Given a running run with an action only
	s := openRunStore(t)
	runID := runningRun(t, s)
	if _, err := s.CreateActionJob(t.Context(), runID, "G-1", []byte(`{}`), actionDeadline, admitted); err != nil {
		t.Fatal(err)
	}

	// When a turn of the run is taken
	_, ok, err := s.TakeJob(t.Context(), "local", []int64{runID}, admitted)

	// Then there is none
	if err != nil || ok {
		t.Errorf("take turn = %v, %v; want none", ok, err)
	}
}

func TestAnswerActionJob_StoresTheAnswerAndEndsTheAction(t *testing.T) {
	// Given an action taken by "local"
	s, jobID := takenAction(t)

	// When "local" answers it before its deadline
	err := s.AnswerActionJob(t.Context(), jobID, "local", []byte(`{"Text":"abc123"}`), admitted)
	if err != nil {
		t.Fatal(err)
	}

	// Then the action holds the answer and has ended
	j, err := s.Job(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	if string(j.Answer) != `{"Text":"abc123"}` || !j.Ended {
		t.Errorf("job = %+v, want answered and ended", j)
	}
}

func TestAnswerActionJob_RefusesAndStoresNothing(t *testing.T) {
	tests := []struct {
		name   string
		holder string
		at     time.Time
		ended  bool
	}{
		{name: "another holder", holder: "other", at: admitted},
		{name: "an ended action", holder: "local", at: admitted, ended: true},
		{name: "a passed deadline", holder: "local", at: actionDeadline},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given an action taken by "local", ended when the case says so
			s, jobID := takenAction(t)
			if tt.ended {
				if err := s.EndJob(t.Context(), jobID); err != nil {
					t.Fatal(err)
				}
			}

			// When the case's holder answers it at the case's time
			err := s.AnswerActionJob(t.Context(), jobID, tt.holder, []byte(`{"Text":"abc123"}`), tt.at)

			// Then the answer is refused and the action holds none
			if !errors.Is(err, factory.ErrJobRefused) {
				t.Errorf("answer = %v, want %v", err, factory.ErrJobRefused)
			}
			j, err := s.Job(t.Context(), jobID)
			if err != nil {
				t.Fatal(err)
			}
			if j.Answer != nil || j.Ended != tt.ended {
				t.Errorf("job = %+v, want no answer, ended %v", j, tt.ended)
			}
		})
	}
}

func TestEndUnresumableJobs_EndsAnUnansweredAction(t *testing.T) {
	// Given an action taken by "local" and not answered
	s, jobID := takenAction(t)

	// When every job a restart cannot resume is ended
	if err := s.EndUnresumableJobs(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then the action has ended and its answer is refused
	j, err := s.Job(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	if !j.Ended {
		t.Errorf("job = %+v, want ended", j)
	}
	err = s.AnswerActionJob(t.Context(), jobID, "local", []byte(`{}`), admitted)
	if !errors.Is(err, factory.ErrJobRefused) {
		t.Errorf("answer = %v, want %v", err, factory.ErrJobRefused)
	}
}

func TestRunEnded_TellsARunningRunFromAnEndedOne(t *testing.T) {
	// Given a running run of G-1
	s := openRunStore(t)
	runID := runningRun(t, s)

	// When it is read before and after it ends
	before, err := s.RunEnded(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EndRun(t.Context(), runID, factory.RunDone, "", admitted); err != nil {
		t.Fatal(err)
	}
	after, err := s.RunEnded(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}

	// Then it has not ended before and has after
	if before || !after {
		t.Errorf("ended before = %v, after = %v; want false, true", before, after)
	}
}

func TestEndUnresumableJobs_KeepsOnlyTheTakenTurnJobOfARunningRun(t *testing.T) {
	// Given a running run with a turn job taken by "remote-1" and reported on once, and an untaken turn job
	s := openRunStore(t)
	runID := runningRun(t, s)
	taken, err := s.CreateJob(t.Context(), runID, []byte(`{"Prompt":"go"}`), admitted)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.TakeJob(t.Context(), "remote-1", []int64{runID}, admitted.Add(time.Minute)); err != nil || !ok {
		t.Fatalf("take = %t, %v", ok, err)
	}
	if _, err := s.StoreJobReport(t.Context(), taken, "remote-1", 1, nil, "", false); err != nil {
		t.Fatal(err)
	}
	untaken, err := s.CreateJob(t.Context(), runID, []byte(`{}`), admitted)
	if err != nil {
		t.Fatal(err)
	}

	// When the jobs a restart cannot resume are ended
	if err := s.EndUnresumableJobs(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then the untaken job has ended, and the taken one is the one resumable job, with its holder, report and request
	if j, err := s.Job(t.Context(), untaken); err != nil || !j.Ended {
		t.Errorf("untaken job = %+v, %v; want ended", j, err)
	}
	jobs, err := s.ResumableJobs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []factory.ResumableJob{{
		ID: taken, RunID: runID, Holder: "remote-1", LastReport: 1, Request: []byte(`{"Prompt":"go"}`),
	}}
	if diff := cmp.Diff(want, jobs); diff != "" {
		t.Errorf("resumable jobs (-want +got):\n%s", diff)
	}
}

func TestEndUnresumableJobs_EndsTheTakenTurnJobOfARunNoLongerRunning(t *testing.T) {
	// Given a run with a turn job taken by "remote-1", which then failed
	s := openRunStore(t)
	runID := runningRun(t, s)
	jobID, err := s.CreateJob(t.Context(), runID, []byte(`{}`), admitted)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.TakeJob(t.Context(), "remote-1", []int64{runID}, admitted.Add(time.Minute)); err != nil || !ok {
		t.Fatalf("take = %t, %v", ok, err)
	}
	failed, err := factory.NewEntry(factory.KindFailed, factory.EndData{Text: "gone"}, admitted)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.EndRunWithEntry(t.Context(), runID, failed, factory.RunFailed, "gone", factory.Finish{},
		admitted); err != nil {
		t.Fatal(err)
	}

	// When the jobs a restart cannot resume are ended
	if err := s.EndUnresumableJobs(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then the job has ended
	if j, err := s.Job(t.Context(), jobID); err != nil || !j.Ended {
		t.Errorf("job = %+v, %v; want ended", j, err)
	}
}

func TestEndUnresumableJobs_KeepsTheTakenTurnJobOfAWaitingRun(t *testing.T) {
	// Given a run with a turn job taken by "remote-1", which its agent's question then parked
	s := openRunStore(t)
	runID := runningRun(t, s)
	jobID, err := s.CreateJob(t.Context(), runID, []byte(`{}`), admitted)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.TakeJob(t.Context(), "remote-1", []int64{runID}, admitted.Add(time.Minute)); err != nil || !ok {
		t.Fatalf("take = %t, %v", ok, err)
	}
	if _, _, err := s.ParkRun(t.Context(), runID, questionEntry(t, "Which colour?"), "Which colour?"); err != nil {
		t.Fatalf("park run: %v", err)
	}

	// When the jobs a restart cannot resume are ended
	if err := s.EndUnresumableJobs(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then the parking turn's job is the one resumable job, and the run is listed as waiting
	jobs, err := s.ResumableJobs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0].ID != jobID {
		t.Errorf("resumable jobs = %+v, want job %d", jobs, jobID)
	}
	waiting, err := s.ListWaitingRuns(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(waiting) != 1 || waiting[0].ID != runID {
		t.Errorf("waiting runs = %+v, want run %d", waiting, runID)
	}
}
