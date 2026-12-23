package run

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/definition"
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
// outside reviewers or a person not given yet. The error is only a failing store or the run's end.
func (s ToolSet) unmetRequires(ctx context.Context, outcome string) (refusal string, hold exitHold, err error) {
	requires := s.station.Next.ExitRequires(outcome)
	if requires == nil {
		return "", exitHold{}, nil
	}
	unmet, err := s.unmetApprovals(ctx, requires.Approved)
	if err != nil {
		return "", exitHold{}, err
	}
	unpassed, err := s.unmetPasses(ctx, requires.Passed)
	if err != nil {
		return "", exitHold{}, err
	}
	unmet = append(unmet, unpassed...)
	onGitHub, running, err := s.unmetOnGitHub(ctx, requires)
	if err != nil {
		return "", exitHold{}, err
	}
	unmet = append(unmet, onGitHub...)
	changed, missing, err := s.unmetGitHubApprovals(ctx, requires.Approved)
	if err != nil {
		return "", exitHold{}, err
	}
	unmet = append(unmet, changed...)
	switch {
	case len(unmet) == 0 && running != "":
		return "", exitHold{why: running, waitFor: WaitPRSettled}, nil
	case len(unmet) == 0 && len(missing) > 0:
		return "", exitHold{
			why:     "approvals on GitHub are missing:\n" + strings.Join(missing, "\n"),
			waitFor: WaitGitHubApprovals,
		}, nil
	case len(unmet) == 0:
		return "", exitHold{}, nil
	}
	if running != "" {
		unmet = append(unmet, "- "+running)
	}
	unmet = append(unmet, missing...)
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

// unmetOnGitHub is a line for each of threads_answered and checks_passed of requires that does not hold on the work
// item's PR, and running, when no check failed but some still run, saying which. A PR that cannot be read gives one
// line saying so and no running, so nothing unread counts as met or as only waiting.
func (s ToolSet) unmetOnGitHub(ctx context.Context, requires *definition.Requires) (unmet []string, running string,
	err error,
) {
	if !requires.ThreadsAnswered && !requires.ChecksPassed {
		return nil, "", nil
	}
	number, _, err := s.runner.Store.PullRequest(ctx, s.run.ID)
	if err != nil {
		return nil, "", err
	}
	if number == 0 {
		return []string{"- the work item has no pull request, so its review threads and checks cannot be read"}, "", nil
	}
	if s.runner.Pulls == nil {
		return []string{fmt.Sprintf("- pull request #%d cannot be read, as no GitHub client is set up", number)}, "",
			nil
	}
	if requires.ThreadsAnswered {
		line, unread, err := s.unansweredThreads(ctx, number)
		if err != nil || unread {
			return []string{line}, "", err
		}
		if line != "" {
			unmet = append(unmet, line)
		}
	}
	if requires.ChecksPassed {
		line, runningChecks, unread, err := s.unpassedChecks(ctx, number)
		if err != nil || unread {
			return []string{line}, "", err
		}
		if line != "" {
			unmet = append(unmet, line)
		}
		running = runningChecks
	}
	return unmet, running, nil
}

// unansweredThreads is a line naming the threads a trusted reviewer left on PR number for the factory to answer, ""
// when there are none, or, with unread set, why they could not be told.
func (s ToolSet) unansweredThreads(ctx context.Context, number int) (line string, unread bool, err error) {
	var trust *github.Trust
	if s.runner.Trust != nil {
		trust = s.runner.Trust.Resolved(s.githubCtx(ctx))
	}
	// An unknown login counts nobody as the factory itself, so its own answers would count as a reviewer's threads.
	if trust.TokenLogin() == "" {
		return "- the token's own login could not be read, so a reviewer's thread cannot be told apart from the " +
			"factory's own answers; no condition counts as met. Call finish again", true, ctx.Err()
	}
	threads, err := s.runner.Pulls.ReviewThreads(s.githubCtx(ctx), s.run.Repo, number)
	if err != nil {
		line, err := s.unreadOnGitHub(ctx, err, fmt.Sprintf("the review threads of pull request #%d", number))
		return line, true, err
	}
	if open := threadsNeedingReply(threads, trust.Trusted, trust.TokenLogin(), trust.IsOwnComment); len(open) > 0 {
		return fmt.Sprintf("- a trusted reviewer left review threads to answer on pull request #%d: %s", number,
			threadNames(open)), false, nil
	}
	return "", false, nil
}

// unpassedChecks is a line naming the first failed check on PR number's head, "" when none failed, and running naming
// those still running; or, with unread set, why they could not be read.
func (s ToolSet) unpassedChecks(ctx context.Context, number int) (line, running string, unread bool, err error) {
	pr, err := s.runner.Pulls.PullRequest(s.githubCtx(ctx), s.run.Repo, number)
	if err != nil {
		line, err := s.unreadOnGitHub(ctx, err, fmt.Sprintf("pull request #%d", number))
		return line, "", true, err
	}
	checks, err := s.runner.Pulls.Checks(s.githubCtx(ctx), s.run.Repo, pr.HeadSHA)
	if err != nil {
		line, err := s.unreadOnGitHub(ctx, err, fmt.Sprintf("the checks on pull request #%d", number))
		return line, "", true, err
	}
	failed, pending := checkVerdict(checks)
	if failed != "" {
		line = fmt.Sprintf("- the check %s failed on pull request #%d's head %s", failed, number, pr.HeadSHA)
	}
	if len(pending) > 0 {
		running = fmt.Sprintf("the checks on pull request #%d are still running (%s)", number,
			strings.Join(pending, ", "))
	}
	return line, running, false, nil
}

// unreadOnGitHub is the line for what a GitHub read failed with err to read, or ctx's error once the run has ended.
func (s ToolSet) unreadOnGitHub(ctx context.Context, err error, what string) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	why := firstLine(err.Error(), err)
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
	if hold.waitFor == WaitGitHubApprovals {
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
	f := Finish{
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
		latest, ok := LatestReview(runs, func(r Run) bool {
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
func otherOutcomeLines(station definition.Station, skip string) string {
	var lines []string
	for _, outcome := range slices.Sorted(maps.Keys(station.Next.Outcomes)) {
		if outcome != skip {
			lines = append(lines, outcomeLine(outcome, station.Next.Outcomes[outcome]))
		}
	}
	return strings.Join(lines, "\n")
}
