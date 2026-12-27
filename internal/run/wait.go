package run

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/github"
)

// CheckWaits looks once at every work item held at its station and settles each whose wait is over: it stores and
// publishes the event entry, then moves the work item to the exit its agent chose, with its issue's station label. A
// person's reply at an agent's own station instead queues that agent again, resuming its claude session with the reply.
// The reviewer a repo's review_request names is then asked again on the PRs still held for approval.
// A wait that is not over, a PR closed without merging, or a GitHub call that fails leaves the work item waiting for
// the next pass, logged. The PRs of work items without a wait are read too, for their reviewers. Waits live only in the store, so a restarted server picks them up on its first pass. The PRs
// of the work items it moved to End are measured in the background; WaitMeasures joins them. Its error is only a
// failing store. While the runner is paused it does nothing, so a wait that is over stays held until resume; a pause
// that comes during the GitHub reads holds it too, as each settling goes through Admit, and no review request is
// posted after it. A review request that came due during the pause is posted by the first pass after resume.
func (r *Runner) CheckWaits(ctx context.Context) error {
	if _, paused := r.Paused(); paused {
		return nil
	}
	waits, err := r.Store.ListGitHubWaits(ctx)
	if err != nil {
		return fmt.Errorf("check waits: %w", err)
	}
	var held []Wait
	for _, w := range waits {
		if err := ctx.Err(); err != nil {
			return err
		}
		event, threads, over := r.waitOver(ctx, w)
		if !over || !r.waitStationExitAllows(ctx, w) {
			held = append(held, w)
			continue
		}
		moved := true
		if event.Event == EventReplied && !r.atWaitStation(w) {
			_, err = r.Admit(func() error { return r.resumeHeld(ctx, w, event, threads) })
		} else {
			moved, err = r.settle(ctx, w, event)
		}
		if err != nil {
			return fmt.Errorf("check waits: %w", err)
		}
		if !moved {
			held = append(held, w)
		}
	}
	r.askReviewersAgain(ctx, held)
	return r.refreshPullRequests(ctx)
}

// waitStationExitAllows reports whether the conditions on the exit of w's wait station hold, as no agent there calls
// finish to have them judged. Unmet, only waited for or unread, the work item keeps waiting for the next pass, logged.
// Any other wait is judged by its agent's finish.
func (r *Runner) waitStationExitAllows(ctx context.Context, w Wait) bool {
	_, st, found := r.findStation(w.Item.Factory, w.Item.Station)
	if !found || !st.IsWaitStation() || st.Next.ExitRequires("") == nil {
		return true
	}
	requires := st.Next.ExitRequires("")
	s := ToolSet{run: StationRun{
		RunningRun: RunningRun{ID: w.RunID, Letter: w.Item.Letter, Number: w.Item.Number, Repo: w.Item.Repo},
		Factory:    w.Item.Factory, Station: w.Item.Station, RunStation: w.Item.Station, Issue: github.IssueNumber(w.Item.Ticket),
	}, station: st, runner: r}
	log := r.Logger.With("work_item", w.Item.Ref(), "waits_for", w.WaitFor, "pr", w.PR)
	pr, err := s.workItemPR(ctx, requires)
	var unmet []string
	var hold exitHold
	if err == nil {
		unmet, hold, err = s.requiresOn(ctx, requires, pr)
	}
	switch {
	case err != nil:
		log.Error("judge the conditions of a wait station's exit; the work item keeps waiting", "err", err)
		return false
	case len(unmet) > 0:
		log.Info("the conditions of the wait station's exit are not met; the work item keeps waiting",
			"unmet", strings.Join(unmet, "; "))
		return false
	case hold.waitFor != "":
		log.Info("the conditions of the wait station's exit wait for GitHub; the work item keeps waiting",
			"why", hold.why)
		return false
	}
	return true
}

func (r *Runner) atWaitStation(w Wait) bool {
	_, st, found := r.findStation(w.Item.Factory, w.Item.Station)
	return found && st.IsWaitStation()
}

