package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/workitem"
)

// Recreates FactoryTools.finish, FinishShort.kt and FinishSection.kt of the old engine at 723c29a5.

const (
	summaryLimit = 2000
	shortLimit   = 40
	// outcomeTries is how many finish calls with a missing or unknown outcome a run gets before it fails.
	outcomeTries = 3
)

// NoValidOutcomeReason is the failure reason of a run whose agent used up its tries at naming a valid outcome.
const NoValidOutcomeReason = "no valid outcome"

var (
	nextLine = regexp.MustCompile(`(?i)(?:^|\n)[ \t]*Next:[^\n]*\s*$`)
	markup   = regexp.MustCompile("[`*_~<>\\[\\]|\\\\]")
)

// finishBox holds what the agent of one run handed in through finish, why finish failed the run, or that the agent
// asked the person through ask_person; done is closed once one of them is known.
type finishBox struct {
	mu     sync.Mutex
	finish *factory.Finish
	// arrival is where finish's move takes the work item past its skips, judged when the agent finished.
	arrival  *factory.Arrival
	failure  string
	refusals int
	// asking is set while an ask_person call parks the run, asked once it has.
	asking bool
	asked  bool
	// signIn is the MCP server whose missing or ended access holds the run, before its agent starts or mid-run, and
	// signInResume the prompt the held run's session resumes with once signed in.
	signIn       string
	signInResume string
	done         chan struct{}
	// keep stores what the box holds each time it changes, so a restarted engine reopens it as it was.
	keep func(factory.FinishBox)
	// body is the work item's issue body, where fetch_design finds the design files to fetch.
	body string
	// issue and title are the work item's issue number and title, which open_pr's PR closes and is titled. A Jira
	// ticket's title is its key alone, which ticketKey holds.
	issue     int
	title     string
	ticketKey string
}

// set keeps f and closes done, or answers false when the run has finished already.
func (b *finishBox) set(f factory.Finish) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ended() {
		return false
	}
	b.finish = &f
	b.kept()
	close(b.done)
	return true
}

// setArriving keeps f as set does, with to as where its move takes the work item.
func (b *finishBox) setArriving(f factory.Finish, to factory.Arrival) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ended() {
		return false
	}
	b.finish, b.arrival = &f, &to
	b.kept()
	close(b.done)
	return true
}

// arrivalTo is where the kept finish's move toward next takes the work item, and false when none was judged for it.
func (b *finishBox) arrivalTo(next string) (factory.Arrival, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.finish == nil || b.arrival == nil || b.finish.Next != next {
		return factory.Arrival{}, false
	}
	return *b.arrival, true
}

// refuseOutcome counts a finish refused for its outcome and answers the tries left; at none it fails the run with
// NoValidOutcomeReason and closes done. ok is false when the run has finished already.
func (b *finishBox) refuseOutcome() (left int, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ended() {
		return 0, false
	}
	b.refusals++
	left = outcomeTries - b.refusals
	if left <= 0 {
		b.failure = NoValidOutcomeReason
	}
	b.kept()
	if left <= 0 {
		close(b.done)
	}
	return left, true
}

// fail fails the run with reason and closes done, or answers false when the run has finished already.
func (b *finishBox) fail(reason string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ended() {
		return false
	}
	b.failure = reason
	b.kept()
	close(b.done)
	return true
}

// kept hands what the box holds to keep. Call it with mu held.
func (b *finishBox) kept() {
	if b.keep == nil {
		return
	}
	held := factory.FinishBox{Failure: b.failure, Refusals: b.refusals, SignIn: b.signIn, SignInResume: b.signInResume}
	if b.finish != nil {
		f := *b.finish
		held.Finish = &f
	}
	if b.arrival != nil {
		a := *b.arrival
		held.Arrival = &a
	}
	b.keep(held)
}

// ended reports whether the run has finished or its agent has asked, or is asking, the person. Call it with mu held.
func (b *finishBox) ended() bool {
	return b.finish != nil || b.failure != "" || b.asking || b.asked || b.signIn != ""
}

