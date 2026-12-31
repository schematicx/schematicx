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

func TestRunSteps_AnswersTheNewestStepsBelowAnIDNewestFirstWithTheTotal(t *testing.T) {
	// Given a run of the messages one to five
	s := openRunStore(t)
	runID := runOfFive(t, s)
	newest, _, err := s.RunSteps(t.Context(), runID, 0, 5)
	if err != nil {
		t.Fatalf("all steps: %v", err)
	}

	// When reading two steps before the fourth
	steps, total, err := s.RunSteps(t.Context(), runID, newest[1].ID, 2)
	if err != nil {
		t.Fatalf("steps: %v", err)
	}

	// Then it answers three and two, newest first, and a total of five
	want := []string{`{"text":"three"}`, `{"text":"two"}`}
	if diff := cmp.Diff(want, stepTexts(steps)); diff != "" || total != 5 {
		t.Errorf("total = %d, steps (-want +got):\n%s", total, diff)
	}
}

func TestRunSteps_AnswersTheNewestStepsWithoutABeforeID(t *testing.T) {
	// Given a run of the messages one to five
	s := openRunStore(t)
	runID := runOfFive(t, s)

	// When reading two steps from the end
	steps, _, err := s.RunSteps(t.Context(), runID, 0, 2)
	if err != nil {
		t.Fatalf("steps: %v", err)
	}

	// Then it answers five and four
	want := []string{`{"text":"five"}`, `{"text":"four"}`}
	if diff := cmp.Diff(want, stepTexts(steps)); diff != "" {
		t.Errorf("steps (-want +got):\n%s", diff)
	}
}

func TestRunStep_AnswersOneStepOfTheRunByID(t *testing.T) {
	// Given a run of the messages one to five
	s := openRunStore(t)
	runID := runOfFive(t, s)
	newest, _, err := s.RunSteps(t.Context(), runID, 0, 5)
	if err != nil {
		t.Fatalf("all steps: %v", err)
	}

	// When reading the step of message four by its id
	step, err := s.RunStep(t.Context(), runID, newest[1].ID)
	if err != nil {
		t.Fatalf("step: %v", err)
	}

	// Then it answers message four
	if step.ID != newest[1].ID || string(step.Entry.Data) != `{"text":"four"}` || step.Entry.Kind != factory.KindMessage {
		t.Errorf("step = %+v, want message four", step)
	}
}

func TestRunStep_RefusesAStepOfAnotherRun(t *testing.T) {
	// Given two runs of G-1, the first of five messages
	s := openRunStore(t)
	first := runOfFive(t, s)
	steps, _, err := s.RunSteps(t.Context(), first, 0, 1)
	if err != nil {
		t.Fatalf("steps: %v", err)
	}
	if _, err := s.EndRun(t.Context(), first, factory.RunFailed, "stopped", admitted); err != nil {
		t.Fatalf("end run: %v", err)
	}
	second, _, err := s.StartRun(t.Context(), "g", 1, admitted, messageEntry(t, "again"))
	if err != nil {
		t.Fatalf("start second run: %v", err)
	}

	// When reading the first run's step as the second's
	_, err = s.RunStep(t.Context(), second, steps[0].ID)

	// Then it answers ErrNotFound
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}
