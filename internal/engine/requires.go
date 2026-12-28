package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// exitHold is what finish holds the work item for instead of refusing it: why and the waits_for value; none when why
// is "".
type exitHold struct {
	why     string
	waitFor string
}

// unmetRequires is why finish through the exit of outcome ("" for the single exit) is refused: each condition of its
// requires that does not hold, or "" when all do or it has none. hold is set instead when the only unmet conditions are
// what the factory waits out rather than acts on: checks still running on GitHub, or else approvals on GitHub from
// outside reviewers or a person not given yet. Once the work item's PR is merged, nothing is refused or held, as the
// conditions only hold back a merge. The error is only a failing store or the run's end.
func (s ToolSet) unmetRequires(ctx context.Context, outcome string) (refusal string, hold exitHold, err error) {
	requires := s.station.Next.ExitRequires(outcome)
	if requires == nil {
		return "", exitHold{}, nil
	}
	pr, err := s.workItemPR(ctx, requires)
	prUnread := err != nil
	if pr.merged {
		return "", exitHold{}, nil
	}
	var unmet []string
	if err == nil {
		unmet, hold, err = s.requiresOn(ctx, requires, pr)
	}
	if err != nil {
		line, err := s.unreadLine(ctx, err)
		if err != nil {
			return "", exitHold{}, err
		}
		unmet, hold = []string{line}, exitHold{}
	}
	if len(unmet) == 0 && hold.why == "" {
		return "", exitHold{}, nil
	}
	if !prUnread {
		merged, line, err := s.prMerged(ctx, pr)
		switch {
		case err != nil:
			return "", exitHold{}, err
		case merged:
			return "", exitHold{}, nil
		case line != "":
			unmet, hold = append(unmet, line), exitHold{}
		}
	}
	if len(unmet) == 0 {
		return "", hold, nil
	}
	exit := "its exit"
	if outcome != "" {
		exit = fmt.Sprintf("the outcome `%s`", outcome)
	}
	text := fmt.Sprintf("cannot leave %s through %s yet, as conditions it requires are not met:\n%s",
		stationTitle(s.station.Name), exit, strings.Join(unmet, "\n"))
	if others := otherOutcomeLines(s.station, outcome); others != "" {
		text += "\nThe other outcomes of " + s.station.Name + " are:\n" + others
	}
	return text, exitHold{}, nil
}

// prOnGitHub is the work item's PR as the conditions on GitHub are judged on it: its number and the head commit its
// checks and approvals are read for, or, in unread, the line saying why it cannot be read. read is set when it was
// read from GitHub, merged then saying whether it is merged and conflicts whether GitHub says it conflicts with its base.
type prOnGitHub struct {
	number    int
	head      string
	unread    string
	read      bool
	merged    bool
	conflicts bool
}

// prMerged reports whether the work item's PR is merged, reading it from GitHub unless pr already was; with no PR or no
// GitHub client nothing is merged. A failing read is not merged, with unread the line saying why.
func (s ToolSet) prMerged(ctx context.Context, pr prOnGitHub) (merged bool, unread string, err error) {
	if pr.read {
		return pr.merged, "", nil
	}
	number := pr.number
	if number == 0 {
		if number, _, err = s.runner.Store.PullRequest(ctx, s.run.ID); err != nil {
			return false, "", err
		}
	}
	if number == 0 || s.runner.Pulls == nil {
		return false, "", nil
	}
	got, err := s.runner.Pulls.PullRequest(s.githubCtx(ctx), s.run.Repo, number)
	if err != nil {
		unread, err := s.unreadOnGitHub(ctx, err, fmt.Sprintf("pull request #%d", number))
		return false, unread, err
	}
	return got.Merged, "", nil
}

// githubUnreadError is a GitHub read of what that failed with err, so no condition counts as met.
type githubUnreadError struct {
	what string
	err  error
}

func (e *githubUnreadError) Error() string { return fmt.Sprintf("read %s: %v", e.what, e.err) }