// waitOver reports whether what w waits for has happened, with the event entry's data saying what did and, for a
// reply, the threads needing one. A merged PR ends a pr_merged or person_approval wait, as merging by hand is the
// strongest approval, but not a person_reply wait: only a reply ends that. A pr_settled wait ends once GitHub has
// finished with the PR's head, whether its checks passed or failed, or once the PR is closed: merge, run again,
// decides. Requested changes on the head, or a trusted reviewer's thread to answer, end only a wait whose exit is its
// own agent station, as merge_pr's hold is: moving a forward exit on them would skip the approval. A conflict with the
// base ends such a hold too, and comes first, as merge_pr then refuses and its agent picks the exit. A github_approvals
// wait ends as approvalsOver says: on a conflict first, by the same rule, then on its approvals.
func (r *Runner) waitOver(ctx context.Context, w Wait) (EventData, []github.ReviewThread, bool) {
	log := r.Logger.With("work_item", w.Item.Ref(), "waits_for", w.WaitFor, "pr", w.PR)
	if w.WaitFor != WaitPRMerged && w.WaitFor != WaitPersonApproval && w.WaitFor != WaitPersonReply &&
		w.WaitFor != WaitPRSettled && w.WaitFor != WaitGitHubApprovals {
		log.Error("cannot check the wait: unknown waits_for value")
		return EventData{}, nil, false
	}
	if w.PR == 0 {
		log.Warn("the work item has no PR; it keeps waiting")
		return EventData{}, nil, false
	}
	if r.Pulls == nil {
		log.Error("cannot check the wait: no GitHub client is set up")
		return EventData{}, nil, false
	}
	pr, err := r.Pulls.PullRequest(ctx, w.Item.Repo, w.PR)
	if err != nil {
		log.Error("read PR of a waiting work item", "err", err)
		return EventData{}, nil, false
	}
	r.recordPullRequest(ctx, w.RunID, w.Item.Repo, w.Item.Ref(), pr, log)
	if pr.Merged && w.WaitFor != WaitPersonReply {
		return r.event(EventMerged, w), nil, true
	}
	if pr.State == "closed" && !pr.Merged && w.WaitFor == WaitPRSettled {
		return r.event(EventClosed, w), nil, true
	}
	if pr.State == "closed" && !pr.Merged {
		log.Warn("PR closed without merging; the work item keeps waiting")
		return EventData{}, nil, false
	}
	switch w.WaitFor {
	case WaitPersonApproval:
		event, over := r.approvalVerdict(ctx, w, pr, log)
		return event, nil, over
	case WaitPersonReply:
		threads := r.repliedThreads(ctx, w, log)
		return r.event(EventReplied, w), threads, len(threads) > 0
	case WaitPRSettled:
		event, over := r.settled(ctx, w, pr, log)
		return event, nil, over
	case WaitGitHubApprovals:
		event, over := r.approvalsOver(ctx, w, pr, log)
		return event, nil, over
	}
	return EventData{}, nil, false
}

func (r *Runner) event(kind string, w Wait) EventData {
	return EventData{Event: kind, PR: w.PR, At: formatTime(r.now())}
}

func (r *Runner) approvalVerdict(ctx context.Context, w Wait, pr github.PullRequest, log *slog.Logger) (EventData, bool) {
	backToOwnStation := w.Next == w.Item.Station && !r.atWaitStation(w)
	// GitHub will not merge a conflicting PR, so no approval, review or login can help the hold.
	if backToOwnStation && hasConflicts(pr) {
		return r.event(EventConflict, w), true
	}
	// One read of the token's login serves the verdict and the thread check, so both tell the factory's own the same way.
	trust, known := r.resolvedTrust(ctx, log)
	if !known {
		return EventData{}, false
	}
	reviews, err := r.Pulls.Reviews(ctx, w.Item.Repo, w.PR)
	if err != nil {
		log.Error("read reviews of a waiting work item's PR", "err", err)
		return EventData{}, false
	}
	verdict := verdictOf(reviews, pr.HeadSHA, nil, r.personApproves(trust), trust.TokenLogin())
	// Changes requested on an older commit settle nothing, so the hold waits for that reviewer's new review of the head.
	if verdict == changesRequestedAtHead && backToOwnStation {
		return r.event(EventChangesRequested, w), true
	}
	if backToOwnStation && r.requiresAnsweredThreads(w) {
		open, err := r.threadsOpen(ctx, w, trust)
		if err != nil {
			log.Error("check review threads of a waiting work item's PR", "err", err)
			return EventData{}, false
		}
		if open {
			return r.event(EventThreadsOpen, w), true
		}
	}
	if verdict == approvedAtHead {
		return r.event(EventApproved, w), true
	}
	return EventData{}, false
}

