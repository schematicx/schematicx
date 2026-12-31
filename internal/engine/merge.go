package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/repoyaml"
)

// Recreates FactoryTools.mergePr and RepoPolicies.policyFor of the old engine at 723c29a5, plus a new check gate.

const mergePRName = "merge_pr"

var mergePRTool = mcpTool{
	name:   mergePRName,
	listed: true,
	info: func(factory.Station) ToolInfo {
		return ToolInfo{
			Name: mergePRName,
			Description: "Merge the work item's own pull request, when the server's may_merge lists the repository and " +
				"its .factory/repo.yaml on the default branch says merge: factory; otherwise the answer says a person " +
				"merges. Takes no arguments.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		}
	},
	call: callMergePR,
}

// DefaultMergePRLimit is how long one merge_pr call, its merge retries included, may take in all. It stays under the
// station's 300-second tool limit, past which the call is aborted without an answer.
const DefaultMergePRLimit = 4 * time.Minute

// errBudgetSpent is the cause of a merge_pr call's context ending at its time budget rather than with the run.
var errBudgetSpent = errors.New("merge_pr's time budget is spent")

// callMergePR keeps store calls on runCtx and every GitHub request and retry wait within the call's time budget.
func callMergePR(runCtx context.Context, s ToolSet, args json.RawMessage) (ToolResult, error) {
	if !noArguments(args) {
		return mergeRefused("merge_pr takes no arguments: it merges this work item's own pull request and no other"), nil
	}
	ctx, cancelBudget := context.WithTimeoutCause(runCtx, s.mergePRLimit(), errBudgetSpent)
	defer cancelBudget()
	number, _, err := s.engine.Store.PullRequest(runCtx, s.run.ID)
	if err != nil {
		return ToolResult{}, err
	}
	if number == 0 {
		return mergeRefused("the work item has no pull request, so there is nothing to merge"), nil
	}
	if s.pulls() == nil {
		return mergeRefused("merge_pr cannot reach GitHub: no GitHub client is set up"), nil
	}
	reqCtx := s.githubCtx(ctx)
	pr, err := s.pulls().PullRequest(reqCtx, s.run.Repo, number)
	if errors.Is(err, github.ErrNoSuchPullRequest) {
		return mergeRefused(fmt.Sprintf("pull request #%d does not exist", number)), nil
	}
	if err != nil {
		return s.readFailed(ctx, err, fmt.Sprintf("pull request #%d", number), "merge_pr could not read GitHub")
	}
	if !factory.IsWorkItemBranch(pr.HeadRef, factory.Ref(s.run.Letter, s.run.Number)) {
		return mergeRefused(fmt.Sprintf("pull request #%d is on branch %s, not this work item's branch; the factory "+
			"merges only the work item's own pull request", number, pr.HeadRef)), nil
	}
	if err := s.engine.Store.SetPullRequestDetails(runCtx, s.run.ID, pr.Title, pr.Additions, pr.Deletions); err != nil {
		return ToolResult{}, err
	}
	ref := factory.Ref(s.run.Letter, s.run.Number)
	log := s.engine.Logger.With("work_item", ref, "pr", number)
	s.engine.recordReviews(s.githubCtx(ctx), runCtx, s.run.ID, s.run.Repo, pr, false, log)
	s.engine.Events.Changed(ref)
	if pr.Merged {
		return ToolResult{Text: fmt.Sprintf("Pull request #%d is already merged. Now call finish.", number)}, nil
	}
	if pr.State != "open" {
		return mergeRefused(fmt.Sprintf("pull request #%d was closed without merging, so a person has to decide what "+
			"happens to the work item", number)), nil
	}
	settings, why, err := s.repoSettings(ctx)
	if err != nil {
		return s.readFailed(ctx, err, "the repository settings",
			"the repository settings cannot be read, so nothing is merged")
	}
	if why != "" {
		return ToolResult{Text: fmt.Sprintf("Not merged: %s, so a person merges pull request #%d on GitHub. Do not "+
			"call merge_pr again. Call finish with a summary that asks the person to merge PR #%d.", why, number,
			number)}, nil
	}
	reqCtx = s.githubCtx(ctx)
	files, err := s.pulls().PullRequestFiles(reqCtx, s.run.Repo, number)
	if err != nil {
		return s.readFailed(ctx, err, fmt.Sprintf("the files of pull request #%d", number),
			"merge_pr could not read the pull request's files")
	}
	if changesRepoSettings(files) {
		return s.holdForAPerson(fmt.Sprintf("pull request #%d changes %s, so a PR cannot widen its own powers; a "+
			"person merges it on GitHub", number, repoyaml.Path)), nil
	}
	if len(files) < pr.ChangedFiles {
		return s.holdForAPerson(fmt.Sprintf("pull request #%d changes %d files but GitHub lists only %d, so it cannot "+
			"be known whether it changes %s; a person merges it on GitHub", number, pr.ChangedFiles, len(files),
			repoyaml.Path)), nil
	}
	// A known blocker such as a conflict comes before a timed-out hold, so the agent can still take the conflict exit.
	if blocker := mergeBlocker(pr); blocker != "" && !mergeStateUnknown(pr) {
		return mergeRefused(fmt.Sprintf("pull request #%d cannot be merged now: %s", number, blocker)), nil
	}
	if failure, failed, err := s.failIfUpdateUnreported(runCtx, number); failed || err != nil {
		return failure, err
	}
	if mergeStateUnknown(pr) {
		return s.holdForMergeState(ctx, runCtx, number)
	}
	if behind(pr) {
		return s.updateBranch(ctx, number, pr.HeadSHA)
	}
	required, err := s.requiresApproval(runCtx, settings)
	if err != nil {
		return ToolResult{}, err
	}
	// approvalWanted says why a person still has to approve, "" when no approval is wanted or it is given.
	var approvalWanted string
	if required {
		reqCtx := s.githubCtx(ctx)
		reviews, err := s.pulls().Reviews(reqCtx, s.run.Repo, number)
		if err != nil {
			return s.readFailed(ctx, err, fmt.Sprintf("the reviews of pull request #%d", number),
				"merge_pr could not read the pull request's reviews")
		}
		var trust *github.Trust
		if s.engine.Trust != nil {
			reqCtx = s.githubCtx(ctx)
			trust = s.engine.Trust.Resolved(reqCtx)
		}
		// An unknown login counts nobody as the factory itself, so a listed token owner's own approval or marked answer
		// would count as a reviewer's.
		if trust.TokenLogin() == "" {
			return mergeRefused(fmt.Sprintf("the token's own login could not be read, so an approval of pull request "+
				"#%d cannot be told apart from the factory's own; nothing was merged. Call merge_pr again", number)), nil
		}
		verdict := verdictOf(reviews, pr.HeadSHA, s.engine.personApproves(trust), trust.TokenLogin())
		switch verdict {
		case changesRequestedAtHead:
			return mergeRefused(fmt.Sprintf("a person requested changes on pull request #%d, so it is not approved",
				number)), nil
		case approvedAtHead:
		case changesRequestedEarlier:
			approvalWanted = fmt.Sprintf("Pull request #%d has changes requested on an older commit and needs a new "+
				"review of its head commit", number)
		case notApproved:
			approvalWanted = fmt.Sprintf("Pull request #%d needs a person's approval at its head commit", number)
		}
	}
	return s.mergeWhenExitAllows(ctx, number, pr.HeadSHA, approvalWanted)
}

// mergeWhenExitAllows squash-merges PR number pinned to head once the conditions of the station's merge exit (its exit
// to End, else its only exit) hold on head: an unmet one refuses naming it, then a person's approval that approvalWanted says is missing, checks still
// running or approvals on GitHub not yet given hold the work item, and a failed read refuses, so what merges is the
// commit the conditions were judged on. A station without such an exit, or one without requires, merges nothing.
func (s ToolSet) mergeWhenExitAllows(ctx context.Context, number int, head, approvalWanted string) (ToolResult, error) {
	outcome, err := s.station.MergeExit()
	if err != nil {
		return mergeRefused(fmt.Sprintf("station %s: %v, so nothing is merged", s.station.Name, err)), nil
	}
	requires := s.station.Next.ExitRequires(outcome)
	if requires == nil {
		return mergeRefused(fmt.Sprintf("the exit of station %s that merge_pr judges has no requires, so nothing is "+
			"merged: state its conditions, requires: {} for none", s.station.Name)), nil
	}
	unmet, hold, err := s.requiresOn(ctx, requires, prOnGitHub{number: number, head: head})
	var unread *githubUnreadError
	var noLogin *unknownTokenLoginError
	switch {
	case errors.As(err, &unread):
		return s.readFailed(ctx, unread.err, unread.what, "merge_pr could not read "+unread.what)
	case errors.As(err, &noLogin):
		return mergeRefused(noLogin.Error() + "; nothing was merged. Call merge_pr again"), nil
	case err != nil && spent(ctx):
		return mergeRefused(s.outOfTime("the conditions of the exit to end")), nil
	case err != nil:
		return ToolResult{}, err
	case len(unmet) > 0:
		for i, line := range unmet {
			unmet[i] = strings.TrimPrefix(line, "- ")
		}
		return mergeRefused(strings.Join(unmet, "; ") + "; it cannot merge"), nil
	case approvalWanted != "":
		return s.holdForApproval(ctx, number, approvalWanted), nil
	case hold.waitFor == factory.WaitPRSettled:
		return s.holdUntilSettled(ctx, hold.why, checksHoldShort), nil
	case hold.waitFor != "":
		return s.holdForRequires(ctx, hold, outcome), nil
	}
	return s.squashMerge(ctx, number, head)
}

// threadNames names each thread by its path:line and the author of its last comment, comma-separated.
func threadNames(threads []github.ReviewThread) string {
	names := make([]string, 0, len(threads))
	for _, t := range threads {
		last := t.Comments[len(t.Comments)-1]
		names = append(names, fmt.Sprintf("%s:%d by %s", t.Path, t.Line, last.Author))
	}
	return strings.Join(names, ", ")
}

// checkVerdict is the name of the first failed check among checks, "" when none failed, and the names of those still
// running.
func checkVerdict(checks []github.Check) (failed string, running []string) {
	for _, c := range checks {
		// GitHub may send a check without a name; it must still count, as "" here means none failed.
		name := cmp.Or(c.Name, "(unnamed)")
		if c.Failed && failed == "" {
			failed = name
		}
		if c.Pending {
			running = append(running, name)
		}
	}
	return failed, running
}

// requiresApproval reports whether a person must approve the work item's PR before it merges. The create_issue
// approval setting of the station that filed the work item decides when set, else the repo's review setting.
// Recreates requiresApproval of the old engine at 723c29a5.
func (s ToolSet) requiresApproval(ctx context.Context, settings repoyaml.Settings) (bool, error) {
	item, err := s.engine.Store.WorkItem(ctx, s.run.Letter, s.run.Number)
	if err != nil {
		return false, err
	}
	if approval := originApproval(*s.engine.Definition.Current(), item.Origin); approval != "" {
		return approval != repoyaml.ReviewNone, nil
	}
	return settings.Review == repoyaml.ReviewPersonApproval, nil
}

// originApproval is the approval setting of origin's create_issue tool, "" when there is no origin, no such station or
// no setting.
func originApproval(def factory.Definition, origin *factory.Origin) string {
	if origin == nil {
		return ""
	}
	for _, f := range def.Factories {
		if f.Key != origin.Factory {
			continue
		}
		for _, st := range f.Stations {
			if st.Name != origin.Station {
				continue
			}
			for _, tool := range st.Tools {
				if tool.Name == "create_issue" {
					return tool.Settings.Approval
				}
			}
		}
	}
	return ""
}

// DefaultMergeRetryDelay is the wait before merge_pr retries a merge refused because the base branch moved.
const DefaultMergeRetryDelay = 3 * time.Second

// baseModifiedRetries is how often merge_pr retries after GitHub's "Base branch was modified".
const baseModifiedRetries = 3

// squashMerge squash-merges PR number pinned to head and keeps its branch. Only GitHub's 405 "Base branch was
// modified" is retried: any other refusal, such as 409 for a head pushed after the gates, means what merges would not
// be what was checked. No merge is asked, and no retry waits, when ctx's deadline cannot hold the wait, the merge
// request and the read of the merge state after it, checked again after each retry's wait, which may end late. A 5xx
// answer, like no answer, may hide an applied merge. Recreates GuardedMerge and MergeService.mergeReady of the old engine at 723c29a5.
func (s ToolSet) squashMerge(ctx context.Context, number int, head string) (ToolResult, error) {
	delay := s.engine.MergeRetryDelay
	if delay == 0 {
		delay = DefaultMergeRetryDelay
	}
	var refusal ToolResult
	for attempt := 0; ; attempt++ {
		if !s.roomFor(ctx, 0) {
			if attempt > 0 {
				return refusal, nil
			}
			return mergeRefused(fmt.Sprintf("pull request #%d was not merged: merge_pr's %s had too little left to ask "+
				"the merge and read its state after it; nothing was asked. Call merge_pr again", number,
				s.mergePRLimit())), nil
		}
		reqCtx := s.githubCtx(ctx)
		answer, err := s.pulls().MergePullRequest(reqCtx, s.run.Repo, number, head)
		// GitHub's answer that it merged holds even when the budget ran out as it arrived.
		if err == nil && answer.Merged {
			s.recordMergedReviews(ctx, number)
			return merged(number), nil
		}
		// The gateway's refusal holds then too: GitHub was never asked.
		if mergeNotAllowed(err) {
			return mergeRefused(fmt.Sprintf("pull request #%d was not merged: %s", number,
				commandoutput.FirstLine(err.Error(), err))), nil
		}
		if spent(ctx) {
			return mergeRefused(fmt.Sprintf("pull request #%d may not be merged: merge_pr ran out of its %s while "+
				"GitHub was asked to merge it. Call merge_pr again, which reads the merge state first", number,
				s.mergePRLimit())), nil
		}
		if ctx.Err() != nil {
			return ToolResult{}, ctx.Err()
		}
		if s.timedOut(ctx, err) {
			return s.mergeUnanswered(ctx, number, fmt.Sprintf("GitHub gave no answer to the merge within %s",
				s.githubTimeout()))
		}
		if outcomeUnknown(err) {
			return s.mergeUnanswered(ctx, number, "GitHub's answer to the merge was lost")
		}
		if err != nil {
			return mergeRefused(fmt.Sprintf("pull request #%d was not merged: merge_pr could not reach GitHub: %s",
				number, commandoutput.FirstLine(err.Error(), err))), nil
		}
		if answer.Status >= http.StatusInternalServerError {
			return s.mergeUnanswered(ctx, number, fmt.Sprintf("GitHub answered the merge with %d %s", answer.Status,
				strings.TrimSuffix(answer.Message, ".")))
		}
		// GitHub's merge state may still predate the base's move, so the next merge_pr starts over with a fresh read.
		if headOutOfDate(answer) {
			return s.holdAfterOutOfDate(ctx, number)
		}
		refusal = mergeRefused(fmt.Sprintf("pull request #%d was not merged: GitHub refused the merge: %d %s", number,
			answer.Status, strings.TrimSuffix(answer.Message, ".")))
		if !baseModified(answer) || attempt == baseModifiedRetries {
			return refusal, nil
		}
		if !s.roomFor(ctx, delay) {
			return refusal, nil
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			if spent(ctx) {
				return refusal, nil
			}
			return ToolResult{}, ctx.Err()
		case <-timer.C:
		}
	}
}

// recordMergedReviews stores the reviewers of PR number, which merge_pr just merged, as they stand at the merge. A
// failed read keeps the ones last read.
func (s ToolSet) recordMergedReviews(ctx context.Context, number int) {
	pr, err := s.pulls().PullRequest(s.githubCtx(ctx), s.run.Repo, number)
	if err != nil {
		s.engine.Logger.Error("read the merged PR for its reviewers at the merge", "work_item",
			factory.Ref(s.run.Letter, s.run.Number), "pr", number, "err", err)
		return
	}
	// GitHub may still call the PR open just after it answered the merge.
	pr.Merged = true
	s.recordFinalReviews(ctx, pr)
}

// recordFinalReviews stores the reviewers of the merged pr, which later reads keep. The store write outlives ctx's
// budget, as the merge has happened.
func (s ToolSet) recordFinalReviews(ctx context.Context, pr github.PullRequest) {
	ref := factory.Ref(s.run.Letter, s.run.Number)
	log := s.engine.Logger.With("work_item", ref, "pr", pr.Number)
	if s.engine.recordReviews(s.githubCtx(ctx), context.WithoutCancel(ctx), s.run.ID, s.run.Repo, pr, true, log) {
		s.engine.Events.Changed(ref)
	}
}

func merged(number int) ToolResult {
	return ToolResult{Text: fmt.Sprintf("Merged pull request #%d by squash; its branch is kept. Now call finish.", number)}
}

// roomFor reports whether ctx's deadline leaves room for wait, a merge request and the read of the merge state after it.
func (s ToolSet) roomFor(ctx context.Context, wait time.Duration) bool {
	deadline, ok := ctx.Deadline()
	return !ok || time.Until(deadline) >= wait+2*s.githubTimeout()
}

// mergeUnanswered answers a merge of PR number that GitHub may or may not have applied, as noAnswer says why, by
// reading the PR once so the agent is told whether it merged rather than left to guess. A read that answered wins over
// the budget running out after it; an open PR may still merge from the unanswered request.
func (s ToolSet) mergeUnanswered(ctx context.Context, number int, noAnswer string) (ToolResult, error) {
	reqCtx := s.githubCtx(ctx)
	pr, err := s.pulls().PullRequest(reqCtx, s.run.Repo, number)
	switch {
	case err == nil && pr.Merged:
		s.recordFinalReviews(ctx, pr)
		return merged(number), nil
	case err == nil && pr.State == "open":
		return mergeRefused(fmt.Sprintf("pull request #%d may not be merged: %s, and the pull request was still open "+
			"when read after it. Call merge_pr again, which reads the merge state first", number, noAnswer)), nil
	case err == nil:
		return mergeRefused(fmt.Sprintf("pull request #%d was not merged: %s, and the pull request is %s without "+
			"merging", number, noAnswer, pr.State)), nil
	case spent(ctx):
		return mergeRefused(fmt.Sprintf("pull request #%d may not be merged: %s, and merge_pr ran out of its %s "+
			"before its merge state could be read. Call merge_pr again, which reads the merge state first", number,
			noAnswer, s.mergePRLimit())), nil
	case ctx.Err() != nil:
		return ToolResult{}, ctx.Err()
	default:
		why := commandoutput.FirstLine(err.Error(), err)
		if s.timedOut(ctx, err) {
			why = fmt.Sprintf("the request for pull request #%d got no answer within %s", number, s.githubTimeout())
		}
		return mergeRefused(fmt.Sprintf("pull request #%d may not be merged: %s, and its merge state could not be "+
			"read: %s. Call merge_pr again, which reads the merge state first", number, noAnswer, why)), nil
	}
}

func baseModified(answer github.MergeAnswer) bool {
	return answer.Status == http.StatusMethodNotAllowed && strings.Contains(answer.Message, "Base branch was modified")
}

// headOutOfDate reports whether GitHub refused a merge because the base branch's protection wants the head branch up
// to date with it.
func headOutOfDate(answer github.MergeAnswer) bool {
	message := strings.ToLower(answer.Message)
	return answer.Status == http.StatusMethodNotAllowed &&
		(strings.Contains(message, "not up to date") || strings.Contains(message, "out of date"))
}

// IsReview reports whether r, a run at station st, is a review: a run at a review station, but not one on the main line
// at a station that lists merge_pr, as that run merges or is held for its merge and approves no head.
func IsReview(st factory.Station, r factory.Run) bool {
	return st.IsReviewStation() && (r.SpawnedBy != nil || !st.Merges())
}

func changesRepoSettings(files []github.PullRequestFile) bool {
	for _, f := range files {
		if f.Filename == repoyaml.Path || f.PreviousFilename == repoyaml.Path {
			return true
		}
	}
	return false
}

// holdForAPerson ends the run toward holdExit, holding the work item until a person merges its PR by hand for why, as
// a PR that may edit the repo's settings must not merge itself under settings it wrote.
func (s ToolSet) holdForAPerson(why string) ToolResult {
	box, ok := s.engine.finishBox(s.run.ID)
	if !ok {
		return runEnded
	}
	outcome, next := holdExit(s.station)
	f := factory.Finish{
		Summary: withNextLine(why+".", next), Short: "waits for a person to merge", Outcome: outcome, Next: next,
		HoldFor: factory.WaitPRMerged,
	}
	if !box.set(f) {
		return runEnded
	}
	return mergeRefused(why + ". The run is over and the work item waits for the merge: end your turn without " +
		"another tool call")
}

// holdForApproval ends the run held for why, its exit the station itself, so merge_pr runs again once PR number settles
func (s ToolSet) holdForApproval(ctx context.Context, number int, why string) ToolResult {
	// A spawned run's end goes back to its spawner and never holds the work item, so nothing would bring merge back.
	if s.run.Spawner != nil {
		return mergeRefused(fmt.Sprintf("Pull request #%d needs a person's approval at its head commit; nothing was "+
			"merged. A spawned run is not held for the approval: call merge_pr again once a person has approved it",
			number))
	}
	box, ok := s.engine.finishBox(s.run.ID)
	if !ok {
		return runEnded
	}
	f := factory.Finish{
		Summary: withNextLine(s.withHandoff(ctx, why+"; it merges once a person approves it on GitHub."), s.station.Name),
		Short:   "waits for a person's approval", Next: s.station.Name, HoldFor: factory.WaitPersonApproval,
	}
	if !box.set(f) {
		return runEnded
	}
	return ToolResult{Text: fmt.Sprintf("Not merged yet: %s. It merges once a person approves it on GitHub. The run is "+
		"over and the work item waits for the approval: end your turn without another tool call.", why)}
}

// holdUntilSettled ends the run held until GitHub has finished with the PR's head, as why says it has not, its exit the
// station itself, so a new run there calls merge_pr again once it has. No agent waits out the checks inside a tool
// call, whose answer the station cuts off after 300 seconds.
func (s ToolSet) holdUntilSettled(ctx context.Context, why, short string) ToolResult {
	// A spawned run's end goes back to its spawner and never holds the work item, so nothing would bring merge back.
	if s.run.Spawner != nil {
		return mergeRefused(why + "; nothing was merged. A spawned run is not held until they finish: call merge_pr " +
			"again once they have")
	}
	box, ok := s.engine.finishBox(s.run.ID)
	if !ok {
		return runEnded
	}
	f := factory.Finish{
		Summary: withNextLine(s.withHandoff(ctx, why+"; merge runs again once GitHub has finished."), s.station.Name),
		Short:   short, Next: s.station.Name, HoldFor: factory.WaitPRSettled,
	}
	if !box.set(f) {
		return runEnded
	}
	return mergeRefused(why + ". The run is over and the work item waits until GitHub has finished, then merge runs " +
		"again: end your turn without another tool call")
}

// mergeStateWaitLimit is how long merge holds a work item while GitHub has not worked out whether its PR can merge
// before the hold settles as unreported, so the next merge_pr that still finds it unknown fails the run.
const mergeStateWaitLimit = 10 * time.Minute

// mergeStateHoldShort is the finish short of a run held for an unknown mergeability, which tells those holds apart from
// the ones for running checks.
const mergeStateHoldShort = "waits for merge state"

// mergeStateUnknown reports whether pr is open and GitHub has not worked out yet whether it can merge. GitHub works
// that out lazily, in the background, after every move of the base branch, and a read of the PR prompts it.
func mergeStateUnknown(pr github.PullRequest) bool {
	return pr.State == "open" && !pr.Merged && !pr.Draft && pr.Mergeable == nil && pr.MergeableState != "dirty"
}

// holdForMergeState holds the work item until GitHub has worked out whether PR number can merge, or fails the run when
// the hold just before it settled as unreported.
func (s ToolSet) holdForMergeState(ctx, runCtx context.Context, number int) (ToolResult, error) {
	runs, err := s.engine.Store.Runs(runCtx, s.run.Letter, s.run.Number)
	if err != nil {
		return ToolResult{}, fmt.Errorf("read the runs of %s: %w", factory.Ref(s.run.Letter, s.run.Number), err)
	}
	unreported, err := s.engine.unreportedHold(runCtx, runs, func(r factory.Run) bool {
		return isMergeStateHold(r, s.station.Name) || isOutOfDateHold(r, s.station.Name)
	})
	if err != nil {
		return ToolResult{}, err
	}
	if unreported {
		reason := fmt.Sprintf("GitHub never reported whether pull request #%d can merge, though merge asked it again "+
			"for %d minutes", number, int(mergeStateWaitLimit.Minutes()))
		box, ok := s.engine.finishBox(s.run.ID)
		if !ok || !box.fail(reason) {
			return runEnded, nil
		}
		return refused(reason + ", so the run has failed and nothing was merged. Stop now: end your turn without " +
			"another tool call."), nil
	}
	return s.holdUntilSettled(ctx, fmt.Sprintf("GitHub has not yet worked out whether pull request #%d can merge",
		number), mergeStateHoldShort), nil
}

// outOfDateHoldShort is the finish short of a run held after GitHub refused the merge because the head branch is not
// up to date. It waits as a merge-state hold does, and is told apart so that such refusals in a row are bounded.
const outOfDateHoldShort = "waits for merge state after refusal"

func isOutOfDateHold(r factory.Run, station string) bool {
	return r.Station == station && r.Status == factory.RunDone && r.Finish.Short == outOfDateHoldShort
}

// maxOutOfDateRefusals is how many merges in a row GitHub may refuse as not up to date before merge_pr fails the run,
// so a merge state GitHub keeps reporting as clean does not start agent runs forever.
const maxOutOfDateRefusals = 3

// holdAfterOutOfDate holds the work item until GitHub has worked out whether PR number, whose merge it just refused as
// not up to date, can merge, or fails the run when it refused the last maxOutOfDateRefusals merges in a row too.
func (s ToolSet) holdAfterOutOfDate(ctx context.Context, number int) (ToolResult, error) {
	// ctx may be merge_pr's spent time budget; this local read must still run.
	refusals, err := s.holdsInARow(context.WithoutCancel(ctx), isOutOfDateHold, isMergeStateHold, isChecksHold)
	if err != nil {
		return ToolResult{}, err
	}
	if refusals >= maxOutOfDateRefusals {
		reason := fmt.Sprintf("GitHub refused to merge pull request #%d as not up to date with its base %d times in "+
			"a row, though it then reported it could merge", number, refusals+1)
		box, ok := s.engine.finishBox(s.run.ID)
		if !ok || !box.fail(reason) {
			return runEnded, nil
		}
		return refused(reason + ", so the run has failed and nothing was merged. Stop now: end your turn without " +
			"another tool call."), nil
	}
	return s.holdUntilSettled(ctx, fmt.Sprintf("GitHub refused to merge pull request #%d as its branch is not up to "+
		"date with its base; merge_pr reads it afresh once GitHub has worked out whether it can merge", number),
		outOfDateHoldShort), nil
}

// unreportedHold reports whether the latest ended main-line run among runs is a hold that isHold accepts whose wait
// settled because GitHub never reported what it waited for, rather than because GitHub answered.
func (r *Engine) unreportedHold(ctx context.Context, runs []factory.Run, isHold func(factory.Run) bool) (bool, error) {
	for _, prev := range slices.Backward(runs) {
		if prev.SpawnedBy != nil || prev.EndedAt.IsZero() {
			continue
		}
		if !isHold(prev) {
			return false, nil
		}
		entries, err := r.Store.RunEntries(ctx, prev.ID)
		if err != nil {
			return false, fmt.Errorf("read the entries of run %d: %w", prev.ID, err)
		}
		for _, e := range slices.Backward(entries) {
			if e.Kind != factory.KindEvent {
				continue
			}
			var data factory.EventData
			if err := json.Unmarshal(e.Data, &data); err != nil {
				return false, fmt.Errorf("read the event of run %d: %w", prev.ID, err)
			}
			return data.Unreported, nil
		}
		return false, nil
	}
	return false, nil
}

func isMergeStateHold(r factory.Run, station string) bool {
	return r.Station == station && r.Status == factory.RunDone && r.Finish.Short == mergeStateHoldShort
}

// checksHoldShort is the finish short of a run held until the PR's checks are done.
const checksHoldShort = "waits for GitHub"

func isChecksHold(r factory.Run, station string) bool {
	return r.Station == station && r.Status == factory.RunDone && r.Finish.Short == checksHoldShort
}

// withHandoff is summary followed by the summary the run was handed, so the agent that runs after a hold back at the
// station still gets what the earlier agents recorded, such as a pixel-diff result the merge station requires.
func (s ToolSet) withHandoff(ctx context.Context, summary string) string {
	// ctx may be merge_pr's spent time budget; this local read must still run.
	earlier, err := s.engine.Store.EarlierAgents(context.WithoutCancel(ctx), s.run.Letter, s.run.Number)
	if err != nil {
		s.engine.Logger.Error("read the handoff to keep across a hold", "work_item",
			factory.Ref(s.run.Letter, s.run.Number), "err", err)
		return summary
	}
	h, ok := newHandoff(earlier)
	if !ok {
		return summary
	}
	return summary + "\n\nHanded on from " + h.From + ":\n" + nextLine.ReplaceAllString(h.Text, "")
}

// holdExit is the outcome and station a work item held for a hand merge at station moves to once merged: its one
// exit, its exit to End, its sole outcome, or else the station itself, where a new run finds the PR merged and picks.
func holdExit(station factory.Station) (outcome, next string) {
	if station.Next.Station != "" {
		return "", station.Next.Station
	}
	keys := slices.Sorted(maps.Keys(station.Next.Outcomes))
	for _, key := range keys {
		if station.Next.Outcomes[key] == factory.End {
			return key, factory.End
		}
	}
	if len(keys) == 1 {
		return keys[0], station.Next.Outcomes[keys[0]]
	}
	return "", station.Name
}

// mergeBlocker is why GitHub would not merge pr now, or "" when nothing stands in the way.
// Recreates domain/merge/MergeReadiness.kt of the old engine at 723c29a5.
func mergeBlocker(pr github.PullRequest) string {
	switch {
	case pr.State != "open":
		return fmt.Sprintf("it is %s, not open", pr.State)
	case pr.Draft:
		return "it is still a draft"
	case hasConflicts(pr):
		return "it has conflicts with its base"
	case pr.Mergeable == nil:
		return "GitHub has not said yet whether it can merge"
	case pr.HeadSHA == "":
		return "GitHub gave no head commit to pin the merge to"
	}
	return ""
}

// hasConflicts reports whether GitHub says pr conflicts with its base; unknown mergeability is no conflict.
func hasConflicts(pr github.PullRequest) bool {
	return (pr.Mergeable != nil && !*pr.Mergeable) || pr.MergeableState == "dirty"
}

// repoSettings are the run's repo's settings from repo.yaml on the default branch, with why the factory may not merge
// its pull requests, "" when it may, or the error that kept them from being read. They are read on every call, never
// from a pull request's branch, so a PR cannot change them.
func (s ToolSet) repoSettings(ctx context.Context) (settings repoyaml.Settings, why string, err error) {
	repo := s.run.Repo
	if !s.engine.mayMerge(repo) {
		return settings, "the server's may_merge does not list " + repo, nil
	}
	reqCtx := s.githubCtx(ctx)
	base, err := s.pulls().DefaultBranch(reqCtx, repo)
	if err != nil {
		return settings, "", err
	}
	reqCtx = s.githubCtx(ctx)
	content, found, err := s.pulls().FileAt(reqCtx, repo, repoyaml.Path, base)
	if err != nil {
		return settings, "", err
	}
	if !found {
		return settings, fmt.Sprintf("%s has no %s on %s to say merge: %s", repo, repoyaml.Path, base,
			repoyaml.MergeFactory), nil
	}
	settings, err = repoyaml.Parse(repo, []byte(content))
	if err != nil {
		return settings, "", err
	}
	if settings.Merge != repoyaml.MergeFactory {
		return settings, fmt.Sprintf("the %s of %s on %s says merge: %s", repoyaml.Path, repo, base, settings.Merge), nil
	}
	return settings, "", nil
}

// DefaultGitHubRequestTimeout is how long each GitHub request merge_pr makes may take, well under the station's tool
// limit, so a request that hangs ends in an answer.
const DefaultGitHubRequestTimeout = 20 * time.Second

func (s ToolSet) githubTimeout() time.Duration {
	return cmp.Or(s.engine.GitHubRequestTimeout, DefaultGitHubRequestTimeout)
}

// githubCtx is ctx under which each HTTP exchange of a GitHub request, a page included, gets the request timeout.
func (s ToolSet) githubCtx(ctx context.Context) context.Context {
	if s.engine.exchangeTimeout != nil {
		return s.engine.exchangeTimeout(ctx, s.githubTimeout())
	}
	return github.WithExchangeTimeout(ctx, s.githubTimeout())
}

// timedOut reports whether err is a GitHub request's own timeout, not the end of the run's ctx.
func (s ToolSet) timedOut(ctx context.Context, err error) bool {
	return errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil
}

// outcomeUnknown reports whether err is a write whose answer was lost after it went out, so GitHub may have done it.
func outcomeUnknown(err error) bool {
	var unknown interface{ OutcomeUnknown() bool }
	return errors.As(err, &unknown) && unknown.OutcomeUnknown()
}

// mergeNotAllowed reports whether err is the gateway refusing a merge its own settings do not allow, unasked of GitHub.
func mergeNotAllowed(err error) bool {
	var refused interface{ MergeNotAllowed() bool }
	return errors.As(err, &refused) && refused.MergeNotAllowed()
}

// noAnswer is the refusal for a read of what that got no answer before its timeout; no merge was asked yet.
func (s ToolSet) noAnswer(what string) string {
	return fmt.Sprintf("merge_pr could not read GitHub: the request for %s got no answer within %s; nothing was "+
		"merged. Call merge_pr again", what, s.githubTimeout())
}

func (s ToolSet) mergePRLimit() time.Duration {
	return cmp.Or(s.engine.MergePRLimit, DefaultMergePRLimit)
}

// spent reports whether ctx ended at merge_pr's time budget, not because the run stopped.
func spent(ctx context.Context) bool {
	return errors.Is(context.Cause(ctx), errBudgetSpent)
}

// outOfTime is the refusal for a read of what cut short by merge_pr's time budget; no merge was asked yet.
func (s ToolSet) outOfTime(what string) string {
	return fmt.Sprintf("merge_pr ran out of its %s while reading %s; nothing was merged. Call merge_pr again",
		s.mergePRLimit(), what)
}

// readFailed answers err from a GitHub read of what before any merge: outOfTime when the time budget ran out, ctx's
// error once the run stopped, noAnswer when the request timed out, otherwise prefix and the error's first line.
func (s ToolSet) readFailed(ctx context.Context, err error, what, prefix string) (ToolResult, error) {
	if spent(ctx) {
		return mergeRefused(s.outOfTime(what)), nil
	}
	if ctx.Err() != nil {
		return ToolResult{}, ctx.Err()
	}
	if s.timedOut(ctx, err) {
		return mergeRefused(s.noAnswer(what)), nil
	}
	return mergeRefused(prefix + ": " + commandoutput.FirstLine(err.Error(), err)), nil
}

// mayMerge reports whether MayMerge lists repo, matched case-insensitively as GitHub matches repository names.
func (r *Engine) mayMerge(repo string) bool {
	for _, listed := range r.MayMerge {
		if strings.EqualFold(listed, repo) {
			return true
		}
	}
	return false
}

func mergeRefused(why string) ToolResult {
	return refused(why + ". Do not work around this.")
}