// startAsking marks an ask_person call as parking the run, or answers why it may not: the agent asked already, or the
// run has finished.
func (b *finishBox) startAsking() (refusal ToolResult, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case b.asking || b.asked:
		return alreadyAsked, false
	case b.finish != nil || b.failure != "":
		return runEnded, false
	}
	b.asking = true
	return ToolResult{}, true
}

// endAsking ends the ask startAsking began: parked marks the run as asked and closes done, else finish and
// ask_person are open again.
func (b *finishBox) endAsking(parked bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asking = false
	if parked {
		b.asked = true
		close(b.done)
	}
}

// hasAsked reports whether the agent's question parked the run.
func (b *finishBox) hasAsked() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.asked
}

// forgetAsk makes the box as if its agent never asked or waited on its spawns, and reports whether it had.
func (b *finishBox) forgetAsk() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	asked := b.asked
	b.asked = false
	return asked
}

// holdForSignIn marks the run as held until a sign-in to server, to resume its session with resume then, and closes
// done, so a running agent is stopped, or answers false when the run has finished already.
func (b *finishBox) holdForSignIn(server, resume string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ended() {
		return false
	}
	b.signIn = server
	b.signInResume = resume
	b.kept()
	close(b.done)
	return true
}

// signInServer is the server holdForSignIn holds the run for, "" when it does not.
func (b *finishBox) signInServer() string {
	server, _ := b.signInHold()
	return server
}

// signInHold is the server holdForSignIn holds the run for, "" when it does not, and the prompt it resumes with.
func (b *finishBox) signInHold() (server, resume string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.signIn, b.signInResume
}

func (b *finishBox) finished() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.finish != nil || b.failure != ""
}

// failed is why finish failed the run, or "" when it has not.
func (b *finishBox) failed() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.failure
}

func (b *finishBox) result() (factory.Finish, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.finish == nil {
		return factory.Finish{}, false
	}
	return *b.finish, true
}

// openFinishBox makes the box where finish hands in run runID's result, which stores what it holds on the run under ctx,
// without its end, each time it changes; until it is closed, finish calls go to it.
func (r *Engine) openFinishBox(ctx context.Context, runID int64, w factory.WorkItem) *finishBox {
	return r.reopenFinishBox(ctx, runID, w, factory.FinishBox{}, false)
}

// reopenFinishBox is openFinishBox for a box that already holds held, and whose agent's question or wait parked the run
// when parked, as a run's box was before the engine restarted.
func (r *Engine) reopenFinishBox(ctx context.Context, runID int64, w factory.WorkItem, held factory.FinishBox,
	parked bool,
) *finishBox {
	storeCtx := context.WithoutCancel(ctx)
	title, key := w.Title, w.Ticket.JiraKey()
	if key != "" {
		title = key
	}
	box := &finishBox{
		done: make(chan struct{}), body: w.Body, issue: github.IssueNumber(w.Ticket), title: title, ticketKey: key,
		finish: held.Finish, failure: held.Failure, refusals: held.Refusals, signIn: held.SignIn,
		signInResume: held.SignInResume, asked: parked,
		keep: func(held factory.FinishBox) { r.keepFinishBox(storeCtx, runID, held) },
	}
	if held.Finish != nil {
		box.arrival = held.Arrival
	}
	if box.ended() {
		close(box.done)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finishes == nil {
		r.finishes = map[int64]*finishBox{}
	}
	r.finishes[runID] = box
	return box
}

// keepFinishBox stores held as what run runID's box holds. A failure is only logged: the run goes on from the box in
// memory, and only a restart before its end loses what was not stored.
func (r *Engine) keepFinishBox(ctx context.Context, runID int64, held factory.FinishBox) {
	if err := r.Store.SetRunFinishBox(ctx, runID, held); err != nil {
		r.Logger.Error("store the run's finish box", "run", runID, "err", err)
	}
}

func (r *Engine) closeFinishBox(runID int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.finishes, runID)
}

