package sqlite

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
)

func messageEntry(t *testing.T, text string) factory.Entry {
	t.Helper()
	e, err := factory.NewEntry(factory.KindMessage, factory.MessageData{Text: text}, admitted)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// runOfFive stores G-1 with a run of the messages one to five and answers the run's id.
func runOfFive(t *testing.T, s *Store) int64 {
	t.Helper()
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, messageEntry(t, "one"))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	for _, text := range []string{"two", "three", "four", "five"} {
		if _, err := s.AddRunEntry(t.Context(), runID, messageEntry(t, text)); err != nil {
			t.Fatalf("add %s: %v", text, err)
		}
	}
	return runID
}

func stepTexts(steps []RunStep) []string {
	texts := make([]string, 0, len(steps))
	for _, st := range steps {
		texts = append(texts, string(st.Entry.Data))
	}
	return texts
}

// stepsOfG1 reads the newest limit steps below before of the latest run of G-1's implement 1.
func stepsOfG1(t *testing.T, s *Store, before int64, limit int) RunSteps {
	t.Helper()
	page, err := s.AgentRunSteps(t.Context(), "g", 1, "implement", 1, before, limit)
	if err != nil {
		t.Fatalf("steps below %d: %v", before, err)
	}
	return page
}

func TestAgentRunSteps_AnswersTheNewestStepsBelowAnIDNewestFirstWithTheTotal(t *testing.T) {
	// Given a run of the messages one to five
	s := openRunStore(t)
	runOfFive(t, s)
	newest := stepsOfG1(t, s, 0, 5).Steps

	// When reading two steps before the fourth
	page := stepsOfG1(t, s, newest[1].ID, 2)

	// Then it answers three and two, of five in all
	want := []string{`{"text":"three"}`, `{"text":"two"}`}
	if diff := cmp.Diff(want, stepTexts(page.Steps)); diff != "" || page.Total != 5 {
		t.Errorf("total = %d, steps (-want +got):\n%s", page.Total, diff)
	}
}

func TestAgentRunSteps_AnswersTheNewestStepsWithoutABeforeID(t *testing.T) {
	// Given a run of the messages one to five
	s := openRunStore(t)
	runOfFive(t, s)

	// When reading two steps from the end
	page := stepsOfG1(t, s, 0, 2)

	// Then it answers five and four
	want := []string{`{"text":"five"}`, `{"text":"four"}`}
	if diff := cmp.Diff(want, stepTexts(page.Steps)); diff != "" {
		t.Errorf("steps (-want +got):\n%s", diff)
	}
}

func TestAgentRunStep_AnswersOneStepOfTheRunByID(t *testing.T) {
	// Given a run of the messages one to five
	s := openRunStore(t)
	runOfFive(t, s)
	four := stepsOfG1(t, s, 0, 5).Steps[1].ID

	// When reading the step of message four by its id
	_, step, err := s.AgentRunStep(t.Context(), "g", 1, "implement", 1, four)
	if err != nil {
		t.Fatalf("step: %v", err)
	}

	// Then it answers message four
	if step.ID != four || string(step.Entry.Data) != `{"text":"four"}` || step.Entry.Kind != factory.KindMessage {
		t.Errorf("step = %+v, want message four", step)
	}
}

// retriedRunOfFive stores G-1 with a failed run of five messages and a second run, and answers a step of the first.
func retriedRunOfFive(t *testing.T, s *Store) int64 {
	t.Helper()
	first := runOfFive(t, s)
	earlier := stepsOfG1(t, s, 0, 1).Steps[0].ID
	if _, err := s.EndRun(t.Context(), first, factory.RunFailed, "stopped", admitted); err != nil {
		t.Fatalf("end run: %v", err)
	}
	if _, _, err := s.StartRun(t.Context(), "g", 1, admitted, messageEntry(t, "again")); err != nil {
		t.Fatalf("start second run: %v", err)
	}
	return earlier
}

func TestAgentRunStep_RefusesAStepOfAnotherRun(t *testing.T) {
	// Given two runs of G-1's implement 1, the first of five messages
	s := openRunStore(t)
	earlier := retriedRunOfFive(t, s)

	// When reading the first run's step as the latest's
	_, _, err := s.AgentRunStep(t.Context(), "g", 1, "implement", 1, earlier)

	// Then it answers ErrNoStep
	if !errors.Is(err, ErrNoStep) {
		t.Errorf("err = %v, want ErrNoStep", err)
	}
}

func TestAgentRunSteps_RefusesABeforeOfAnotherRun(t *testing.T) {
	// Given two runs of G-1's implement 1, the first of five messages
	s := openRunStore(t)
	earlier := retriedRunOfFive(t, s)

	// When reading the latest run's steps before a step of the first
	_, err := s.AgentRunSteps(t.Context(), "g", 1, "implement", 1, earlier, 5)

	// Then it answers ErrNoStep
	if !errors.Is(err, ErrNoStep) {
		t.Errorf("err = %v, want ErrNoStep", err)
	}
}

func TestAgentRunSteps_AnswersNotFoundForAnUnknownAgent(t *testing.T) {
	// Given G-1 with a run of implement 1
	s := openRunStore(t)
	runOfFive(t, s)

	// When reading the steps of its implement 2
	_, err := s.AgentRunSteps(t.Context(), "g", 1, "implement", 2, 0, 5)

	// Then it answers ErrNotFound
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}