func (e *githubUnreadError) Unwrap() error { return e.err }

// unknownTokenLoginError is the token's own login not being readable, so what says what cannot be told apart from the
// factory's own.
type unknownTokenLoginError struct {
	what string
}

func (e *unknownTokenLoginError) Error() string {
	return "the token's own login could not be read, so " + e.what
}

// unreadLine is the line for err, a *githubUnreadError or *unknownTokenLoginError, or err itself for any other error.
func (s ToolSet) unreadLine(ctx context.Context, err error) (string, error) {
	var unread *githubUnreadError
	if errors.As(err, &unread) {
		return s.unreadOnGitHub(ctx, unread.err, unread.what)
	}
	var noLogin *unknownTokenLoginError
	if errors.As(err, &noLogin) {
		return "- " + noLogin.Error() + "; no condition counts as met. Call finish again", ctx.Err()
	}
	return "", err
}

// workItemPR is the work item's PR as finish judges requires on it, its head read only when requires needs it.
func (s ToolSet) workItemPR(ctx context.Context, requires *factory.Requires) (prOnGitHub, error) {
	names := s.runner.githubApprovers(requires.Approved)
	if !requires.ThreadsAnswered && !requires.ChecksPassed && len(names) == 0 {
		return prOnGitHub{}, nil
	}
	number, _, err := s.runner.Store.PullRequest(ctx, s.run.ID)
	if err != nil {
		return prOnGitHub{}, err
	}
	if number == 0 {
		return prOnGitHub{unread: "- the work item has no pull request, so its review threads, checks and approvals " +
			"on GitHub cannot be read"}, nil
	}
	if s.runner.Pulls == nil {
		return prOnGitHub{unread: fmt.Sprintf("- pull request #%d cannot be read, as no GitHub client is set up",
			number)}, nil
	}
	if !requires.ChecksPassed && len(names) == 0 {
		return prOnGitHub{number: number}, nil
	}
	pr, err := s.runner.Pulls.PullRequest(s.githubCtx(ctx), s.run.Repo, number)
	if err != nil {
		return prOnGitHub{}, &githubUnreadError{what: fmt.Sprintf("pull request #%d", number), err: err}
	}
	return prOnGitHub{number: number, head: pr.HeadSHA, read: true, merged: pr.Merged, conflicts: hasConflicts(pr)}, nil
}

// requiresOn judges requires with those on GitHub judged on pr: unmet is a line for each condition that does not hold,
// hold what is only waited for when nothing else is unmet. On a pr that conflicts with its base, missing GitHub
// approvals refuse rather than hold, as no approval can let it merge. A GitHub read that fails ends the judging with a
// *githubUnreadError or *unknownTokenLoginError error, so nothing unread counts as met or as only waiting.
func (s ToolSet) requiresOn(ctx context.Context, requires *factory.Requires, pr prOnGitHub) (unmet []string,
	hold exitHold, err error,
) {
	unmet, err = s.unmetApprovals(ctx, requires.Approved)
	if err != nil {
		return nil, exitHold{}, err
	}
	unpassed, err := s.unmetPasses(ctx, requires.Passed)
	if err != nil {
		return nil, exitHold{}, err
	}
	unmet = append(unmet, unpassed...)
	names := s.runner.githubApprovers(requires.Approved)
	if !requires.ThreadsAnswered && !requires.ChecksPassed && len(names) == 0 {
		return unmet, exitHold{}, nil
	}
	if pr.unread != "" {
		return append(unmet, pr.unread), exitHold{}, nil
	}
	var running string
	if requires.ThreadsAnswered {
		line, err := s.unansweredThreads(ctx, pr.number)
		if err != nil {
			return nil, exitHold{}, err
		}
		if line != "" {
			unmet = append(unmet, line)
		}
	}
	if requires.ChecksPassed {
		line, pending, err := s.unpassedChecks(ctx, pr)
		if err != nil {
			return nil, exitHold{}, err
		}
		if line != "" {
			unmet = append(unmet, line)
		}
		running = pending
	}
	changed, missing, err := s.unmetGitHubApprovals(ctx, names, pr)
	if err != nil {
		return nil, exitHold{}, err
	}
	unmet = append(unmet, changed...)
	switch {
	case len(unmet) == 0 && running != "":
		return nil, exitHold{why: running, waitFor: factory.WaitPRSettled}, nil
	// Held instead, the wait pass would end the hold for the conflict and the agent's next finish would hold it again.
	case len(unmet) == 0 && len(missing) > 0 && pr.conflicts:
		unmet = append(unmet, fmt.Sprintf("- pull request #%d has conflicts with its base, so no approval can help: "+
			"resolve the conflict or pick another exit", pr.number))
		return append(unmet, missing...), exitHold{}, nil
	case len(unmet) == 0 && len(missing) > 0:
		return nil, exitHold{
			why:     "approvals on GitHub are missing:\n" + strings.Join(missing, "\n"),
			waitFor: factory.WaitGitHubApprovals,
		}, nil
	case len(unmet) == 0:
		return nil, exitHold{}, nil
	}
	if running != "" {
		unmet = append(unmet, "- "+running)
	}
	return append(unmet, missing...), exitHold{}, nil
}

