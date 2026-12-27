package run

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

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/repoyaml"
	"github.com/schematicx/schematicx/internal/workitem"
)

// Recreates FactoryTools.mergePr and RepoPolicies.policyFor of the old engine at 723c29a5, plus a new check gate.

const mergePRName = "merge_pr"

var mergePRTool = mcpTool{
	name:   mergePRName,
	listed: true,
	info: func(definition.Station) ToolInfo {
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
	number, _, err := s.runner.Store.PullRequest(runCtx, s.run.ID)
	if err != nil {
		return ToolResult{}, err
	}
	if number == 0 {
		return mergeRefused("the work item has no pull request, so there is nothing to merge"), nil
	}
	if s.runner.Pulls == nil {
		return mergeRefused("merge_pr cannot reach GitHub: no GitHub client is set up"), nil
	}
	reqCtx := s.githubCtx(ctx)
	pr, err := s.runner.Pulls.PullRequest(reqCtx, s.run.Repo, number)
	if errors.Is(err, github.ErrNoSuchPullRequest) {
		return mergeRefused(fmt.Sprintf("pull request #%d does not exist", number)), nil
	}
	if err != nil {
		return s.readFailed(ctx, err, fmt.Sprintf("pull request #%d", number), "merge_pr could not read GitHub")
	}
	if !isWorkItemBranch(pr.HeadRef, workitem.Ref(s.run.Letter, s.run.Number)) {
		return mergeRefused(fmt.Sprintf("pull request #%d is on branch %s, not this work item's branch; the factory "+
			"merges only the work item's own pull request", number, pr.HeadRef)), nil
	}
	if err := s.runner.Store.SetPullRequestDetails(runCtx, s.run.ID, pr.Title, pr.Additions, pr.Deletions); err != nil {
		return ToolResult{}, err
	}
	ref := workitem.Ref(s.run.Letter, s.run.Number)
	log := s.runner.Logger.With("work_item", ref, "pr", number)
	s.runner.recordReviews(s.githubCtx(ctx), runCtx, s.run.ID, s.run.Repo, pr, false, log)
	s.runner.Events.Changed(ref)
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
	files, err := s.runner.Pulls.PullRequestFiles(reqCtx, s.run.Repo, number)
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
	if mergeStateUnknown(pr) {
		return s.holdForMergeState(ctx, runCtx, number)
	}
	if blocker := mergeBlocker(pr); blocker != "" {
		return mergeRefused(fmt.Sprintf("pull request #%d cannot be merged now: %s", number, blocker)), nil
	}
	if failure, failed, err := s.failIfUpdateUnreported(runCtx, number); failed || err != nil {
		return failure, err
	}
	if behind(pr) {
		return s.updateBranch(ctx, number, pr.HeadSHA, pr)
	}
	required, err := s.requiresApproval(runCtx, settings)
	if err != nil {
		return ToolResult{}, err
	}
	// approvalWanted says why a person still has to approve, "" when no approval is wanted or it is given.
	var approvalWanted string
	if required {
		reqCtx := s.githubCtx(ctx)
		reviews, err := s.runner.Pulls.Reviews(reqCtx, s.run.Repo, number)
		if err != nil {
			return s.readFailed(ctx, err, fmt.Sprintf("the reviews of pull request #%d", number),
				"merge_pr could not read the pull request's reviews")
		}
		var trust *github.Trust
		if s.runner.Trust != nil {
			reqCtx = s.githubCtx(ctx)
			trust = s.runner.Trust.Resolved(reqCtx)
		}
		// An unknown login counts nobody as the factory itself, so a listed token owner's own approval or marked answer
		// would count as a reviewer's.
		if trust.TokenLogin() == "" {
			return mergeRefused(fmt.Sprintf("the token's own login could not be read, so an approval of pull request "+
				"#%d cannot be told apart from the factory's own; nothing was merged. Call merge_pr again", number)), nil
		}
		// ctx may be merge_pr's spent time budget; this local read must still run.
		updatedFrom, err := s.factoryUpdatesTo(context.WithoutCancel(ctx), pr.HeadSHA)
		if err != nil {
			return ToolResult{}, err
		}
		verdict := verdictOf(reviews, pr.HeadSHA, updatedFrom, s.runner.personApproves(trust), trust.TokenLogin())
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
	case hold.waitFor == WaitPRSettled:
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
	item, err := s.runner.Store.WorkItem(ctx, s.run.Letter, s.run.Number)
	if err != nil {
		return false, err
	}
	if approval := originApproval(*s.runner.Definition.Current(), item.Origin); approval != "" {
		return approval != repoyaml.ReviewNone, nil
	}
	return settings.Review == repoyaml.ReviewPersonApproval, nil
}

// originApproval is the approval setting of origin's create_issue tool, "" when there is no origin, no such station or
// no setting.
func originApproval(def definition.Definition, origin *workitem.Origin) string {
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
	delay := s.runner.MergeRetryDelay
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
		answer, err := s.runner.Pulls.MergePullRequest(reqCtx, s.run.Repo, number, head)
		// GitHub's answer that it merged holds even when the budget ran out as it arrived.
		if err == nil && answer.Merged {
			s.recordMergedReviews(ctx, number)
			return merged(number), nil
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
		if err != nil {
			return mergeRefused(fmt.Sprintf("pull request #%d was not merged: merge_pr could not reach GitHub: %s",
				number, firstLine(err.Error(), err))), nil
		}
		if answer.Status >= http.StatusInternalServerError {
			return s.mergeUnanswered(ctx, number, fmt.Sprintf("GitHub answered the merge with %d %s", answer.Status,
				strings.TrimSuffix(answer.Message, ".")))
		}
		if headOutOfDate(answer) {
			fresh, err := s.runner.Pulls.PullRequest(s.githubCtx(ctx), s.run.Repo, number)
			if err != nil {
				fresh = github.PullRequest{}
			}
			return s.updateBranch(ctx, number, head, fresh)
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
	pr, err := s.runner.Pulls.PullRequest(s.githubCtx(ctx), s.run.Repo, number)
	if err != nil {
		s.runner.Logger.Error("read the merged PR for its reviewers at the merge", "work_item",
			workitem.Ref(s.run.Letter, s.run.Number), "pr", number, "err", err)
		return
	}
	// GitHub may still call the PR open just after it answered the merge.
	pr.Merged = true
	s.recordFinalReviews(ctx, pr)
}

// recordFinalReviews stores the reviewers of the merged pr, which later reads keep. The store write outlives ctx's
// budget, as the merge has happened.
func (s ToolSet) recordFinalReviews(ctx context.Context, pr github.PullRequest) {
	ref := workitem.Ref(s.run.Letter, s.run.Number)
	log := s.runner.Logger.With("work_item", ref, "pr", pr.Number)
	if s.runner.recordReviews(s.githubCtx(ctx), context.WithoutCancel(ctx), s.run.ID, s.run.Repo, pr, true, log) {
		s.runner.Events.Changed(ref)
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
	pr, err := s.runner.Pulls.PullRequest(reqCtx, s.run.Repo, number)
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
		why := firstLine(err.Error(), err)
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
func IsReview(st definition.Station, r Run) bool {
	return st.IsReviewStation() && (r.SpawnedBy != nil || !st.Merges())
}

// LatestReview is the done run among runs, spawned or on the main line, that isReview accepts and that ended last, and
// false when there is none. An older review that saw a later head does not count.
// Recreates RunQueries.reviewedHead of the old engine at 723c29a5.
func LatestReview(runs []Run, isReview func(r Run) bool) (Run, bool) {
	var latest *Run
	for i, r := range runs {
		if r.Status != Done || (latest != nil && r.EndedAt.Before(latest.EndedAt)) {
			continue
		}
		if isReview(r) {
			latest = &runs[i]
		}
	}
	if latest == nil {
		return Run{}, false
	}
	return *latest, true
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
	box, ok := s.runner.finishBox(s.run.ID)
	if !ok {
		return runEnded
	}
	outcome, next := holdExit(s.station)
	f := Finish{
		Summary: withNextLine(why+".", next), Short: "waits for a person to merge", Outcome: outcome, Next: next,
		HoldFor: WaitPRMerged,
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
	box, ok := s.runner.finishBox(s.run.ID)
	if !ok {
		return runEnded
	}
	f := Finish{
		Summary: withNextLine(s.withHandoff(ctx, why+"; it merges once a person approves it on GitHub."), s.station.Name),
		Short:   "waits for a person's approval", Next: s.station.Name, HoldFor: WaitPersonApproval,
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
	box, ok := s.runner.finishBox(s.run.ID)
	if !ok {
		return runEnded
	}
	f := Finish{
		Summary: withNextLine(s.withHandoff(ctx, why+"; merge runs again once GitHub has finished."), s.station.Name),
		Short:   short, Next: s.station.Name, HoldFor: WaitPRSettled,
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
	runs, err := s.runner.Store.Runs(runCtx, s.run.Letter, s.run.Number)
	if err != nil {
		return ToolResult{}, fmt.Errorf("read the runs of %s: %w", workitem.Ref(s.run.Letter, s.run.Number), err)
	}
	unreported, err := s.runner.unreportedHold(runCtx, runs, func(r Run) bool { return isMergeStateHold(r, s.station.Name) })
	if err != nil {
		return ToolResult{}, err
	}
	if unreported {
		reason := fmt.Sprintf("GitHub never reported whether pull request #%d can merge, though merge asked it again "+
			"for %d minutes", number, int(mergeStateWaitLimit.Minutes()))
		box, ok := s.runner.finishBox(s.run.ID)
		if !ok || !box.fail(reason) {
			return runEnded, nil
		}
		return refused(reason + ", so the run has failed and nothing was merged. Stop now: end your turn without " +
			"another tool call."), nil
	}
	return s.holdUntilSettled(ctx, fmt.Sprintf("GitHub has not yet worked out whether pull request #%d can merge",
		number), mergeStateHoldShort), nil
}

// unreportedHold reports whether the latest ended main-line run among runs is a hold that isHold accepts whose wait
// settled because GitHub never reported what it waited for, rather than because GitHub answered.
func (r *Runner) unreportedHold(ctx context.Context, runs []Run, isHold func(Run) bool) (bool, error) {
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
			if e.Kind != KindEvent {
				continue
			}
			var data EventData
			if err := json.Unmarshal(e.Data, &data); err != nil {
				return false, fmt.Errorf("read the event of run %d: %w", prev.ID, err)
			}
			return data.Unreported, nil
		}
		return false, nil
	}
	return false, nil
}

func isMergeStateHold(r Run, station string) bool {
	return r.Station == station && r.Status == Done && r.Finish.Short == mergeStateHoldShort
}

// checksHoldShort is the finish short of a run held until the PR's checks are done.
const checksHoldShort = "waits for GitHub"

func isChecksHold(r Run, station string) bool {
	return r.Station == station && r.Status == Done && r.Finish.Short == checksHoldShort
}

// branchUpdateHoldShort is the finish short of a run held after merge_pr updated a behind PR's branch, which tells
// those holds apart from the others: their wait judges the new head, not the one merge_pr read.
const branchUpdateHoldShort = "waits for checks after update"

func isBranchUpdateHold(r Run, station string) bool {
	return r.Station == station && r.Status == Done && r.Finish.Short == branchUpdateHoldShort
}

// behind reports whether GitHub says pr's branch lacks commits of its base, which a base branch protection that wants
// branches up to date before merging refuses to merge.
func behind(pr github.PullRequest) bool {
	return pr.MergeableState == "behind"
}

// maxBranchUpdates is how many branch updates in a row merge_pr asks at a station before it fails the run instead, so
// a base that keeps moving while the checks run does not hold the work item forever.
const maxBranchUpdates = 3

// updateBranch asks GitHub to bring PR number's branch up to date with its base, pinned to head, records head as the
// one updated from, with the base and tree of pr's test merge when that merges head, and holds the work item until GitHub has finished with the new head; merge_pr then runs again.
// A push that came in after head was read makes GitHub refuse the pinned update, and the work item is held for the
// checks on the pushed head instead; a conflict with the base is refused as mergeBlocker words it.
func (s ToolSet) updateBranch(ctx context.Context, number int, head string, pr github.PullRequest) (ToolResult, error) {
	// ctx may be merge_pr's spent time budget; this local read must still run.
	updates, err := s.branchUpdatesInARow(context.WithoutCancel(ctx))
	if err != nil {
		return ToolResult{}, err
	}
	if updates >= maxBranchUpdates {
		reason := fmt.Sprintf("the base of pull request #%d moved %d times in a row while the checks ran on its "+
			"updated branch, so merge_pr does not update it again", number, updates)
		box, ok := s.runner.finishBox(s.run.ID)
		if !ok || !box.fail(reason) {
			return runEnded, nil
		}
		return refused(reason + "; the run has failed and nothing was merged. Stop now: end your turn without " +
			"another tool call."), nil
	}
	base, tree := s.testMerge(ctx, head, pr)
	answer, err := s.runner.Pulls.UpdatePullRequestBranch(s.githubCtx(ctx), s.run.Repo, number, head)
	switch {
	case err != nil && ctx.Err() != nil && !spent(ctx):
		return ToolResult{}, ctx.Err()
	case err != nil && (spent(ctx) || s.timedOut(ctx, err)):
		return mergeRefused(fmt.Sprintf("pull request #%d was not updated: GitHub gave no answer to the update of "+
			"its branch within %s; nothing was merged. Call merge_pr again, which reads the PR first", number,
			s.githubTimeout())), nil
	case err != nil:
		return mergeRefused(fmt.Sprintf("pull request #%d was not updated: merge_pr could not ask GitHub to update "+
			"its branch: %s; nothing was merged. Call merge_pr again, which reads the PR first", number,
			firstLine(err.Error(), err))), nil
	case updateRaced(answer):
		return s.holdForPushedHead(ctx, number), nil
	case updateConflicts(answer):
		return mergeRefused(fmt.Sprintf("pull request #%d cannot be merged now: it has conflicts with its base",
			number)), nil
	case answer.Status != http.StatusAccepted:
		return mergeRefused(fmt.Sprintf("pull request #%d was not updated: GitHub refused the update: %d %s; "+
			"nothing was merged", number, answer.Status, strings.TrimSuffix(answer.Message, "."))), nil
	}
	at := s.runner.now()
	entry, err := NewEntry(KindEvent, EventData{
		Event: EventBranchUpdated, PR: number, Head: head, Base: base, Tree: tree, At: formatTime(at),
	}, at)
	if err != nil {
		return ToolResult{}, fmt.Errorf("record the branch update of PR #%d of run %d: %w", number, s.run.ID, err)
	}
	// GitHub is updating the branch, so the record must reach the store even when merge_pr's budget ran out meanwhile.
	ref := workitem.Ref(s.run.Letter, s.run.Number)
	if err := s.runner.addRunEntry(context.WithoutCancel(ctx), s.run.ID, ref, entry, s.run.spawnAgent()); err != nil {
		return ToolResult{}, fmt.Errorf("record the branch update of PR #%d of run %d: %w", number, s.run.ID, err)
	}
	return s.holdUntilSettled(ctx, fmt.Sprintf("pull request #%d was behind its base, so merge_pr had GitHub update "+
		"its branch; the checks on the new head have to finish first", number), branchUpdateHoldShort), nil
}

// testMerge is the base commit and the tree of GitHub's test merge of head with pr's base, both "" when pr has no
// test merge of head with its current base or it cannot be read. GitHub makes the test merge itself, so its tree is
// what a clean merge of the two holds, whoever pushes to the branch.
func (s ToolSet) testMerge(ctx context.Context, head string, pr github.PullRequest) (base, tree string) {
	if pr.HeadSHA != head || pr.MergeCommitSHA == "" {
		return "", ""
	}
	parents, err := s.runner.Pulls.CommitParents(s.githubCtx(ctx), s.run.Repo, pr.MergeCommitSHA)
	if err != nil || len(parents) != 2 || !slices.Contains(parents, head) {
		return "", ""
	}
	base = parents[0]
	if base == head {
		base = parents[1]
	}
	if base != pr.BaseSHA {
		return "", ""
	}
	tree, err = s.runner.Pulls.CommitTree(s.githubCtx(ctx), s.run.Repo, pr.MergeCommitSHA)
	if err != nil {
		return "", ""
	}
	return base, tree
}

// updateRaced reports whether GitHub refused a branch update because the PR's head is no longer the one it was pinned
// to: a push came in, which GitHub left as it was.
func updateRaced(answer github.UpdateAnswer) bool {
	return answer.Status == http.StatusUnprocessableEntity && strings.Contains(strings.ToLower(answer.Message),
		"expected head sha")
}

// updateConflicts reports whether GitHub refused a branch update because the base does not merge into the head.
func updateConflicts(answer github.UpdateAnswer) bool {
	return answer.Status == http.StatusUnprocessableEntity && strings.Contains(strings.ToLower(answer.Message),
		"merge conflict")
}

// holdForPushedHead holds the work item for the checks on the head a push moved PR number to before merge_pr's update
// of it, so the next merge_pr judges every gate on that head; a PR that now conflicts is refused for the conflict.
func (s ToolSet) holdForPushedHead(ctx context.Context, number int) ToolResult {
	pushed := "a new commit"
	pr, err := s.runner.Pulls.PullRequest(s.githubCtx(ctx), s.run.Repo, number)
	if err == nil {
		if hasConflicts(pr) {
			return mergeRefused(fmt.Sprintf("pull request #%d cannot be merged now: it has conflicts with its base",
				number))
		}
		pushed = pr.HeadSHA
	}
	return s.holdUntilSettled(ctx, fmt.Sprintf("a push moved pull request #%d's head to %s before merge_pr could "+
		"update its branch, so GitHub did not update it; the checks on that head have to finish first", number,
		pushed), pushedHeadHoldShort)
}

// pushedHeadHoldShort is the finish short of a run held after a push raced merge_pr's update of a behind PR's branch,
// whose wait, like an update hold's, waits for GitHub to register the checks on the pushed head.
const pushedHeadHoldShort = "waits for checks on pushed head"

func isPushedHeadHold(r Run, station string) bool {
	return r.Station == station && r.Status == Done && r.Finish.Short == pushedHeadHoldShort
}

// branchUpdatesInARow is how many of the latest ended main-line runs of the work item, counted back from the newest,
// are holds after a branch update at this station, passing over holds for the merge state; any other run, such as one
// at the station before, ends the count.
func (s ToolSet) branchUpdatesInARow(ctx context.Context) (int, error) {
	runs, err := s.runner.Store.Runs(ctx, s.run.Letter, s.run.Number)
	if err != nil {
		return 0, fmt.Errorf("read the runs of %s: %w", workitem.Ref(s.run.Letter, s.run.Number), err)
	}
	n := 0
	for _, prev := range slices.Backward(runs) {
		// GitHub often reports the mergeability as unknown after the base moves, and a check can register after an
		// update hold settled, so such holds keep the count.
		if prev.SpawnedBy != nil || prev.EndedAt.IsZero() || isMergeStateHold(prev, s.station.Name) ||
			isChecksHold(prev, s.station.Name) {
			continue
		}
		if !isBranchUpdateHold(prev, s.station.Name) {
			break
		}
		n++
	}
	return n, nil
}

// factoryUpdatesTo is the heads that a chain of the factory's own branch updates at this station led from to head,
// latest first: each hold after an update records the head it updated from and, once settled, the head it made. A
// commit anyone else pushed is no update's result, so it ends the chain.
func (s ToolSet) factoryUpdatesTo(ctx context.Context, head string) ([]string, error) {
	runs, err := s.runner.Store.Runs(ctx, s.run.Letter, s.run.Number)
	if err != nil {
		return nil, fmt.Errorf("read the runs of %s: %w", workitem.Ref(s.run.Letter, s.run.Number), err)
	}
	fromOf := map[string]string{}
	for _, r := range runs {
		if !isBranchUpdateHold(r, s.station.Name) {
			continue
		}
		update, made, err := s.runner.branchUpdate(ctx, r.ID)
		if err != nil {
			return nil, err
		}
		from := update.Head
		if from != "" && made != "" && made != from {
			fromOf[made] = from
		}
	}
	var chain []string
	for from, ok := fromOf[head]; ok && !slices.Contains(chain, from); from, ok = fromOf[from] {
		chain = append(chain, from)
	}
	return chain, nil
}

// failIfUpdateUnreported fails the run, failed set, when the hold just before it, after a branch update of PR number
// or a push that raced one, settled because GitHub never started the checks on the new head in time, so a head nobody
// checked never merges.
func (s ToolSet) failIfUpdateUnreported(ctx context.Context, number int) (answer ToolResult, failed bool, err error) {
	runs, err := s.runner.Store.Runs(ctx, s.run.Letter, s.run.Number)
	if err != nil {
		return ToolResult{}, false, fmt.Errorf("read the runs of %s: %w", workitem.Ref(s.run.Letter, s.run.Number), err)
	}
	reason := ""
	for what, isHold := range map[string]func(Run, string) bool{
		"updated branch": isBranchUpdateHold, "pushed head": isPushedHeadHold,
	} {
		unreported, err := s.runner.unreportedHold(ctx, runs, func(r Run) bool { return isHold(r, s.station.Name) })
		if err != nil {
			return ToolResult{}, false, err
		}
		if unreported {
			reason = fmt.Sprintf("GitHub never ran the checks on the %s of pull request #%d within %d minutes", what,
				number, int(mergeStateWaitLimit.Minutes()))
		}
	}
	if reason == "" {
		return ToolResult{}, false, nil
	}
	box, ok := s.runner.finishBox(s.run.ID)
	if !ok || !box.fail(reason) {
		return runEnded, true, nil
	}
	return refused(reason + ", so the run has failed and nothing was merged. Stop now: end your turn without " +
		"another tool call."), true, nil
}

// withHandoff is summary followed by the summary the run was handed, so the agent that runs after a hold back at the
// station still gets what the earlier agents recorded, such as a pixel-diff result the merge station requires.
func (s ToolSet) withHandoff(ctx context.Context, summary string) string {
	// ctx may be merge_pr's spent time budget; this local read must still run.
	earlier, err := s.runner.Store.EarlierAgents(context.WithoutCancel(ctx), s.run.Letter, s.run.Number)
	if err != nil {
		s.runner.Logger.Error("read the handoff to keep across a hold", "work_item",
			workitem.Ref(s.run.Letter, s.run.Number), "err", err)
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
func holdExit(station definition.Station) (outcome, next string) {
	if station.Next.Station != "" {
		return "", station.Next.Station
	}
	keys := slices.Sorted(maps.Keys(station.Next.Outcomes))
	for _, key := range keys {
		if station.Next.Outcomes[key] == End {
			return key, End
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

// isWorkItemBranch reports whether branch is the work item ref's own branch: its prefix, and not a spawn's.
func isWorkItemBranch(branch, ref string) bool {
	slug, ok := strings.CutPrefix(branch, branchPrefix(ref))
	return ok && slug != "" && !spawnSlug.MatchString(slug)
}

// repoSettings are the run's repo's settings from repo.yaml on the default branch, with why the factory may not merge
// its pull requests, "" when it may, or the error that kept them from being read. They are read on every call, never
// from a pull request's branch, so a PR cannot change them.
func (s ToolSet) repoSettings(ctx context.Context) (settings repoyaml.Settings, why string, err error) {
	repo := s.run.Repo
	if !s.runner.mayMerge(repo) {
		return settings, "the server's may_merge does not list " + repo, nil
	}
	reqCtx := s.githubCtx(ctx)
	base, err := s.runner.Pulls.DefaultBranch(reqCtx, repo)
	if err != nil {
		return settings, "", err
	}
	reqCtx = s.githubCtx(ctx)
	content, found, err := s.runner.Pulls.FileAt(reqCtx, repo, repoyaml.Path, base)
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
	return cmp.Or(s.runner.GitHubRequestTimeout, DefaultGitHubRequestTimeout)
}

// githubCtx is ctx under which each HTTP exchange of a GitHub request, a page included, gets the request timeout.
func (s ToolSet) githubCtx(ctx context.Context) context.Context {
	return github.WithExchangeTimeout(ctx, s.githubTimeout())
}

// timedOut reports whether err is a GitHub request's own timeout, not the end of the run's ctx.
func (s ToolSet) timedOut(ctx context.Context, err error) bool {
	return errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil
}

// noAnswer is the refusal for a read of what that got no answer before its timeout; no merge was asked yet.
func (s ToolSet) noAnswer(what string) string {
	return fmt.Sprintf("merge_pr could not read GitHub: the request for %s got no answer within %s; nothing was "+
		"merged. Call merge_pr again", what, s.githubTimeout())
}

func (s ToolSet) mergePRLimit() time.Duration {
	return cmp.Or(s.runner.MergePRLimit, DefaultMergePRLimit)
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
	return mergeRefused(prefix + ": " + firstLine(err.Error(), err)), nil
}

// mayMerge reports whether MayMerge lists repo, matched case-insensitively as GitHub matches repository names.
func (r *Runner) mayMerge(repo string) bool {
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