// requiresAnsweredThreads reports whether the merge exit of w's station requires answered threads, so an open thread
// is the factory's to answer rather than something the hold waits out.
func (r *Runner) requiresAnsweredThreads(w Wait) bool {
	_, st, found := r.findStation(w.Item.Factory, w.Item.Station)
	if !found {
		return false
	}
	outcome, err := st.MergeExit()
	if err != nil {
		return false
	}
	requires := st.Next.ExitRequires(outcome)
	return requires != nil && requires.ThreadsAnswered
}

// resolvedTrust is r's trust with the token's login read once now, a failed read read again; nil without a trust.
// known is false, logged, while the login stays unknown: the factory's own reviews and answers cannot then be told
// apart from a reviewer's, so a hold decides nothing.
func (r *Runner) resolvedTrust(ctx context.Context, log *slog.Logger) (trust *github.Trust, known bool) {
	if r.Trust == nil {
		return nil, true
	}
	trust = r.Trust.Resolved(ctx)
	if trust.TokenLogin() == "" {
		log.Error("check a waiting work item's PR: the token's login could not be read")
		return trust, false
	}
	return trust, true
}

// threadsOpen reports whether w's PR has a thread a trusted reviewer left for the factory to answer, as trust, resolved
// by the caller, tells logins apart. A reviewer such as CodeRabbit withholds its approval until those are resolved.
func (r *Runner) threadsOpen(ctx context.Context, w Wait, trust *github.Trust) (bool, error) {
	threads, err := r.Pulls.ReviewThreads(ctx, w.Item.Repo, w.PR)
	if err != nil {
		return false, fmt.Errorf("read review threads of PR #%d: %w", w.PR, err)
	}
	if trust == nil {
		return false, nil
	}
	return len(threadsNeedingReply(threads, trust.Trusted, trust.TokenLogin(), trust.IsOwnComment)) > 0, nil
}

// settled reports whether GitHub has finished with w's PR as read in pr, with the settled event. A hold for its
// mergeability is over once GitHub has worked that out, or, marked unreported, once mergeStateWaitLimit has passed since
// the hold began. A hold after a branch update, or after a push that raced one, is over as newHeadSettled says. Any other is over once no check on the
// PR's head still runs. A failed read is not settled.
func (r *Runner) settled(ctx context.Context, w Wait, pr github.PullRequest, log *slog.Logger) (EventData, bool) {
	event := r.event(EventSettled, w)
	runs, err := r.Store.Runs(ctx, w.Item.Letter, w.Item.Number)
	if err != nil {
		log.Error("read runs of a waiting work item", "err", err)
		return EventData{}, false
	}
	if i := slices.IndexFunc(runs, func(h Run) bool { return h.ID == w.RunID }); i >= 0 {
		switch held := runs[i]; {
		case isMergeStateHold(held, w.Item.Station):
			if !mergeStateUnknown(pr) {
				return event, true
			}
			event.Unreported = true
			return event, r.now().Sub(held.EndedAt) >= mergeStateWaitLimit
		case isBranchUpdateHold(held, w.Item.Station):
			update, _, err := r.branchUpdate(ctx, held.ID)
			if err != nil {
				log.Error("read the head a waiting work item's PR was updated from", "err", err)
				return EventData{}, false
			}
			return r.newHeadSettled(ctx, w, held, pr, event, update, log)
		case isPushedHeadHold(held, w.Item.Station):
			return r.newHeadSettled(ctx, w, held, pr, event, EventData{}, log)
		}
	}
	checks, err := r.Pulls.Checks(ctx, w.Item.Repo, pr.HeadSHA)
	if err != nil {
		log.Error("read checks of a waiting work item's PR", "err", err)
		return EventData{}, false
	}
	_, running := checkVerdict(checks)
	return event, len(running) == 0
}

