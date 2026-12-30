package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// CheckWaits looks once at every work item held at its station and settles each whose wait is over: it stores and
// publishes the event entry, then moves the work item to the exit its agent chose, with its issue's station label. A
// person's reply at an agent's own station instead queues that agent again, resuming its claude session with the reply.
// A work item waiting for a sign-in to an MCP server is released, so its queued run starts, once that server's access is
// usable (see checkSignIn). The reviewer a repo's review_request names is then asked again on the PRs still held for
// approval.
// A wait that is not over, a PR closed without merging, or a GitHub call that fails leaves the work item waiting for
// the next pass, logged. The PRs of work items without a wait are read too, for their reviewers. Waits live only in the store, so a restarted server picks them up on its first pass. The PRs
// of the work items it moved to End are measured in the background; WaitMeasures joins them. Its error is only a
// failing store. While the engine is paused it does nothing, so a wait that is over stays held until resume; a pause
// that comes during the GitHub reads holds it too, as each settling goes through Admit, and no review request is
// posted after it. A review request that came due during the pause is posted by the first pass after resume.
func (r *Engine) CheckWaits(ctx context.Context) error {
	if _, paused := r.Paused(); paused {
		return nil
	}
	waits, err := r.Store.ListGitHubWaits(ctx)
	if err != nil {
		return fmt.Errorf("check waits: %w", err)
	}
	var held []factory.Wait
	read := map[string]bool{}
	for _, w := range waits {
		if err := ctx.Err(); err != nil {
			return err
		}
		if w.WaitFor == factory.WaitMCPSignIn {
			if err := r.checkSignIn(ctx, w); err != nil {
				return fmt.Errorf("check waits: %w", err)
			}
			continue
		}
		event, threads, reviews, over := r.waitOver(ctx, w)
		read[w.Item.Ref()] = reviews.read
		if reviews.ended {
			continue
		}
		if !over || !r.waitStationExitAllows(ctx, w, reviews) {
			held = append(held, w)
			continue
		}
		moved := true
		if event.Event == factory.EventReplied && !r.atWaitStation(w) {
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
	return r.refreshPullRequests(ctx, read)
}

// waitStationExitAllows reports whether the conditions on the exit of w's wait station hold, as no agent there calls
// finish to have them judged. Unmet, only waited for or unread, the work item keeps waiting for the next pass, logged.
// Any other wait is judged by its agent's finish.
// The reviews of w's PR the pass read stand for its GitHub approvals.
func (r *Engine) waitStationExitAllows(ctx context.Context, w factory.Wait, pass passReviews) bool {
	_, st, found := r.findStation(w.Item.Factory, w.Item.Station)
	if !found || !st.IsWaitStation() || st.Next.ExitRequires("") == nil {
		return true
	}
	requires := st.Next.ExitRequires("")
	s := ToolSet{run: factory.StationRun{
		RunningRun: factory.RunningRun{ID: w.RunID, Letter: w.Item.Letter, Number: w.Item.Number, Repo: w.Item.Repo},
		Factory:    w.Item.Factory, Station: w.Item.Station, RunStation: w.Item.Station, Issue: github.IssueNumber(w.Item.Ticket),
		TicketKey: ticketKey(w.Item.Ticket),
	}, station: st, engine: r, read: &pass}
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

func (r *Engine) atWaitStation(w factory.Wait) bool {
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
func (r *Engine) waitOver(ctx context.Context, w factory.Wait) (factory.EventData, []github.ReviewThread, passReviews,
	bool,
) {
	log := r.Logger.With("work_item", w.Item.Ref(), "waits_for", w.WaitFor, "pr", w.PR)
	if w.WaitFor != factory.WaitPRMerged && w.WaitFor != factory.WaitPersonApproval && w.WaitFor != factory.WaitPersonReply &&
		w.WaitFor != factory.WaitPRSettled && w.WaitFor != factory.WaitGitHubApprovals {
		log.Error("cannot check the wait: unknown waits_for value")
		return factory.EventData{}, nil, passReviews{}, false
	}
	if w.PR == 0 {
		log.Warn("the work item has no PR; it keeps waiting")
		return factory.EventData{}, nil, passReviews{}, false
	}
	if r.Pulls == nil {
		log.Error("cannot check the wait: no GitHub client is set up")
		return factory.EventData{}, nil, passReviews{}, false
	}
	pr, err := r.Pulls.PullRequest(ctx, w.Item.Repo, w.PR)
	if err != nil {
		log.Error("read PR of a waiting work item", "err", err)
		return factory.EventData{}, nil, passReviews{}, false
	}
	// The work item may have ended while its PR was read, which leaves its reviews unread and its wait unjudged.
	if held, err := r.Store.WaitHeld(ctx, w.RunID); err != nil || !held {
		if err != nil {
			log.Error("check that the work item still waits", "err", err)
		}
		return factory.EventData{}, nil, passReviews{ended: err == nil}, false
	}
	reviews, reviewsRead := r.recordPullRequest(ctx, w.RunID, w.Item.Repo, w.Item.Ref(), pr, log)
	read := passReviews{pr: w.PR, head: pr.HeadSHA, reviews: reviews, read: reviewsRead}
	if pr.Merged && w.WaitFor != factory.WaitPersonReply {
		return r.event(factory.EventMerged, w), nil, read, true
	}
	if pr.State == "closed" && !pr.Merged && w.WaitFor == factory.WaitPRSettled {
		return r.event(factory.EventClosed, w), nil, read, true
	}
	if pr.State == "closed" && !pr.Merged {
		log.Warn("PR closed without merging; the work item keeps waiting")
		return factory.EventData{}, nil, read, false
	}
	switch w.WaitFor {
	case factory.WaitPersonApproval:
		event, over := r.approvalVerdict(ctx, w, pr, read, log)
		return event, nil, read, over
	case factory.WaitPersonReply:
		threads := r.repliedThreads(ctx, w, log)
		return r.event(factory.EventReplied, w), threads, read, len(threads) > 0
	case factory.WaitPRSettled:
		event, over := r.settled(ctx, w, pr, log)
		return event, nil, read, over
	case factory.WaitGitHubApprovals:
		event, over := r.approvalsOver(ctx, w, pr, read, log)
		return event, nil, read, over
	}
	return factory.EventData{}, nil, read, false
}

func (r *Engine) event(kind string, w factory.Wait) factory.EventData {
	return factory.EventData{Event: kind, PR: w.PR, At: formatTime(r.now())}
}

// passReviews are the reviews of a waiting work item's PR, number pr at head, the pass read for its page, unless read
// is false.
type passReviews struct {
	pr      int
	head    string
	reviews []github.Review
	read    bool
	// ended says the work item ended while its PR was read, so nothing more is asked about it in the pass.
	ended bool
}

// reviewsOf are the reviews of w's PR: the pass's, else read now, as the page's read failed. A failed read is logged.
func (r *Engine) reviewsOf(ctx context.Context, w factory.Wait, pass passReviews, log *slog.Logger) ([]github.Review, bool) {
	if pass.read {
		return pass.reviews, true
	}
	reviews, err := r.Pulls.Reviews(ctx, w.Item.Repo, w.PR)
	if err != nil {
		log.Error("read reviews of a waiting work item's PR", "err", err)
		return nil, false
	}
	return reviews, true
}

func (r *Engine) approvalVerdict(ctx context.Context, w factory.Wait, pr github.PullRequest, pass passReviews,
	log *slog.Logger,
) (factory.EventData, bool) {
	backToOwnStation := w.Next == w.Item.Station && !r.atWaitStation(w)
	// GitHub will not merge a conflicting PR, so no approval, review or login can help the hold.
	if backToOwnStation && hasConflicts(pr) {
		return r.event(factory.EventConflict, w), true
	}
	// One read of the token's login serves the verdict and the thread check, so both tell the factory's own the same way.
	trust, known := r.resolvedTrust(ctx, log)
	if !known {
		return factory.EventData{}, false
	}
	reviews, ok := r.reviewsOf(ctx, w, pass, log)
	if !ok {
		return factory.EventData{}, false
	}
	verdict := verdictOf(reviews, pr.HeadSHA, r.personApproves(trust), trust.TokenLogin())
	// Changes requested on an older commit settle nothing, so the hold waits for that reviewer's new review of the head.
	if verdict == changesRequestedAtHead && backToOwnStation {
		return r.event(factory.EventChangesRequested, w), true
	}
	if backToOwnStation && r.requiresAnsweredThreads(w) {
		open, err := r.threadsOpen(ctx, w, trust)
		if err != nil {
			log.Error("check review threads of a waiting work item's PR", "err", err)
			return factory.EventData{}, false
		}
		if open {
			return r.event(factory.EventThreadsOpen, w), true
		}
	}
	if verdict == approvedAtHead {
		return r.event(factory.EventApproved, w), true
	}
	return factory.EventData{}, false
}

// requiresAnsweredThreads reports whether the merge exit of w's station requires answered threads, so an open thread
// is the factory's to answer rather than something the hold waits out.
func (r *Engine) requiresAnsweredThreads(w factory.Wait) bool {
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
func (r *Engine) resolvedTrust(ctx context.Context, log *slog.Logger) (trust *github.Trust, known bool) {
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
func (r *Engine) threadsOpen(ctx context.Context, w factory.Wait, trust *github.Trust) (bool, error) {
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
// mergeability, also after a merge GitHub refused as not up to date, is over once GitHub has worked that out, or,
// marked unreported, once mergeStateWaitLimit has passed since the hold began. A hold after a branch update, or after a
// push that raced one, is over as newHeadSettled says. Any other is over once no check on the PR's head still runs. A
// failed read is not settled.
func (r *Engine) settled(ctx context.Context, w factory.Wait, pr github.PullRequest, log *slog.Logger) (factory.EventData, bool) {
	event := r.event(factory.EventSettled, w)
	runs, err := r.Store.Runs(ctx, w.Item.Letter, w.Item.Number)
	if err != nil {
		log.Error("read runs of a waiting work item", "err", err)
		return factory.EventData{}, false
	}
	if i := slices.IndexFunc(runs, func(h factory.Run) bool { return h.ID == w.RunID }); i >= 0 {
		switch held := runs[i]; {
		case isMergeStateHold(held, w.Item.Station) || isOutOfDateHold(held, w.Item.Station):
			if !mergeStateUnknown(pr) {
				return event, true
			}
			event.Unreported = true
			return event, r.now().Sub(held.EndedAt) >= mergeStateWaitLimit
		case isBranchUpdateHold(held, w.Item.Station):
			from, err := r.updatedFrom(ctx, held.ID)
			if err != nil {
				log.Error("read the head a waiting work item's PR was updated from", "err", err)
				return factory.EventData{}, false
			}
			return r.newHeadSettled(ctx, w, held, pr, event, from, log)
		case isPushedHeadHold(held, w.Item.Station):
			return r.newHeadSettled(ctx, w, held, pr, event, "", log)
		}
	}
	checks, err := r.Pulls.Checks(ctx, w.Item.Repo, pr.HeadSHA)
	if err != nil {
		log.Error("read checks of a waiting work item's PR", "err", err)
		return factory.EventData{}, false
	}
	_, running := checkVerdict(checks)
	return event, len(running) == 0
}

// newHeadSettled reports whether GitHub has finished with the new head of w's PR, read as pr, that held run waits for:
// the head is no longer from, the head the update was asked from ("" after a push that raced the update), and it has
// checks of which none runs, whatever its merge state reads. GitHub registers a new head's check suites a little after
// the push, so a missing new head or a head without checks keeps waiting; it settles only, marked unreported, once
// mergeStateWaitLimit has passed since the hold began. Running checks keep it waiting with no limit, since checks may
// take longer than that limit. A conflict with the base settles it at once with the conflict event.
func (r *Engine) newHeadSettled(ctx context.Context, w factory.Wait, held factory.Run, pr github.PullRequest, event factory.EventData,
	from string, log *slog.Logger,
) (factory.EventData, bool) {
	// GitHub will not merge a conflicting PR, so the hold ends for merge_pr to refuse it and its agent to pick the exit.
	if hasConflicts(pr) {
		return r.event(factory.EventConflict, w), true
	}
	unreported := event
	unreported.Unreported = true
	waitedOut := r.now().Sub(held.EndedAt) >= mergeStateWaitLimit
	if pr.HeadSHA == from {
		return unreported, waitedOut
	}
	checks, err := r.Pulls.Checks(ctx, w.Item.Repo, pr.HeadSHA)
	if err != nil {
		log.Error("read checks of a waiting work item's PR", "err", err)
		return factory.EventData{}, false
	}
	if len(checks) == 0 {
		return unreported, waitedOut
	}
	_, running := checkVerdict(checks)
	return event, len(running) == 0
}

// updatedFrom is the head of the latest branch update that run runID recorded, "" when it recorded none.
func (r *Engine) updatedFrom(ctx context.Context, runID int64) (string, error) {
	entries, err := r.Store.RunEntries(ctx, runID)
	if err != nil {
		return "", fmt.Errorf("read the entries of run %d: %w", runID, err)
	}
	for _, e := range slices.Backward(entries) {
		if e.Kind != factory.KindEvent {
			continue
		}
		var data factory.EventData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return "", fmt.Errorf("read the event of run %d: %w", runID, err)
		}
		if data.Event == factory.EventBranchUpdated {
			return data.Head, nil
		}
	}
	return "", nil
}

// repliedThreads returns the threads of w's PR that a trusted person replied on with a comment not answered yet, none
// when reading them fails.
func (r *Engine) repliedThreads(ctx context.Context, w factory.Wait, log *slog.Logger) []github.ReviewThread {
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
func verdictOf(reviews []github.Review, headSHA string, person func(login string) bool, tokenLogin string,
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
		case rv.CommitID == headSHA && verdict == notApproved:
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
func (r *Engine) settle(ctx context.Context, w factory.Wait, data factory.EventData) (moved bool, err error) {
	at := r.now()
	entry, err := factory.NewEntry(factory.KindEvent, data, at)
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
	// Outside lockRef: GitHub may be slow, and a failed tracker call must not hold up or fail the move.
	r.moveTicket(ctx, w.Item, to.Station)
	r.closeOutOnEnd(ctx, w.Item, w.RunID, to.Station)
	r.measureOnEnd(ctx, w.Item, w.RunID, to.Station)
	r.Wake()
	return true, nil
}

func (r *Engine) settleLocked(ctx context.Context, w factory.Wait, entry factory.Entry, to factory.Arrival, at time.Time) error {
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
func (r *Engine) resumeHeld(ctx context.Context, w factory.Wait, data factory.EventData, threads []github.ReviewThread) error {
	at := r.now()
	entry, err := factory.NewEntry(factory.KindEvent, data, at)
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
	r.Events.Publish(Event{WorkItem: ref, Seq: endSeq, Status: factory.RunRunning})
	unlock()
	r.Wake()
	return nil
}

// personReplyPrompt is the prompt of the turn that resumes a held agent once a trusted person replied on PR pr: the
// trusted comments of threads, escaped so they cannot close their tags.
func (r *Engine) personReplyPrompt(pr int, threads []github.ReviewThread) string {
	var b strings.Builder
	fmt.Fprintf(&b, "What you were waiting for has happened on GitHub: a person replied on PR #%d.\n", pr)
	writeReviewThreads(&b, threads, r.trusted)
	return b.String()
}
