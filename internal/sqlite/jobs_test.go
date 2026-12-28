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
		ID: jobID, RunID: runID, Request: []byte(`{"RunID":1}`), Holder: "local", LeaseUntil: admitted, LastReport: 1,
		Ended: true,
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

func TestLapsedJobs_ListsTheTakenJobsWhoseLeasePassed(t *testing.T) {
	// Given four jobs of a run: one taken until admitted, one taken until a minute later, one taken until admitted
	// and ended, and one untaken
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for range 4 {
		id, err := s.CreateJob(t.Context(), runID, []byte(`{}`), admitted)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	for _, until := range []time.Time{admitted, admitted.Add(time.Minute), admitted} {
		if _, ok, err := s.TakeJob(t.Context(), "local", []int64{runID}, until); err != nil || !ok {
			t.Fatalf("take = %t, %v", ok, err)
		}
	}
	if err := s.EndJob(t.Context(), ids[2]); err != nil {
		t.Fatal(err)
	}

	// When the lapsed jobs are listed half a second after admitted
	jobs, err := s.LapsedJobs(t.Context(), admitted.Add(500*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}

	// Then only the first is listed
	var got []int64
	for _, j := range jobs {
		got = append(got, j.ID)
	}
	if diff := cmp.Diff(ids[:1], got); diff != "" {
		t.Errorf("lapsed (-want +got):\n%s", diff)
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
