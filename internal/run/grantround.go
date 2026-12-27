package run

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/workitem"
)

// NotAtLimitError is GrantReviewRound's answer for a work item whose latest main-line run did not fail at a station's
// max_visits: Why says what that run is or how it failed.
type NotAtLimitError struct {
	Why string
}

func (e *NotAtLimitError) Error() string { return e.Why }

// GrantReviewRound gives the work item letter-number one more visit past the max_visits of the station its latest
// main-line run failed at, and retries it so that visit can happen; it answers that station. station, when not empty,
// must be that station. A work item whose latest main-line run did not fail with that station's limit reason answers
// a *NotAtLimitError and gets no grant, and an unknown one an error wrapping the store's not found. history, when not
// nil, is added to the work item's history with the grant, in one change, its Detail naming the station.
func (r *Runner) GrantReviewRound(ctx context.Context, letter string, number int, station string,
	history *factory.HistoryEntry,
) (string, error) {
	ref := workitem.Ref(letter, number)
	w, err := r.Store.WorkItem(ctx, letter, number)
	if err != nil {
		return "", fmt.Errorf("grant review round to %s: %w", ref, err)
	}
	runs, err := r.Store.Runs(ctx, letter, number)
	if err != nil {
		return "", fmt.Errorf("grant review round to %s: %w", ref, err)
	}
	failed, limited, err := r.limitFailure(w.Factory, runs)
	if err != nil {
		return "", err
	}
	if station != "" && station != limited {
		return "", &NotAtLimitError{Why: fmt.Sprintf("its latest run failed at the limit of %s, not of %s",
			limited, station)}
	}
	text, err := r.changedIssueText(ctx, letter, number, ref)
	if err != nil {
		return "", err
	}
	history, err = withDetail(history, struct {
		Station string `json:"station"`
	}{Station: limited})
	if err != nil {
		return "", fmt.Errorf("grant review round to %s: %w", ref, err)
	}
	if err := r.queueGrantedRetry(ctx, w, failed, limited, text, history); err != nil {
		return "", err
	}
	r.Wake()
	return limited, nil
}

// limitFailure finds the latest main-line run of runs and the station of factory whose max_visits failed it, or a
// *NotAtLimitError when that run did not fail at a station's limit.
func (r *Runner) limitFailure(factoryKey string, runs []factory.Run) (int64, string, error) {
	var latest *factory.Run
	for _, run := range slices.Backward(runs) {
		if run.SpawnedBy == nil {
			latest = &run
			break
		}
	}
	if latest == nil {
		return 0, "", &NotAtLimitError{Why: "it has no run yet"}
	}
	if latest.Status != factory.RunFailed {
		return 0, "", &NotAtLimitError{Why: "its latest run is " + string(latest.Status)}
	}
	for _, f := range r.Definition.Current().Factories {
		if f.Key != factoryKey {
			continue
		}
		for _, st := range f.Stations {
			if st.MaxVisits > 0 && limitReason(st.Name) == latest.FailureReason {
				return latest.ID, st.Name, nil
			}
		}
	}
	return 0, "", &NotAtLimitError{Why: fmt.Sprintf("its latest run failed with %q", latest.FailureReason)}
}

func (r *Runner) queueGrantedRetry(ctx context.Context, w factory.WorkItem, failedRunID int64, station string,
	text *factory.IssueText, history *factory.HistoryEntry,
) error {
	ref := w.Ref()
	unlock := r.lockRef(ref)
	defer unlock()
	seq, err := r.Store.QueueGrantedRetry(ctx, w.Letter, w.Number, failedRunID, station, r.now(), text, history)
	if errors.Is(err, factory.ErrStatusDiffers) {
		return &NotAtLimitError{Why: "its latest run changed meanwhile"}
	}
	if err != nil {
		return fmt.Errorf("grant review round to %s: %w", ref, err)
	}
	r.Events.Publish(Event{WorkItem: ref, Seq: seq, Status: factory.RunRunning})
	return nil
}
