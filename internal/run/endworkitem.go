package run

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/workitem"
)

// endedShort is the short of the run that EndWorkItem stores in place of an agent's.
const endedShort = "ended by override"

// LiveRunError is EndWorkItem's answer for a work item with a run that has not ended: the agent at Station numbered
// Number, whose run is Status. Spawned is whether that agent was spawned by another, WaitsOnSpawns whether a
// waiting run waits for the agents it spawned rather than for the person, and Replied whether it has the person's
// reply and waits to be resumed on it.
type LiveRunError struct {
	Station       string
	Number        int
	Status        factory.Status
	Spawned       bool
	WaitsOnSpawns bool
	Replied       bool
}

func (e *LiveRunError) Error() string {
	return fmt.Sprintf("its run of %s %d is %s", e.Station, e.Number, e.Status)
}

// NotEndableError is EndWorkItem's answer when GitHub does not say the work item's PR is merged or its issue closed:
// Why names each check and how it failed, such as "PR #12 is open and issue #40 is open".
type NotEndableError struct {
	Why string
}

func (e *NotEndableError) Error() string { return e.Why }

// EndWorkItem moves the work item letter-number to End as a run done toward End does, with summary as that run's
// summary, and answers the grounds GitHub gave, such as "PR #12 is merged". It is allowed only when GitHub, read now,
// says the work item's PR is merged or its issue is closed; otherwise it answers a *NotEndableError. A work item with
// a queued, running or waiting run, its own or a spawned one, answers a *LiveRunError, and an unknown one an error
// wrapping the store's not found. It publishes the done entry and status, mirrors the move on the issue's labels and
// closes the issue out as a finished run's move to End does. history, when not nil, is added to the work item's history
// with the end, in one change, its Detail holding the grounds.
func (r *Runner) EndWorkItem(ctx context.Context, letter string, number int, summary string,
	history *factory.HistoryEntry,
) (string, error) {
	ref := workitem.Ref(letter, number)
	w, err := r.Store.WorkItem(ctx, letter, number)
	if err != nil {
		return "", fmt.Errorf("end %s: %w", ref, err)
	}
	runs, err := r.Store.Runs(ctx, letter, number)
	if err != nil {
		return "", fmt.Errorf("end %s: %w", ref, err)
	}
	if live := liveRun(runs); live != nil {
		return "", live
	}
	pr := 0
	if len(runs) > 0 {
		if pr, _, err = r.Store.PullRequest(ctx, runs[len(runs)-1].ID); err != nil {
			return "", fmt.Errorf("end %s: %w", ref, err)
		}
	}
	grounds, err := r.endGrounds(ctx, w, pr)
	if err != nil {
		return "", err
	}
	history, err = withDetail(history, struct {
		Grounds string `json:"grounds"`
	}{Grounds: grounds})
	if err != nil {
		return "", fmt.Errorf("end %s: %w", ref, err)
	}
	runID, err := r.storeEnd(ctx, w, summary, history)
	if err != nil {
		return "", err
	}
	// Outside lockRef: GitHub may be slow, and a failed tracker call must not hold up or fail the move.
	r.moveTicket(ctx, w, factory.End)
	r.closeOutOnEnd(ctx, w, runID, factory.End)
	r.measureOnEnd(ctx, w, runID, factory.End)
	return grounds, nil
}

// liveRun is the error naming the latest of runs that is queued, running or waiting, nil when none is.
func liveRun(runs []factory.Run) *LiveRunError {
	for _, run := range slices.Backward(runs) {
		if run.Status == factory.RunQueued || run.Status == factory.RunRunning || run.Status == factory.RunWaiting {
			return &LiveRunError{
				Station: run.Station, Number: run.Number, Status: run.Status, Spawned: run.SpawnedBy != nil,
				WaitsOnSpawns: run.WaitsOnSpawns, Replied: run.Replied,
			}
		}
	}
	return nil
}