// unansweredThreads is a line naming the threads a trusted reviewer left on PR number for the factory to answer, or ""
// when there are none.
func (s ToolSet) unansweredThreads(ctx context.Context, number int) (string, error) {
	var trust *github.Trust
	if s.runner.Trust != nil {
		trust = s.runner.Trust.Resolved(s.githubCtx(ctx))
	}
	// An unknown login counts nobody as the factory itself, so its own answers would count as a reviewer's threads.
	if trust.TokenLogin() == "" {
		return "", &unknownTokenLoginError{what: "a reviewer's thread cannot be told apart from the factory's own answers"}
	}
	threads, err := s.runner.Pulls.ReviewThreads(s.githubCtx(ctx), s.run.Repo, number)
	if err != nil {
		return "", &githubUnreadError{what: fmt.Sprintf("the review threads of pull request #%d", number), err: err}
	}
	if open := threadsNeedingReply(threads, trust.Trusted, trust.TokenLogin(), trust.IsOwnComment); len(open) > 0 {
		return fmt.Sprintf("- a trusted reviewer left review threads to answer on pull request #%d: %s", number,
			threadNames(open)), nil
	}
	return "", nil
}

// unpassedChecks is a line naming the first failed check on pr's head, "" when none failed, and running naming those
// still running.
func (s ToolSet) unpassedChecks(ctx context.Context, pr prOnGitHub) (line, running string, err error) {
	checks, err := s.runner.Pulls.Checks(s.githubCtx(ctx), s.run.Repo, pr.head)
	if err != nil {
		return "", "", &githubUnreadError{what: fmt.Sprintf("the checks on pull request #%d", pr.number), err: err}
	}
	failed, pending := checkVerdict(checks)
	if failed != "" {
		line = fmt.Sprintf("- the check %s failed on pull request #%d's head %s", failed, pr.number, pr.head)
	}
	if len(pending) > 0 {
		running = fmt.Sprintf("the checks on pull request #%d are still running (%s)", pr.number,
			strings.Join(pending, ", "))
	}
	return line, running, nil
}

// unreadOnGitHub is the line for what a GitHub read failed with err to read, or ctx's error once the run has ended.
func (s ToolSet) unreadOnGitHub(ctx context.Context, err error, what string) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	why := commandoutput.FirstLine(err.Error(), err)
	if s.timedOut(ctx, err) {
		why = fmt.Sprintf("no answer within %s", s.githubTimeout())
	}
	return fmt.Sprintf("- %s could not be read from GitHub (%s), so no condition counts as met. Call finish again",
		what, why), nil
}

