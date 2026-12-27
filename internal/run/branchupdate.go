package run

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/workitem"
)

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
// test merge of head or it cannot be read. GitHub makes the test merge itself, so its tree is
// what a clean merge of the two holds, whoever pushes to the branch.
func (s ToolSet) testMerge(ctx context.Context, head string, pr github.PullRequest) (base, tree string) {
	if pr.HeadSHA != head || pr.MergeCommitSHA == "" {
		return "", ""
	}
	parents, err := s.runner.Pulls.CommitParents(s.githubCtx(ctx), s.run.Repo, pr.MergeCommitSHA)
	if err != nil || len(parents) != 2 || !slices.Contains(parents, head) {
		return "", ""
	}
	// pr.BaseSHA may lag the base tip, so it is not compared: an older test merge base fails isCleanMerge's parents.
	base = parents[0]
	if base == head {
		base = parents[1]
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

// updateAfterRefusal updates PR number's branch, pinned to head, after GitHub refused its merge as not up to date. The
// PR is read first, as the update records its test merge: without one no approval carries over, so a failed read
// refuses and a mergeability GitHub is still working out holds the work item for the merge state.
func (s ToolSet) updateAfterRefusal(ctx context.Context, number int, head string) (ToolResult, error) {
	pr, err := s.runner.Pulls.PullRequest(s.githubCtx(ctx), s.run.Repo, number)
	if err != nil {
		return s.readFailed(ctx, err, fmt.Sprintf("pull request #%d", number), fmt.Sprintf("pull request #%d was "+
			"not merged: GitHub refused it as not up to date with its base, and merge_pr could not read it again "+
			"before updating its branch", number))
	}
	if mergeStateUnknown(pr) {
		return s.holdForMergeState(ctx, context.WithoutCancel(ctx), number)
	}
	return s.updateBranch(ctx, number, head, pr)
}