// finishedArrival is where run runID's finish toward next takes its work item, as judged when its agent finished.
func (r *Engine) finishedArrival(runID int64, next string) (factory.Arrival, bool) {
	box, ok := r.finishBox(runID)
	if !ok {
		return factory.Arrival{}, false
	}
	return box.arrivalTo(next)
}

func (r *Engine) finishBox(runID int64) (*finishBox, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	box, ok := r.finishes[runID]
	return box, ok
}

func finishInfo(station factory.Station) ToolInfo {
	properties := map[string]any{}
	required := []string{"summary", "short"}
	if len(station.Next.Outcomes) > 0 {
		properties["outcome"] = map[string]any{
			"type": "string", "enum": slices.Sorted(maps.Keys(station.Next.Outcomes)),
			"description": "The outcome of your work; it decides where the ticket goes next.",
		}
		required = append([]string{"outcome"}, required...)
	}
	properties["summary"] = map[string]any{
		"type":        "string",
		"description": "One or two sentences stated as facts. The person and the next station read it.",
	}
	properties["short"] = map[string]any{
		"type": "string",
		"description": "The result as a lower-case phrase under about 30 characters, plain text, no markup: " +
			"`labelled feature`, `PR #130 opened`, `made 2 changes`. It is the line on the station's card.",
	}
	// Marshalling maps of strings and string slices cannot fail.
	schema, _ := json.Marshal(map[string]any{"type": "object", "properties": properties, "required": required})
	return ToolInfo{
		Name: "finish",
		Description: "End your work at this station and move the ticket on. The call is refused, with the reason, " +
			"if the move is not allowed.",
		InputSchema: schema,
	}
}

func callFinish(ctx context.Context, s ToolSet, args json.RawMessage) (ToolResult, error) {
	box, ok := s.engine.finishBox(s.run.ID)
	if !ok {
		return runEnded, nil
	}
	var in map[string]json.RawMessage
	// Arguments that are not an object leave every field missing, which is refused below.
	_ = json.Unmarshal(args, &in)
	if s.run.Spawner != nil {
		return finishSpawned(ctx, s, box, in)
	}
	_, hasOutcome := in["outcome"]
	outcome, next, refusal := exitFor(s.station, hasOutcome, stringField(in, "outcome"))
	if refusal != "" {
		return ToolResult{Text: refusal, IsError: true}, nil
	}
	if next == "" {
		return refuseOutcome(box, s.station, stringField(in, "outcome")), nil
	}
	refusal, hold, err := s.unmetRequires(ctx, outcome)
	if err != nil || refusal != "" {
		return refused(refusal), err
	}
	if hold.why != "" {
		// A hold ends the run, and its worktree goes with it, so unpushed work is refused first as at any finish.
		if refusal := s.needsPush(ctx); refusal != "" {
			return refused(refusal), nil
		}
		return s.holdForRequires(ctx, hold, outcome), nil
	}
	to, full, err := s.finishArrival(ctx, outcome, next)
	if err != nil {
		return ToolResult{}, err
	}
	if result, limited, err := limitResult(ctx, s, box, outcome, to.Station, full); err != nil || limited {
		return result, err
	}
	if refusal, err := s.needsRepo(ctx, to.Station); err != nil || refusal != "" {
		return refused(refusal), err
	}
	summary := strings.TrimSpace(stringField(in, "summary"))
	if summary == "" {
		return ToolResult{Text: "summary must say in a sentence what you found or did", IsError: true}, nil
	}
	short := strings.TrimSpace(stringField(in, "short"))
	if problem := shortProblem(short); problem != "" {
		return ToolResult{Text: problem, IsError: true}, nil
	}
	if refusal, err := s.needsOpenPR(ctx); err != nil || refusal != "" {
		return refused(refusal), err
	}
	if refusal := s.needsSubIssue(ctx); refusal != "" {
		return refused(refusal), nil
	}
	if refusal := s.needsSubIssuesDone(ctx); refusal != "" {
		return refused(refusal), nil
	}
	if refusal, err := s.needsPRForWait(ctx, next); err != nil || refusal != "" {
		return refused(refusal), err
	}
	if refusal := s.needsPush(ctx); refusal != "" {
		return refused(refusal), nil
	}
	if refusal, err := s.needsMerged(ctx, next); err != nil || refusal != "" {
		return refused(refusal), err
	}
	f := factory.Finish{
		Summary: withNextLine(truncateRunes(summary, summaryLimit), next), Short: short, Outcome: outcome, Next: next,
	}
	if s.approvesHead(outcome, next) {
		head, refusal, err := s.reviewedHead(ctx)
		if err != nil || refusal != "" {
			return refused(refusal), err
		}
		f.ReviewedHead = head
	}
	if !box.setArriving(f, to) {
		return runEnded, nil
	}
	return ToolResult{Text: fmt.Sprintf("Done. Your work at %s is finished and goes on to %s. "+
		"Stop now: end your turn without another tool call.", stationTitle(s.station.Name), stationTitle(next))}, nil
}