// newHeadSettled reports whether GitHub has finished with the new head of w's PR, read as pr, that held run waits for:
// the head is no longer the head update's branch_updated event was from (none after a push that raced the update),
// GitHub reports its mergeability, and it has checks of which none runs. The settled event records the head as the
// update's result only when its parents are that head and the base the update's test merge had, and its tree is that
// test merge's tree. GitHub registers a new head's check suites a little after the push, so a head without checks keeps
// waiting. Until then the hold settles only, marked unreported, once mergeStateWaitLimit has passed since it began. A
// conflict with the base settles it at once with the conflict event.
func (r *Runner) newHeadSettled(ctx context.Context, w Wait, held Run, pr github.PullRequest, event EventData,
	update EventData, log *slog.Logger,
) (EventData, bool) {
	from := update.Head
	// GitHub will not merge a conflicting PR, so the hold ends for merge_pr to refuse it and its agent to pick the exit.
	if hasConflicts(pr) {
		return r.event(EventConflict, w), true
	}
	unreported := event
	unreported.Unreported = true
	waitedOut := r.now().Sub(held.EndedAt) >= mergeStateWaitLimit
	if pr.HeadSHA == from || mergeStateUnknown(pr) {
		return unreported, waitedOut
	}
	checks, err := r.Pulls.Checks(ctx, w.Item.Repo, pr.HeadSHA)
	if err != nil {
		log.Error("read checks of a waiting work item's PR", "err", err)
		return EventData{}, false
	}
	if len(checks) == 0 {
		return unreported, waitedOut
	}
	_, running := checkVerdict(checks)
	if len(running) > 0 || from == "" || update.Base == "" || update.Tree == "" {
		return event, len(running) == 0
	}
	made, err := r.isCleanMerge(ctx, w.Item.Repo, pr.HeadSHA, update)
	if err != nil {
		log.Error("read a waiting work item's PR head", "err", err)
		return EventData{}, false
	}
	if made {
		event.Head = pr.HeadSHA
	}
	return event, true
}

// isCleanMerge reports whether commit sha in repo merges update's head with the base it recorded and holds the tree of
// GitHub's test merge of the two. Only such a commit carries an approval over: a push during the hold, also of a merge
// commit with the same parents and changed content, must not inherit it.
func (r *Runner) isCleanMerge(ctx context.Context, repo, sha string, update EventData) (bool, error) {
	parents, err := r.Pulls.CommitParents(ctx, repo, sha)
	if err != nil {
		return false, err
	}
	if !slices.Equal(parents, []string{update.Head, update.Base}) {
		return false, nil
	}
	tree, err := r.Pulls.CommitTree(ctx, repo, sha)
	if err != nil {
		return false, err
	}
	return tree == update.Tree, nil
}

// branchUpdate is the branch_updated event of the latest branch update that run runID recorded, and the head that
// update made as the run's settled event records it; each is zero when the run recorded none.
func (r *Runner) branchUpdate(ctx context.Context, runID int64) (update EventData, made string, err error) {
	entries, err := r.Store.RunEntries(ctx, runID)
	if err != nil {
		return EventData{}, "", fmt.Errorf("read the entries of run %d: %w", runID, err)
	}
	for _, e := range slices.Backward(entries) {
		if e.Kind != KindEvent {
			continue
		}
		var data EventData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return EventData{}, "", fmt.Errorf("read the event of run %d: %w", runID, err)
		}
		switch data.Event {
		case EventSettled:
			if made == "" {
				made = data.Head
			}
		case EventBranchUpdated:
			return data, made, nil
		}
	}
	return EventData{}, "", nil
}

