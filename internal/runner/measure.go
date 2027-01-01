package runner

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/usage"
	"github.com/schematicx/schematicx/internal/worktree"
)

// GitMeasureLimit bounds each git call of measuring a PR's size: a stuck remote must not hold the clone's lock, which
// runs also wait on, for long.
const GitMeasureLimit = 60 * time.Second

// FindBranch is repo's clone's branch of the work item ref that is not a spawn's, else origin's after a fetch, so a
// work item open before the runner had its own clone keeps its branch after a title edit, also one pushed since the
// clone last fetched; "" is none. A failed fetch is its error, as a new name would leave the branch on origin behind.
func (f *Folders) FindBranch(ctx context.Context, repo, ref string) (string, error) {
	clone, err := f.readyClone(ctx, repo, f.Authorization)
	if err != nil {
		return "", err
	}
	if branch, err := worktree.FindBranch(ctx, clone, ref); err != nil || branch != "" {
		return branch, err
	}
	unlock, err := worktree.LockClone(ctx, clone)
	if err != nil {
		return "", err
	}
	defer unlock()
	if branch, err := worktree.FindBranch(ctx, clone, ref); err != nil || branch != "" {
		return branch, err
	}
	if out, err := f.fetch()(ctx, clone, f.Authorization, 0); err != nil {
		return "", fmt.Errorf("fetch to find the branch of %s: %s", ref, commandoutput.FirstLine(out, err))
	}
	return worktree.FindOriginBranch(ctx, clone, ref)
}

// MeasureRequest asks for the squash commits of a repo's merged PRs.
type MeasureRequest struct {
	// Repo is the owner/repo whose clone is read, matched case-insensitively.
	Repo string
	// Numbers are the PRs to measure.
	Numbers []int
	// DefaultBranch is the branch measured when the clone's origin/HEAD is not set; "" answers OriginHeadUnset.
	DefaultBranch string
	// Authorization is the Authorization header's value of a key that reads origin, used in place of the runner's own
	// when it is not "". It must never be stored or logged.
	Authorization string
}

// Measured is what MeasureMerged read: the squash commits found of the PRs asked for, in the order asked.
type Measured struct {
	// Branch is origin's default branch that was measured.
	Branch string
	// OriginHeadUnset says origin/HEAD is not set and no DefaultBranch was given, so nothing was measured.
	OriginHeadUnset bool
	// FetchFailure is the first line of a failed fetch of Branch; the clone's branch was measured as it was.
	FetchFailure string
	PullRequests []MeasuredPullRequest
}

// MeasuredPullRequest is a PR's squash commit on the default branch: the newest whose subject names the PR.
type MeasuredPullRequest struct {
	Number      int
	MergeCommit string
	// Title is the PR's title, from the commit's subject.
	Title string
	// MergedAt is the commit's committer date in UTC.
	MergedAt time.Time
	// ChangedLines is usage.ChangedLines of the commit's diff against its first parent, taken without context lines or
	// whitespace changes, with renames found and paths unquoted.
	ChangedLines int
	// Failure is why the diff could not be read.
	Failure string
}

// MeasureMerged reads the squash commits of req's PRs on origin's default branch of req.Repo's clone, fetched first
// within GitMeasureLimit, and counts their changed lines one diff at a time. A PR with no squash commit there is left
// out of the answer.
func (f *Folders) MeasureMerged(ctx context.Context, req MeasureRequest) (Measured, error) {
	authorization := f.Authorization
	if req.Authorization != "" {
		authorization = req.Authorization
	}
	clone, err := f.readyClone(ctx, req.Repo, authorization)
	if err != nil {
		return Measured{}, err
	}
	measured, squashes, err := f.squashesOnDefaultBranch(ctx, clone, authorization, req.DefaultBranch)
	if err != nil || measured.OriginHeadUnset {
		return measured, err
	}
	// The diffs run outside the clone's lock, which pushes wait on: a commit's objects never change once fetched.
	for _, number := range req.Numbers {
		pr, ok := squashes[number]
		if !ok {
			continue
		}
		diff, err := commitDiff(ctx, clone, pr.MergeCommit)
		if err != nil {
			pr.Failure = fmt.Sprintf("diff %s: %v", pr.MergeCommit, err)
		} else {
			pr.ChangedLines = usage.ChangedLines(diff)
		}
		measured.PullRequests = append(measured.PullRequests, pr)
	}
	return measured, nil
}

