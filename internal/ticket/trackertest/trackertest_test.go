package trackertest_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/ticket/trackertest"
)

func newMemory(*testing.T) trackertest.Harness {
	m := &trackertest.Memory{}
	return trackertest.Harness{Tracker: m, Repo: "acme/widgets", Put: m.Put, Comments: m.Comments, Unsupported: []trackertest.Operation{
		trackertest.PutInProgress, trackertest.SetInProgress, trackertest.CreateSubTask, trackertest.Blockers,
	}}
}

func TestMemory_PassesTheSharedTrackerTests(t *testing.T) {
	trackertest.Run(t, newMemory)
}

func TestMemory_PuttingATicketInProgressAnswersErrUnsupported(t *testing.T) {
	// Given a memory tracker
	m := &trackertest.Memory{}

	// When putting a ticket in progress
	err := m.Put(factory.Ticket{Key: "acme/widgets#1", State: factory.InProgress}, nil)

	// Then it answers an error wrapping ErrUnsupported and holds no ticket
	if !errors.Is(err, ticket.ErrUnsupported) {
		t.Errorf("Put = %v, want an error wrapping ticket.ErrUnsupported", err)
	}
	if _, err := m.Read(context.Background(), "acme/widgets#1"); err == nil {
		t.Error("Read = nil error, want no ticket")
	}
}

func TestMemory_SettingATicketInProgressAnswersErrUnsupportedAndKeepsItsState(t *testing.T) {
	// Given a memory tracker holding acme/widgets#1, to do
	m := &trackertest.Memory{}
	if err := m.Put(factory.Ticket{Key: "acme/widgets#1", State: factory.ToDo}, nil); err != nil {
		t.Fatal(err)
	}

	// When setting #1 in progress
	err := m.SetState(t.Context(), "acme/widgets#1", ticket.StateChange{State: factory.InProgress, To: "build"})

	// Then it answers an error wrapping ErrUnsupported and #1 is still to do
	if !errors.Is(err, ticket.ErrUnsupported) {
		t.Errorf("SetState = %v, want an error wrapping ticket.ErrUnsupported", err)
	}
	if got, err := m.Read(t.Context(), "acme/widgets#1"); err != nil || got.State != factory.ToDo {
		t.Errorf("Read = %+v, %v, want #1 to do", got, err)
	}
}

const brokenEnv = "TRACKERTEST_RUN_BROKEN"

// refusingInProgress is the memory tracker, except that a ticket in progress is refused with an error not wrapping
// ticket.ErrUnsupported.
func refusingInProgress(t *testing.T) trackertest.Harness {
	h := newMemory(t)
	put := h.Put
	h.Put = func(tk factory.Ticket, startedBy map[string]string) error {
		if tk.State == factory.InProgress {
			return fmt.Errorf("put %s: refused", tk.Key)
		}
		return put(tk, startedBy)
	}
	return h
}

func TestRun_FailsATrackerAnsweringAnotherErrorForInProgress(t *testing.T) {
	if os.Getenv(brokenEnv) == "1" {
		trackertest.Run(t, refusingInProgress)
		return
	}
	// Given a tracker that refuses a ticket in progress with an error not wrapping ErrUnsupported
	run := "-test.run=^TestRun_FailsATrackerAnsweringAnotherErrorForInProgress$"
	cmd := exec.CommandContext(t.Context(), os.Args[0], run) //nolint:gosec // runs this test binary again, nothing outside
	cmd.Env = append(os.Environ(), brokenEnv+"=1")

	// When running the shared tests on it, in a test binary of its own
	out, err := cmd.CombinedOutput()

	// Then they fail, in the in-progress case only
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("shared tests = %v, want a failing exit\n%s", err, out)
	}
	failed := failedCases(string(out))
	want := "--- FAIL: TestRun_FailsATrackerAnsweringAnotherErrorForInProgress/" +
		"ATicketInProgressReadsInProgressUnlessTheTrackerCannotShowIt"
	if len(failed) != 1 || failed[0] != want {
		t.Errorf("failed cases = %q, want only %q\n%s", failed, want, out)
	}
}

// losingAddLabel is the memory tracker, except that it answers ticket.ErrUnsupported to AddLabel without its harness
// saying so.
type losingAddLabel struct{ *trackertest.Memory }

func (losingAddLabel) AddLabel(context.Context, string, string) error { return ticket.ErrUnsupported }

func TestRun_FailsATrackerAnsweringErrUnsupportedToAnOperationItsHarnessDoesNotList(t *testing.T) {
	if os.Getenv(brokenEnv) == "1" {
		trackertest.Run(t, func(t *testing.T) trackertest.Harness {
			m := &trackertest.Memory{}
			h := newMemory(t)
			h.Tracker, h.Put, h.Comments = losingAddLabel{m}, m.Put, m.Comments
			return h
		})
		return
	}
	// Given a tracker that cannot add a label, whose harness lists no such lack
	const name = "TestRun_FailsATrackerAnsweringErrUnsupportedToAnOperationItsHarnessDoesNotList"
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+name+"$") //nolint:gosec // runs this test binary again, nothing outside
	cmd.Env = append(os.Environ(), brokenEnv+"=1")

	// When running the shared tests on it, in a test binary of its own
	out, _ := cmd.CombinedOutput()

	// Then only the label case fails
	failed := failedCases(string(out))
	want := "--- FAIL: " + name + "/AddLabelPutsTheLabelOnTheTicketOnceUnlessTheTrackerCannotWrite"
	if len(failed) != 1 || failed[0] != want {
		t.Errorf("failed cases = %q, want only %q\n%s", failed, want, out)
	}
}

func failedCases(out string) []string {
	var failed []string
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		if name, ok := strings.CutPrefix(line, "--- FAIL: "); ok && strings.Contains(name, "/") {
			failed = append(failed, "--- FAIL: "+strings.Fields(name)[0])
		}
	}
	return failed
}