// repliedThreads returns the threads of w's PR that a trusted person replied on with a comment not answered yet, none
// when reading them fails.
func (r *Runner) repliedThreads(ctx context.Context, w Wait, log *slog.Logger) []github.ReviewThread {
	threads, err := r.Pulls.ReviewThreads(ctx, w.Item.Repo, w.PR)
	if err != nil {
		log.Error("read review threads of a waiting work item's PR", "err", err)
		return nil
	}
	answered := make(map[string]bool, len(w.Answered))
	for _, id := range w.Answered {
		answered[id] = true
	}
	trust, known := r.resolvedTrust(ctx, log)
	if !known {
		return nil
	}
	var fresh []github.ReviewThread
	for _, t := range threadsNeedingReply(threads, trust.Trusted, trust.TokenLogin(), trust.IsOwnComment) {
		if !answered[lastCommentID(t)] {
			fresh = append(fresh, t)
		}
	}
	return fresh
}

// lastCommentID is the id of t's last comment, which a person_reply wait answers; "" for a comment without an id,
// which is then never recorded as answered.
func lastCommentID(t github.ReviewThread) string {
	return t.Comments[len(t.Comments)-1].ID
}

// threadsNeedingReply returns the unresolved threads whose last comment is by a trusted login other than tokenLogin
// and is not one of schematicx's own. Recreates threadsNeedingReply of domain/review/ReviewThreads.kt at 723c29a5.
func threadsNeedingReply(threads []github.ReviewThread, trusted func(string) bool, tokenLogin string,
	isOwn func(author, body string) bool,
) []github.ReviewThread {
	var needing []github.ReviewThread
	for _, t := range threads {
		if t.Resolved || len(t.Comments) == 0 {
			continue
		}
		last := t.Comments[len(t.Comments)-1]
		if !trusted(last.Author) || (tokenLogin != "" && strings.EqualFold(last.Author, tokenLogin)) ||
			isOwn(last.Author, last.Body) {
			continue
		}
		needing = append(needing, t)
	}
	return needing
}

// reviewVerdict is what trusted logins' latest reviews say of a PR's head, as approvalFrom of engine 723c29a5 did.
type reviewVerdict int

const (
	// notApproved: no latest verdict requests changes and none approves the head.
	notApproved reviewVerdict = iota
	approvedAtHead
	changesRequestedAtHead
	// changesRequestedEarlier: some latest verdict requests changes, none of them on the head.
	changesRequestedEarlier
)

// verdictOf judges the latest verdict of each login person passes but tokenLogin; a COMMENTED review replaces none.
// An approval of a commit in updatedFrom, the heads the factory's own branch updates led from to headSHA, counts as
// one of headSHA; a request for changes counts on headSHA alone.
func verdictOf(reviews []github.Review, headSHA string, updatedFrom []string, person func(login string) bool,
	tokenLogin string,
) reviewVerdict {
	latest := map[string]github.Review{}
	for _, rv := range reviews {
		if rv.State != reviewApproved && rv.State != reviewChangesRequested {
			continue
		}
		if !person(rv.Author) || (tokenLogin != "" && strings.EqualFold(rv.Author, tokenLogin)) {
			continue
		}
		latest[strings.ToLower(rv.Author)] = rv
	}
	verdict := notApproved
	for _, rv := range latest {
		switch {
		case rv.State == reviewChangesRequested && rv.CommitID == headSHA:
			return changesRequestedAtHead
		case rv.State == reviewChangesRequested:
			verdict = changesRequestedEarlier
		case (rv.CommitID == headSHA || slices.Contains(updatedFrom, rv.CommitID)) && verdict == notApproved:
			verdict = approvedAtHead
		}
	}
	return verdict
}

const (
	reviewApproved         = "APPROVED"
	reviewChangesRequested = "CHANGES_REQUESTED"
)

