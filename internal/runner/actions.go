package runner

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/worktree"
)

// ActionKind names the Work method an action calls.
type ActionKind string

// The kinds of action, one per Work method that acts in or reads the runner's folders.
const (
	ActionPrepareTmp          ActionKind = "prepare_tmp"
	ActionReleaseTmp          ActionKind = "release_tmp"
	ActionRemoveLeftovers     ActionKind = "remove_leftovers"
	ActionExists              ActionKind = "exists"
	ActionPrepare             ActionKind = "prepare"
	ActionDiscard             ActionKind = "discard"
	ActionRelease             ActionKind = "release"
	ActionRemove              ActionKind = "remove"
	ActionPrune               ActionKind = "prune"
	ActionHasChanges          ActionKind = "has_changes"
	ActionHead                ActionKind = "head"
	ActionPushFacts           ActionKind = "push_facts"
	ActionHandOver            ActionKind = "hand_over"
	ActionPushed              ActionKind = "pushed"
	ActionDiff                ActionKind = "diff"
	ActionDiffStat            ActionKind = "diff_stat"
	ActionOnBranchWithPrefix  ActionKind = "on_branch_with_prefix"
	ActionMergedSubtasks      ActionKind = "merged_subtasks"
	ActionFindBranch          ActionKind = "find_branch"
	ActionMergeSpawn          ActionKind = "merge_spawn"
	ActionMergedSpawnLeft     ActionKind = "merged_spawn_left"
	ActionPrepareDesignFolder ActionKind = "prepare_design_folder"
	ActionSaveDesignFile      ActionKind = "save_design_file"
	ActionMeasureMerged       ActionKind = "measure_merged"
	ActionSummarize           ActionKind = "summarize"
	ActionWaitClone           ActionKind = "wait_clone"
)

// ActionRequest is one call of a Work method as plain data: Kind names the method, and the fields it takes are set.
type ActionRequest struct {
	Kind ActionKind
	// TimeLimit is how long the action may take, ending at its deadline; zero means no limit.
	TimeLimit time.Duration
	// NoCloneWait has the action fail at once with CloneBusy where it finds its clone held by another git call.
	NoCloneWait bool

	// Repo, Ref, RunID and SpawnRunID name the folder of the methods that take them so.
	Repo       string
	Ref        string
	RunID      int64
	SpawnRunID int64
	// Base is Diff's and DiffStat's base, Prefix OnBranchWithPrefix's prefix, Commit Pushed's commit.
	Base   string
	Prefix string
	Commit string
	// Name and Content are SaveDesignFile's file.
	Name    string
	Content []byte
	// KeepWork is Release's keepWork.
	KeepWork bool

	// Folder is Prepare's, Discard's and Release's request, and Prepared Discard's prepared.
	Folder   FolderRequest
	Prepared Prepared
	// Push is PushFacts' and Pushed's request.
	Push     PushRequest
	HandOver HandOverRequest
	Merge    MergeRequest
	Measure  MeasureRequest
	Summary  SummaryRequest
}

// ActionAnswer is what an action's Work method answered: the field of its result type, and Failure, the text of its
// error, "" when it had none.
type ActionAnswer struct {
	Failure string
	// UnknownRun is a Failure that is a *factory.UnknownRunError: the gateway held no grant of the run.
	UnknownRun bool
	// CloneBusy is a Failure, or Prepared's, of an action under NoCloneWait that found its clone held by another git
	// call.
	CloneBusy bool

	// Bool is Exists', HasChanges', OnBranchWithPrefix's, and MergedSpawnLeft's answer.
	Bool bool
	// Text is Head's, DiffStat's, FindBranch's and Summarize's answer, and Bytes Diff's.
	Text  string
	Bytes []byte

	Prepared   Prepared
	PushFacts  PushFacts
	HandedOver HandedOver
	Merged     map[int]bool
	Merge      MergeResult
	Measured   Measured
}

// Do carries out req with the Work method its Kind names and answers its result; an unknown kind answers a Failure.
func (w *Work) Do(ctx context.Context, req ActionRequest) ActionAnswer {
	var a ActionAnswer
	var err error
	if req.NoCloneWait {
		ctx = worktree.WithoutCloneWait(ctx)
	}
	switch req.Kind {
	case ActionPrepareTmp:
		err = w.PrepareTmp(req.RunID)
	case ActionReleaseTmp:
		err = w.ReleaseTmp(req.Ref, req.RunID)
	case ActionRemoveLeftovers:
		err = w.RemoveLeftovers()
	case ActionExists:
		a.Bool = w.Exists(req.Ref, req.SpawnRunID)
	case ActionPrepare:
		a.Prepared, err = w.Prepare(ctx, req.Folder)
	case ActionDiscard:
		w.Discard(ctx, req.Folder, req.Prepared)
	case ActionRelease:
		err = w.Release(ctx, req.Folder, req.KeepWork)
	case ActionRemove:
		err = w.Remove(ctx, req.Repo, req.Ref, req.SpawnRunID)
	case ActionPrune:
		err = w.Prune(ctx)
	case ActionHasChanges:
		a.Bool, err = w.HasChanges(ctx, req.Ref, req.SpawnRunID)
	case ActionHead:
		a.Text, err = w.Head(ctx, req.Ref, req.SpawnRunID)
	case ActionPushFacts:
		a.PushFacts, err = w.PushFacts(ctx, req.Push)
	case ActionHandOver:
		a.HandedOver, err = w.HandOver(ctx, req.HandOver)
	case ActionPushed:
		err = w.Pushed(ctx, req.Push, req.Commit)
	case ActionDiff:
		a.Bytes, err = w.Diff(ctx, req.Ref, req.SpawnRunID, req.Base)
	case ActionDiffStat:
		a.Text, err = w.DiffStat(ctx, req.Ref, req.SpawnRunID, req.Base)
	case ActionOnBranchWithPrefix:
		a.Bool, err = w.OnBranchWithPrefix(ctx, req.Ref, req.Prefix)
	case ActionMergedSubtasks:
		a.Merged, err = w.MergedSubtasks(ctx, req.Repo, req.Ref, req.SpawnRunID)
	case ActionFindBranch:
		a.Text, err = w.FindBranch(ctx, req.Repo, req.Ref)
	case ActionMergeSpawn:
		a.Merge, err = w.MergeSpawn(ctx, req.Merge)
	case ActionMergedSpawnLeft:
		a.Bool, err = w.MergedSpawnLeft(ctx, req.Merge)
	case ActionPrepareDesignFolder:
		err = w.PrepareDesignFolder(ctx, req.Ref, req.SpawnRunID)
	case ActionSaveDesignFile:
		err = w.SaveDesignFile(req.Ref, req.SpawnRunID, req.Name, req.Content)
	case ActionMeasureMerged:
		a.Measured, err = w.MeasureMerged(ctx, req.Measure)
	case ActionSummarize:
		a.Text, err = w.Summarize(ctx, req.Summary)
	case ActionWaitClone:
		err = w.WaitForClone(ctx, req.Repo)
	default:
		err = fmt.Errorf("unknown action kind %q", req.Kind)
	}
	if err != nil {
		a.Failure = err.Error()
		a.UnknownRun = errors.As(err, new(*factory.UnknownRunError))
	}
	a.CloneBusy = errors.Is(err, worktree.ErrCloneBusy) || a.Prepared.Failure != nil && a.Prepared.Failure.CloneBusy
	return a
}