// approvesHead reports whether the run is a review on the main line that passes the PR's head: its outcome is pass, as
// a spawned review's is, or its exit to next leads to the factory's merge station. A station that merges approves none.
func (s ToolSet) approvesHead(outcome, next string) bool {
	if !s.station.IsReviewStation() || s.station.Merges() {
		return false
	}
	if outcome == "pass" {
		return true
	}
	fac, _, _ := s.engine.findStation(s.run.Factory, s.station.Name)
	merge, ok := factory.MergeStation(fac)
	return ok && merge.Name == next
}

// needsMerged is why a finish toward next is refused at the factory's merge station: next is End and the work item's
// PR is not merged, cannot be read, or does not exist, as reaching End closes the issue as completed. The error is
// only a failing store.
func (s ToolSet) needsMerged(ctx context.Context, next string) (string, error) {
	if next != factory.End || !s.engine.isMergeStation(s.run.Factory, s.station.Name) {
		return "", nil
	}
	number, _, err := s.engine.Store.PullRequest(ctx, s.run.ID)
	if err != nil {
		return "", err
	}
	title := stationTitle(s.station.Name)
	if number == 0 {
		return fmt.Sprintf("cannot leave %s yet: the work item has no pull request, so nothing is merged", title), nil
	}
	if s.engine.Pulls == nil {
		return fmt.Sprintf("cannot leave %s yet: pull request #%d cannot be read, as no GitHub client is set up", title,
			number), nil
	}
	pr, err := s.engine.Pulls.PullRequest(ctx, s.run.Repo, number)
	if err != nil {
		return fmt.Sprintf("cannot leave %s yet: pull request #%d could not be read (%s); call finish again", title,
			number, commandoutput.FirstLine(err.Error(), err)), nil
	}
	if !pr.Merged {
		return fmt.Sprintf("cannot leave %s yet: pull request #%d is not merged; call merge_pr first", title, number), nil
	}
	return "", nil
}

// needsRepo is why moving or spawning the work item at station is refused: the station needs a repo, as it writes in
// a working copy or works on a pull request, and the work item has none. The repo is read from the store, as set_repo
// may have set it during the run. The error is only a failing store.
func (s ToolSet) needsRepo(ctx context.Context, station string) (string, error) {
	_, st, found := s.engine.findStation(s.run.Factory, station)
	if !found || !st.NeedsRepo() {
		return "", nil
	}
	w, err := s.engine.Store.WorkItem(ctx, s.run.Letter, s.run.Number)
	if err != nil {
		return "", fmt.Errorf("read the repo of %s: %w", factory.Ref(s.run.Letter, s.run.Number), err)
	}
	if w.Repo != "" {
		return "", nil
	}
	return fmt.Sprintf("cannot go on to %s yet: it works in a repo and the work item has none; call %s first with "+
		"the served repo it belongs to", stationTitle(station), setRepoName), nil
}