// squashesOnDefaultBranch fetches origin's default branch into clone with authorization, or defaultBranch when
// origin/HEAD is not set, and reads its squash commits by PR number, under the clone's lock.
func (f *Folders) squashesOnDefaultBranch(
	ctx context.Context, clone, authorization, defaultBranch string,
) (Measured, map[int]MeasuredPullRequest, error) {
	unlock, err := worktree.LockClone(ctx, clone)
	if err != nil {
		return Measured{}, nil, err
	}
	defer unlock()
	var measured Measured
	if measured.Branch, err = originHead(ctx, clone); err != nil {
		if defaultBranch == "" {
			return Measured{OriginHeadUnset: true}, nil, nil
		}
		measured.Branch = defaultBranch
	}
	remoteRef := "refs/remotes/origin/" + measured.Branch
	if out, err := f.fetch()(ctx, clone, authorization, GitMeasureLimit, "+refs/heads/"+measured.Branch+":"+remoteRef); err != nil {
		measured.FetchFailure = commandoutput.FirstLine(out, err)
	}
	history, err := worktree.GitStdout(ctx, clone, GitMeasureLimit, "log", "--first-parent",
		"--format=%H%x1f%cI%x1f%s", remoteRef)
	if err != nil {
		return Measured{}, nil, err
	}
	squashes, err := squashCommits(history)
	if err != nil {
		return Measured{}, nil, err
	}
	return measured, squashes, nil
}

// originHead is the branch refs/remotes/origin/HEAD points at in clone, without "origin/"; an error when it is not set.
func originHead(ctx context.Context, clone string) (string, error) {
	out, err := worktree.GitStdout(ctx, clone, GitMeasureLimit, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(strings.TrimSpace(out), "origin/"), nil
}

// squashCommits are the squash commits in history, a first-parent log newest first of hash, committer date and
// subject split by \x1f, by PR number; the newest wins for a number two subjects name. Recreates
// PullRequestSizes.squashCommits at 723c29a5.
func squashCommits(history string) (map[int]MeasuredPullRequest, error) {
	squashes := map[int]MeasuredPullRequest{}
	for line := range strings.SplitSeq(history, "\n") {
		fields := strings.Split(line, "\x1f")
		if len(fields) != 3 {
			continue
		}
		title, number, ok := squashSubject(fields[2])
		if !ok {
			continue
		}
		if _, newer := squashes[number]; newer {
			continue
		}
		mergedAt, err := time.Parse(time.RFC3339, fields[1])
		if err != nil {
			return nil, fmt.Errorf("committer date of %s: %w", fields[0], err)
		}
		squashes[number] = MeasuredPullRequest{
			Number: number, MergeCommit: fields[0], Title: title, MergedAt: mergedAt.UTC(),
		}
	}
	return squashes, nil
}

// squashSubject splits the subject GitHub writes for a squash merge, "<title> (#<number>)", into its parts.
func squashSubject(subject string) (title string, number int, ok bool) {
	rest, closed := strings.CutSuffix(subject, ")")
	at := strings.LastIndex(rest, " (#")
	if !closed || at < 0 {
		return "", 0, false
	}
	digits := rest[at+len(" (#"):]
	if digits == "" || strings.Trim(digits, "0123456789") != "" {
		return "", 0, false
	}
	number, err := strconv.Atoi(digits)
	if err != nil {
		return "", 0, false
	}
	return rest[:at], number, true
}

func commitDiff(ctx context.Context, clone, commit string) (string, error) {
	return worktree.GitStdout(ctx, clone, GitMeasureLimit, "-c", "core.quotePath=false", "diff", "-w", "-U0", "-M",
		"--no-color", "--no-ext-diff", "--no-textconv", commit+"^", commit)
}