// holdForRequires ends the run held at its own station for what hold waits for, so a new run there calls finish again
// once it is over. A hold for approvals keeps outcome, whose exit names them, so it survives a restart. A spawned run's
// end goes back to its spawner, so it is refused instead.
func (s ToolSet) holdForRequires(ctx context.Context, hold exitHold, outcome string) ToolResult {
	until, short, holdOutcome, sep := "GitHub has finished", "waits for checks", "", ". "
	if hold.waitFor == factory.WaitGitHubApprovals {
		until, short, holdOutcome, sep = "they have all approved or one requests changes", "waits for approvals",
			outcome, "\n"
	}
	if s.run.Spawner != nil {
		return refused(hold.why + sep + "A spawned run is not held: call finish again once " + until)
	}
	box, ok := s.runner.finishBox(s.run.ID)
	if !ok {
		return runEnded
	}
	f := factory.Finish{
		Summary: withNextLine(s.withHandoff(ctx, hold.why+sep+"The station's agent runs again once "+until+"."),
			s.station.Name),
		Short: short, Outcome: holdOutcome, Next: s.station.Name, HoldFor: hold.waitFor,
	}
	if !box.set(f) {
		return runEnded
	}
	return refused(hold.why + sep + "The run is over and the work item waits until " + until + ", then this station's " +
		"agent runs again: end your turn without another tool call")
}

// unmetApprovals is a line for each identity of approved whose latest review did not approve; the names that approve
// on GitHub are left to unmetGitHubApprovals.
func (s ToolSet) unmetApprovals(ctx context.Context, approved []string) ([]string, error) {
	if len(approved) == 0 {
		return nil, nil
	}
	verdicts, err := s.runner.Store.ReviewVerdicts(ctx, s.run.ID)
	if err != nil {
		return nil, err
	}
	var unmet []string
	for _, name := range approved {
		if slices.Contains(s.runner.githubApprovers(approved), name) {
			continue
		}
		switch verdicts[name] {
		case "approve":
		case "request_changes":
			unmet = append(unmet, fmt.Sprintf("- %s requested changes in its latest review", name))
		default:
			unmet = append(unmet, fmt.Sprintf("- %s has not approved", name))
		}
	}
	return unmet, nil
}

// unmetPasses is a line for each review station of passed whose latest finished review, spawned or on the main line,
// recorded no reviewed head: there is none, or it sent the work item back. The head it passed may since have moved.
func (s ToolSet) unmetPasses(ctx context.Context, passed []string) ([]string, error) {
	if len(passed) == 0 {
		return nil, nil
	}
	runs, err := s.runner.Store.Runs(ctx, s.run.Letter, s.run.Number)
	if err != nil {
		return nil, err
	}
	var unmet []string
	for _, name := range passed {
		if p := s.pending; p != nil && p.station == name {
			if !p.passes {
				unmet = append(unmet, fmt.Sprintf("- %s did not pass in its latest review", name))
			}
			continue
		}
		latest, ok := factory.LatestReview(runs, func(r factory.Run) bool {
			if r.Station != name {
				return false
			}
			_, st, ok := s.runner.findStation(s.run.Factory, r.Station)
			return ok && IsReview(st, r)
		})
		switch {
		case !ok:
			unmet = append(unmet, fmt.Sprintf("- %s has not finished a review", name))
		case latest.Finish.ReviewedHead == "":
			unmet = append(unmet, fmt.Sprintf("- %s did not pass in its latest review", name))
		}
	}
	return unmet, nil
}

// otherOutcomeLines lists each outcome of station but skip with the station it leads to, as outcomeLines does.
func otherOutcomeLines(station factory.Station, skip string) string {
	var lines []string
	for _, outcome := range slices.Sorted(maps.Keys(station.Next.Outcomes)) {
		if outcome != skip {
			lines = append(lines, outcomeLine(outcome, station.Next.Outcomes[outcome]))
		}
	}
	return strings.Join(lines, "\n")
}