// isMergeStation reports whether station is the merge station of factory.
func (r *Engine) isMergeStation(factoryKey, station string) bool {
	f, _, ok := r.findStation(factoryKey, station)
	if !ok {
		return false
	}
	merge, ok := factory.MergeStation(f)
	return ok && merge.Name == station
}

// reviewedHead is the head commit of the work item's PR, which a passing review approves, or why finish is refused
// while it cannot be read, the run has no read head (its checkout's commit or its last read_pr's), or the PR has
// moved past it. The error is only a failing store.
// Recreates readReviewedHead of the old engine's FactoryTools at 723c29a5.
func (s ToolSet) reviewedHead(ctx context.Context) (head, refusal string, err error) {
	const refusalText = "cannot finish the review yet: the pull request's head commit could not be read (%s); " +
		"call finish again"
	number, _, err := s.engine.Store.PullRequest(ctx, s.run.ID)
	if err != nil {
		return "", "", err
	}
	if number == 0 {
		return "", fmt.Sprintf(refusalText, "the work item has no PR"), nil
	}
	if s.engine.Pulls == nil {
		return "", fmt.Sprintf(refusalText, "no GitHub client is set up"), nil
	}
	pr, err := s.engine.Pulls.PullRequest(ctx, s.run.Repo, number)
	if err != nil {
		return "", fmt.Sprintf(refusalText, err.Error()), nil
	}
	if pr.HeadSHA == "" {
		return "", fmt.Sprintf(refusalText, fmt.Sprintf("GitHub named no head commit for PR #%d", number)), nil
	}
	_, unread, err := s.readHeadIs(ctx, number, pr.HeadSHA)
	if err != nil {
		return "", "", err
	}
	if unread != "" {
		return "", "cannot pass the review: " + unread + ", then finish again", nil
	}
	return pr.HeadSHA, "", nil
}

// readHeadIs returns the run's read head (its checkout's commit or its last read_pr's) when it is head, the head commit
// of PR number, or else why not, a clause that ends telling the agent to call read_pr. The error is a failing store.
func (s ToolSet) readHeadIs(ctx context.Context, number int, head string) (read, unread string, err error) {
	read, err = s.engine.Store.ReadHead(ctx, s.run.ID)
	if err != nil {
		return "", "", err
	}
	if read == "" {
		return "", fmt.Sprintf("no commit of pull request #%d is known to be the one you read; call read_pr to read "+
			"its diff", number), nil
	}
	if read != head {
		return "", fmt.Sprintf("you read %s but pull request #%d is now at %s; call read_pr to read the new diff",
			read, number, head), nil
	}
	return read, "", nil
}

// exitFor is the outcome, as the definition writes it, and the station the run's exit leads to, or why finish is
// refused: a station with one exit takes no outcome. At a station with outcomes, a missing or unknown outcome answers
// neither an exit nor a refusal.
func exitFor(station factory.Station, outcomeGiven bool, given string) (outcome, next, refusal string) {
	if len(station.Next.Outcomes) > 0 {
		if key, ok := matchOutcome(station.Next.Outcomes, given); ok {
			return key, station.Next.Outcomes[key], ""
		}
		return "", "", ""
	}
	if station.Next.Station == "" {
		return "", "", fmt.Sprintf("%s has no next station in the definition, so it cannot be finished", station.Name)
	}
	if outcomeGiven {
		return "", "", fmt.Sprintf("%s has one exit, %s, so finish takes no outcome; call finish again without it",
			station.Name, station.Next.Station)
	}
	return "", station.Next.Station, ""
}

