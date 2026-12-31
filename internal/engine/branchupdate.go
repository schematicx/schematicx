package engine

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// branchUpdateHoldShort is the finish short of a run held after merge_pr updated a behind PR's branch, which tells
// those holds apart from the others: their wait judges the new head, not the one merge_pr read.
const branchUpdateHoldShort = "waits for checks after update"

func isBranchUpdateHold(r factory.Run, station string) bool {
	return r.Station == station && r.Status == factory.RunDone && r.Finish.Short == branchUpdateHoldShort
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
// one updated from, and holds the work item until GitHub has finished with the new head; merge_pr then runs again.
// A push that came in after head was read makes GitHub refuse the pinned update, and the work item is held for the
// checks on the pushed head instead; a conflict with the base is refused as mergeBlocker words it.
func (s ToolSet) updateBranch(ctx context.Context, number int, head string) (ToolResult, error) {
	// A spawned run is never held for the checks an update starts, so an update would leave a branch no merge follows.
	if s.run.Spawner != nil {
		return mergeRefused(fmt.Sprintf("pull request #%d is behind its base, and the checks on an updated head would "+
			"have to finish first; nothing was merged. A spawned run is not held until they finish, so merge_pr does "+
			"not update the branch for it", number)), nil
	}
	// ctx may be merge_pr's spent time budget; this local read must still run.
	updates, err := s.branchUpdatesInARow(context.WithoutCancel(ctx))
	if err != nil {
		return ToolResult{}, err
	}
	if updates >= maxBranchUpdates {
		reason := fmt.Sprintf("the base of pull request #%d moved %d times in a row while the checks ran on its "+
			"updated branch, so merge_pr does not update it again", number, updates)
		box, ok := s.engine.finishBox(s.run.ID)
		if !ok || !box.fail(reason) {
			return runEnded, nil
		}
		return refused(reason + "; the run has failed and nothing was merged. Stop now: end your turn without " +
			"another tool call."), nil
	}
	answer, err := s.pulls().UpdatePullRequestBranch(s.githubCtx(ctx), s.run.Repo, number, head)
	switch {
	case err != nil && ctx.Err() != nil && !spent(ctx):
		return ToolResult{}, ctx.Err()
	case err != nil && spent(ctx):
		return s.updateOutOfTime(number, "GitHub gave no answer to the update of its branch"), nil
	case err != nil && s.timedOut(ctx, err):
		return s.updateUnanswered(ctx, number, head, fmt.Sprintf("GitHub gave no answer to the update of its branch "+
			"within %s", s.githubTimeout()))
	case err != nil && outcomeUnknown(err):
		return s.updateUnanswered(ctx, number, head, "GitHub's answer to the update of its branch was lost")
	case err != nil:
		return mergeRefused(fmt.Sprintf("pull request #%d was not updated: merge_pr could not ask GitHub to update "+
			"its branch: %s; nothing was merged. Call merge_pr again, which reads the PR first", number,
			commandoutput.FirstLine(err.Error(), err))), nil
	case updateRaced(answer):
		return s.holdForPushedHead(ctx, number), nil
	case updateConflicts(answer):
		return mergeRefused(fmt.Sprintf("pull request #%d cannot be merged now: it has conflicts with its base",
			number)), nil
	case answer.Status != http.StatusAccepted:
		return mergeRefused(fmt.Sprintf("pull request #%d was not updated: GitHub refused the update: %d %s; "+
			"nothing was merged", number, answer.Status, strings.TrimSuffix(answer.Message, "."))), nil
	}
	return s.holdForUpdatedBranch(ctx, number, head)
}

// holdForUpdatedBranch records head as the one GitHub updated PR number's branch from and holds the work item until
// GitHub has finished with the new head.
func (s ToolSet) holdForUpdatedBranch(ctx context.Context, number int, head string) (ToolResult, error) {
	at := s.engine.now()
	entry, err := factory.NewEntry(factory.KindEvent, factory.EventData{
		Event: factory.EventBranchUpdated, PR: number, Head: head, At: formatTime(at),
	}, at)
	if err != nil {
		return ToolResult{}, fmt.Errorf("record the branch update of PR #%d of run %d: %w", number, s.run.ID, err)
	}
	// GitHub is updating the branch, so the record must reach the store even when merge_pr's budget ran out meanwhile.
	ref := factory.Ref(s.run.Letter, s.run.Number)
	if err := s.engine.addRunEntry(context.WithoutCancel(ctx), s.run.ID, ref, entry, stationRunAgent(s.run)); err != nil {
		return ToolResult{}, fmt.Errorf("record the branch update of PR #%d of run %d: %w", number, s.run.ID, err)
	}
	return s.holdUntilSettled(ctx, fmt.Sprintf("pull request #%d was behind its base, so merge_pr had GitHub update "+
		"its branch; the checks on the new head have to finish first", number), branchUpdateHoldShort), nil
}

// updateUnanswered answers an update of PR number's branch, pinned to head, that GitHub may have carried out, as
// noAnswer says why, by reading the PR: a head moved off head means GitHub updated the branch. GitHub updates it some
// time after taking the request, so an unmoved head is read again for some seconds before the update is refused.
func (s ToolSet) updateUnanswered(ctx context.Context, number int, head, noAnswer string) (ToolResult, error) {
	var pr github.PullRequest
	moved, err := github.LookFor(ctx, s.engine.LostAnswerDelay, func(ctx context.Context) (bool, error) {
		var err error
		pr, err = s.pulls().PullRequest(s.githubCtx(ctx), s.run.Repo, number)
		return err == nil && (pr.HeadSHA != head || hasConflicts(pr)), err
	})
	switch {
	case moved && hasConflicts(pr):
		return mergeRefused(fmt.Sprintf("pull request #%d cannot be merged now: it has conflicts with its base",
			number)), nil
	case moved:
		return s.holdForUpdatedBranch(ctx, number, head)
	case err == nil:
		return mergeRefused(fmt.Sprintf("pull request #%d may not be updated: %s, and its branch was still not "+
			"updated when read after it; nothing was merged. Call merge_pr again, which reads the PR first", number,
			noAnswer)), nil
	case spent(ctx):
		return s.updateOutOfTime(number, noAnswer), nil
	case ctx.Err() != nil:
		return ToolResult{}, ctx.Err()
	default:
		why := commandoutput.FirstLine(err.Error(), err)
		if s.timedOut(ctx, err) {
			why = fmt.Sprintf("the request for pull request #%d got no answer within %s", number, s.githubTimeout())
		}
		return mergeRefused(fmt.Sprintf("pull request #%d may be updated: %s, and the PR could not be read: %s; "+
			"nothing was merged. Call merge_pr again, which reads the PR first", number, noAnswer, why)), nil
	}
}

// updateOutOfTime is the refusal when merge_pr's time budget ran out before it knew whether GitHub updated the branch
// of PR number, as noAnswer says why.
func (s ToolSet) updateOutOfTime(number int, noAnswer string) ToolResult {
	return mergeRefused(fmt.Sprintf("pull request #%d may be updated: %s, and merge_pr ran out of its %s before it "+
		"could tell; nothing was merged. Call merge_pr again, which reads the PR first", number, noAnswer,
		s.mergePRLimit()))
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
	pr, err := s.pulls().PullRequest(s.githubCtx(ctx), s.run.Repo, number)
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

func isPushedHeadHold(r factory.Run, station string) bool {
	return r.Station == station && r.Status == factory.RunDone && r.Finish.Short == pushedHeadHoldShort
}

// branchUpdatesInARow is how many of the latest ended main-line runs of the work item, counted back from the newest,
// are holds after a branch update at this station, passing over holds for the merge state, also after a merge GitHub
// refused as not up to date, and for checks.
func (s ToolSet) branchUpdatesInARow(ctx context.Context) (int, error) {
	// GitHub often reports the mergeability as unknown after the base moves, and a check can register after an update
	// hold settled, so such holds keep the count.
	return s.holdsInARow(ctx, isBranchUpdateHold, isMergeStateHold, isOutOfDateHold, isChecksHold)
}

// holdsInARow is how many of the latest ended main-line runs of the work item, counted back from the newest, are holds
// that counted accepts at this station, passing over those that one of passed accepts; any other run, such as one at
// the station before, ends the count.
func (s ToolSet) holdsInARow(ctx context.Context, counted func(factory.Run, string) bool,
	passed ...func(factory.Run, string) bool,
) (int, error) {
	runs, err := s.engine.Store.Runs(ctx, s.run.Letter, s.run.Number)
	if err != nil {
		return 0, fmt.Errorf("read the runs of %s: %w", factory.Ref(s.run.Letter, s.run.Number), err)
	}
	n := 0
	for _, prev := range slices.Backward(runs) {
		if prev.SpawnedBy != nil || prev.EndedAt.IsZero() ||
			slices.ContainsFunc(passed, func(p func(factory.Run, string) bool) bool { return p(prev, s.station.Name) }) {
			continue
		}
		if !counted(prev, s.station.Name) {
			break
		}
		n++
	}
	return n, nil
}

// failIfUpdateUnreported fails the run, failed set, when the hold just before it, after a branch update of PR number
// or a push that raced one, settled because GitHub did not report the new head or its first check in time, so a head
// nobody checked never merges.
func (s ToolSet) failIfUpdateUnreported(ctx context.Context, number int) (answer ToolResult, failed bool, err error) {
	runs, err := s.engine.Store.Runs(ctx, s.run.Letter, s.run.Number)
	if err != nil {
		return ToolResult{}, false, fmt.Errorf("read the runs of %s: %w", factory.Ref(s.run.Letter, s.run.Number), err)
	}
	reason := ""
	minutes := int(mergeStateWaitLimit.Minutes())
	// The hold settles unreported for any of several things missing, and which one is not recorded, so none is named.
	for _, h := range []struct {
		isHold func(factory.Run, string) bool
		why    string
	}{
		{isBranchUpdateHold, fmt.Sprintf("timed out after %d minutes waiting for GitHub after requesting an update of "+
			"pull request #%d", minutes, number)},
		{isPushedHeadHold, fmt.Sprintf("timed out after %d minutes waiting for GitHub on the head pushed to pull "+
			"request #%d", minutes, number)},
	} {
		unreported, err := s.engine.unreportedHold(ctx, runs, func(r factory.Run) bool { return h.isHold(r, s.station.Name) })
		if err != nil {
			return ToolResult{}, false, err
		}
		if unreported {
			reason = h.why
		}
	}
	if reason == "" {
		return ToolResult{}, false, nil
	}
	box, ok := s.engine.finishBox(s.run.ID)
	if !ok || !box.fail(reason) {
		return runEnded, true, nil
	}
	return refused(reason + ", so the run has failed and nothing was merged. Stop now: end your turn without " +
		"another tool call."), true, nil
}