// endGrounds answers why w may end, its PR pr (0 for none) merged on GitHub or its ticket done in its tracker now, or
// a *NotEndableError naming each check that failed.
func (r *Runner) endGrounds(ctx context.Context, w factory.WorkItem, pr int) (string, error) {
	prWhy := "it has no PR"
	if pr != 0 {
		var merged bool
		merged, prWhy = r.prCheck(ctx, w.Repo, pr)
		if merged {
			return prWhy, nil
		}
	}
	if w.Ticket == nil {
		return "", &NotEndableError{Why: prWhy + " and it has no issue"}
	}
	closed, issueWhy := r.issueCheck(ctx, *w.Ticket)
	if closed {
		return issueWhy, nil
	}
	return "", &NotEndableError{Why: prWhy + " and " + issueWhy}
}

// prCheck reports whether PR number of repo is merged, with what GitHub said of it.
func (r *Runner) prCheck(ctx context.Context, repo string, number int) (bool, string) {
	if r.Pulls == nil {
		return false, fmt.Sprintf("PR #%d cannot be read: no GitHub client", number)
	}
	pr, err := r.Pulls.PullRequest(ctx, repo, number)
	switch {
	case err != nil:
		return false, fmt.Sprintf("PR #%d cannot be read from GitHub (%v)", number, err)
	case pr.Merged:
		return true, fmt.Sprintf("PR #%d is merged", number)
	case pr.State == "closed":
		return false, fmt.Sprintf("PR #%d is closed without being merged", number)
	default:
		return false, fmt.Sprintf("PR #%d is open", number)
	}
}

// issueCheck reports whether tk is done as its tracker has it now, with what the tracker said of it. A GitHub issue
// is named by its number and done when closed.
func (r *Runner) issueCheck(ctx context.Context, tk factory.Ticket) (bool, string) {
	name, from, client, states := "ticket "+tk.Key, "its tracker", "tracker", ticketStateWords
	if n := github.IssueNumber(&tk); n != 0 {
		name, from, client, states = fmt.Sprintf("issue #%d", n), "GitHub", "GitHub", issueStateWords
	}
	if r.Tickets == nil {
		return false, fmt.Sprintf("%s cannot be read: no %s client", name, client)
	}
	now, err := r.Tickets.Read(ctx, tk.Key)
	if err != nil {
		return false, fmt.Sprintf("%s cannot be read from %s (%v)", name, from, err)
	}
	word, ok := states[now.State]
	if !ok {
		word = string(now.State)
	}
	return now.State == factory.Done, name + " is " + word
}

var (
	issueStateWords  = map[factory.State]string{factory.ToDo: "open", factory.InProgress: "open", factory.Done: "closed"}
	ticketStateWords = map[factory.State]string{factory.ToDo: "to do", factory.InProgress: "in progress", factory.Done: "done"}
)

// storeEnd stores w ended with a done run holding summary and publishes its done entry and status. A run that became
// live since the check answers a *LiveRunError.
func (r *Runner) storeEnd(ctx context.Context, w factory.WorkItem, summary string, history *factory.HistoryEntry,
) (int64, error) {
	ref := w.Ref()
	at := r.now()
	finish := factory.Finish{Summary: summary, Short: endedShort, Next: factory.End}
	entry, err := NewEntry(factory.KindDone, factory.EndData{At: formatTime(at), Text: summary, Next: factory.End}, at)
	if err != nil {
		return 0, fmt.Errorf("end %s: %w", ref, err)
	}
	unlock := r.lockRef(ref)
	defer unlock()
	runID, entrySeq, endSeq, err := r.Store.EndWorkItem(ctx, w.Letter, w.Number, entry, finish, at, history)
	if errors.Is(err, factory.ErrStatusDiffers) {
		runs, runsErr := r.Store.Runs(ctx, w.Letter, w.Number)
		if live := liveRun(runs); runsErr == nil && live != nil {
			return 0, live
		}
	}
	if err != nil {
		return 0, fmt.Errorf("end %s: %w", ref, err)
	}
	entry.Seq = entrySeq
	r.Events.Publish(Event{WorkItem: ref, Seq: entrySeq, Entry: &entry})
	r.publishMove(ref, endSeq, nil)
	return runID, nil
}