// matchOutcome is the key of outcomes that given names, ignoring case, surrounding quotes and backticks, and trailing
// punctuation, as agents write them.
func matchOutcome(outcomes map[string]string, given string) (string, bool) {
	given = strings.TrimSpace(given)
	given = strings.TrimRight(given, ".,;:!?")
	given = strings.TrimSpace(strings.Trim(given, "\"'`"))
	given = strings.TrimRight(given, ".,;:!?")
	if given == "" {
		return "", false
	}
	for _, key := range slices.Sorted(maps.Keys(outcomes)) {
		if strings.EqualFold(key, given) {
			return key, true
		}
	}
	return "", false
}

// refuseOutcome answers a finish whose outcome is missing or unknown: the outcomes to pick from and the tries left,
// or, once they are used up, that the run has failed.
func refuseOutcome(box *finishBox, station factory.Station, given string) ToolResult {
	left, ok := box.refuseOutcome()
	if !ok {
		return runEnded
	}
	if left <= 0 {
		return ToolResult{
			Text: fmt.Sprintf("finish was called %d times without a valid outcome, so the run has failed "+
				"with %q. Stop now: end your turn without another tool call.", outcomeTries, NoValidOutcomeReason),
			IsError: true,
		}
	}
	problem := "finish needs an outcome."
	if strings.TrimSpace(given) != "" {
		problem = fmt.Sprintf("%q is not an outcome of %s.", given, station.Name)
	}
	tries := fmt.Sprintf("%d tries left", left)
	if left == 1 {
		tries = "1 try left"
	}
	return ToolResult{Text: fmt.Sprintf("%s outcome must be exactly one of:\n%s\nCall finish again with one of them; "+
		"%s before the run fails.", problem, outcomeLines(station), tries), IsError: true}
}

// limitResult answers a finish with outcome whose move arrives at arrives when every station on its way there,
// skipped or not, has used up its max_visits (full): a refusal naming arrives while another outcome of the station
// arrives at a station that has not, else the run failed with limitReason. limited is false when the move is open.
// The error is only a failing store.
func limitResult(ctx context.Context, s ToolSet, box *finishBox, outcome, arrives string, full bool) (
	result ToolResult, limited bool, err error,
) {
	if !full {
		return ToolResult{}, false, nil
	}
	maxVisits, _, err := s.full(ctx, arrives)
	if err != nil {
		return ToolResult{}, true, err
	}
	for _, other := range slices.Sorted(maps.Keys(s.station.Next.Outcomes)) {
		if other == outcome {
			continue
		}
		_, otherFull, err := s.finishArrival(ctx, other, s.station.Next.Outcomes[other])
		if err != nil {
			return ToolResult{}, true, err
		}
		if !otherFull {
			return ToolResult{Text: limitRefusal(s.station, arrives, maxVisits), IsError: true}, true, nil
		}
	}
	reason := limitReason(arrives)
	if !box.fail(reason) {
		return runEnded, true, nil
	}
	return ToolResult{
		Text: fmt.Sprintf("%s has reached its limit, and so has every other exit of %s, so the run has failed with %q. "+
			"Stop now: end your turn without another tool call.", stationTitle(arrives), stationTitle(s.station.Name),
			reason),
		IsError: true,
	}, true, nil
}

// full reports whether station has max_visits and the work item's visits to it that count, the visit at s.visiting
// among them, have reached it, raised by one for each visit granted past it. End, stations without max_visits and
// s.continuing are never full.
func (s ToolSet) full(ctx context.Context, station string) (maxVisits int, full bool, err error) {
	if station == factory.End {
		return 0, false, nil
	}
	_, st, ok := s.engine.findStation(s.run.Factory, station)
	if !ok || st.MaxVisits <= 0 || station == s.continuing {
		return 0, false, nil
	}
	visits, granted, err := s.engine.Store.CountedVisits(ctx, s.run.ID, station, limitReason(station))
	if err != nil {
		return 0, false, err
	}
	if station == s.visiting {
		visits++
	}
	return st.MaxVisits + granted, visits >= st.MaxVisits+granted, nil
}