// settle ends w's wait with an event entry holding data and moves its work item on, past each station whose skip
// holds as for a finish, publishing the entry, then each skipped entry, then the move, followed by the waiting status
// when it arrives at a wait station, or the done status at End. A hold back to w's station goes on with its visit
// there when every station after it on the way has reached its max_visits. When every station on the way has and the
// way leads away from w's station, the wait is left as it is, for a later check to settle, and moved is false.
func (r *Runner) settle(ctx context.Context, w Wait, data EventData) (moved bool, err error) {
	at := r.now()
	entry, err := NewEntry(KindEvent, data, at)
	if err != nil {
		return false, fmt.Errorf("settle wait of %s: %w", w.Item.Ref(), err)
	}
	judge := r.moveToolSet(w.Item, w.RunID)
	if w.Next == w.Item.Station {
		// A hold that returns to its own station continues the visit it held, so its limit does not apply.
		judge.continuing = w.Item.Station
	}
	// Outside lockRef, as judging a skip may read GitHub.
	to, full, err := judge.arrival(ctx, w.Next)
	if err != nil {
		return false, fmt.Errorf("settle wait of %s: %w", w.Item.Ref(), err)
	}
	if full && to.Station != w.Item.Station {
		// No agent is left to choose another exit and no run to fail, so the wait goes on until a skip opens the way.
		r.Logger.Info("every station a settled wait leads to has reached its max_visits; the work item keeps waiting",
			"work_item", w.Item.Ref(), "station", to.Station)
		return false, nil
	}
	admitted, err := r.Admit(func() error { return r.settleLocked(ctx, w, entry, to, at) })
	if err != nil || !admitted {
		return false, err
	}
	// Outside lockRef: GitHub may be slow, and a failed label call must not hold up or fail the move.
	r.moveLabels(ctx, w.Item, to.Station)
	r.closeOutOnEnd(ctx, w.Item, w.RunID, to.Station)
	r.measureOnEnd(ctx, w.Item, w.RunID, to.Station)
	r.Wake()
	return true, nil
}

func (r *Runner) settleLocked(ctx context.Context, w Wait, entry Entry, to Arrival, at time.Time) error {
	ref := w.Item.Ref()
	unlock := r.lockRef(ref)
	defer unlock()
	eventSeq, endSeq, moved, err := r.Store.SettleWait(ctx, w.RunID, entry, to, at)
	if err != nil {
		return fmt.Errorf("settle wait of %s: %w", ref, err)
	}
	entry.Seq = eventSeq
	r.Events.Publish(Event{WorkItem: ref, Seq: eventSeq, Entry: &entry})
	for i := range to.Skipped {
		to.Skipped[i].Seq = eventSeq + 1 + int64(i)
		r.Events.Publish(Event{WorkItem: ref, Seq: to.Skipped[i].Seq, Entry: &to.Skipped[i]})
	}
	r.publishMove(ref, endSeq, moved)
	return nil
}

// resumeHeld ends w's wait at its agent's station and queues a run of the same agent that resumes its claude session
// with the threads a trusted person replied on, starting with an event entry holding data, and publishes the entry,
// then the running status; the work item does not move. The replied comments are recorded so they wake it only once.
func (r *Runner) resumeHeld(ctx context.Context, w Wait, data EventData, threads []github.ReviewThread) error {
	at := r.now()
	entry, err := NewEntry(KindEvent, data, at)
	if err != nil {
		return fmt.Errorf("resume held run of %s: %w", w.Item.Ref(), err)
	}
	ref := w.Item.Ref()
	unlock := r.lockRef(ref)
	answered := make([]string, 0, len(threads))
	for _, t := range threads {
		if id := lastCommentID(t); id != "" {
			answered = append(answered, id)
		}
	}
	eventSeq, endSeq, err := r.Store.ResumeHeldRun(ctx, w.RunID, entry, r.personReplyPrompt(w.PR, threads), answered,
		at)
	if err != nil {
		unlock()
		return fmt.Errorf("resume held run of %s: %w", ref, err)
	}
	entry.Seq = eventSeq
	r.Events.Publish(Event{WorkItem: ref, Seq: eventSeq, Entry: &entry})
	r.Events.Publish(Event{WorkItem: ref, Seq: endSeq, Status: Running})
	unlock()
	r.Wake()
	return nil
}

// personReplyPrompt is the prompt of the turn that resumes a held agent once a trusted person replied on PR pr: the
// trusted comments of threads, escaped so they cannot close their tags.
func (r *Runner) personReplyPrompt(pr int, threads []github.ReviewThread) string {
	var b strings.Builder
	fmt.Fprintf(&b, "What you were waiting for has happened on GitHub: a person replied on PR #%d.\n", pr)
	writeReviewThreads(&b, threads, r.trusted)
	return b.String()
}
