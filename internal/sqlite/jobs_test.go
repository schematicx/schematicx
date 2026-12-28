package sqlite

import (
	"errors"
	"testing"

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
	if _, ok, err := s.TakeJob(t.Context(), "local", admitted); err != nil || !ok {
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
	want := []factory.Job{{ID: jobID, RunID: runID, Request: []byte(`{"RunID":1}`), Holder: "local", LastReport: 1, Ended: true}}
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

	// Then it answers ErrNotHolder and nothing is stored
	if !errors.Is(err, ErrNotHolder) {
		t.Errorf("err = %v, want ErrNotHolder", err)
	}
	if diff := cmp.Diff([]string{factory.KindIssue}, entryKinds(t, s, runID)); diff != "" {
		t.Errorf("entries (-want +got):\n%s", diff)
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
		j, ok, err := s.TakeJob(t.Context(), "local", admitted)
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