// limitReason is the failure reason of a run whose every exit was full, next among them. A Retry of such a run gives
// next a fresh allowance, so the store finds those runs by this reason.
func limitReason(next string) string {
	return stationTitle(next) + " limit reached"
}

// limitRefusal answers a finish at station whose exit leads to full, which has had its maxVisits visits.
// Recreates limitRefusal of the old engine's FactoryTools at 723c29a5.
func limitRefusal(station factory.Station, full string, maxVisits int) string {
	visits := fmt.Sprintf("%d visits", maxVisits)
	if maxVisits == 1 {
		visits = "1 visit"
	}
	text := fmt.Sprintf("%s has reached its limit of %s (max_visits), so the ticket cannot go there again; "+
		"choose another exit", stationTitle(full), visits)
	if len(station.Next.Outcomes) == 0 {
		return text + "."
	}
	return text + ". The outcomes of " + station.Name + " are:\n" + outcomeLines(station)
}

// outcomeLines lists each outcome of station with the station it leads to, sorted, one per line.
func outcomeLines(station factory.Station) string {
	lines := make([]string, 0, len(station.Next.Outcomes))
	for _, outcome := range slices.Sorted(maps.Keys(station.Next.Outcomes)) {
		lines = append(lines, outcomeLine(outcome, station.Next.Outcomes[outcome]))
	}
	return strings.Join(lines, "\n")
}

func outcomeLine(outcome, next string) string {
	return fmt.Sprintf("- `%s`: the ticket goes to **%s**.", outcome, stationTitle(next))
}

// shortProblem is why short is not acceptable, worded for the agent to fix, or "" when it is.
func shortProblem(short string) string {
	n := utf8.RuneCountInString(short)
	switch {
	case strings.TrimSpace(short) == "":
		return `short must be a lower-case phrase of about 30 characters that says what happened, such as "PR #130 opened"`
	case n > shortLimit:
		return fmt.Sprintf("short is %d characters; keep it under about 30 (the most allowed is %d)", n, shortLimit)
	case strings.ContainsAny(short, "\n\r"):
		return "short must be one line"
	case markup.MatchString(short):
		return "short is plain text: no markup characters such as backticks, asterisks, underscores, brackets or " +
			"angle brackets"
	}
	return ""
}

// withNextLine is summary ending in the line "Next: **<title>**", replacing a "Next:" line the agent wrote at its end.
func withNextLine(summary, next string) string {
	kept := strings.TrimRightFunc(nextLine.ReplaceAllString(summary, ""), unicode.IsSpace)
	line := "Next: **" + stationTitle(next) + "**"
	if kept == "" {
		return line
	}
	return kept + "\n" + line
}

func stationTitle(name string) string {
	return workitem.StationTitle(name)
}

// finishSection is the "How to finish" section appended to the prompt, written from the station's exits.
func finishSection(station factory.Station) string {
	parts := []string{"## How to finish"}
	if len(station.Next.Outcomes) == 0 {
		parts = append(parts, fmt.Sprintf("Call `finish` once, as the last thing you do. It takes no outcome: "+
			"your work goes on to **%s**.", stationTitle(station.Next.Station)))
	} else {
		parts = append(parts, "Call `finish` once, as the last thing you do.",
			"`outcome` says what your work found and decides where the ticket goes next. It must be exactly one of:")
		parts = append(parts, outcomeLines(station))
	}
	parts = append(parts,
		"`summary` is one line that states the result as a fact. Do not write a \"Next:\" line; the factory adds it.",
		"`short` is a lower-case phrase under about 30 characters, plain text with no markup, shown on the "+
			"station's card. A longer or multi-line phrase is refused.",
		"If `finish` returns an error, read the reason and call it again.",
	)
	return strings.Join(parts, "\n\n")
}

func stringField(fields map[string]json.RawMessage, name string) string {
	var v string
	_ = json.Unmarshal(fields[name], &v)
	return v
}

func truncateRunes(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit])
}
