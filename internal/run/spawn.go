package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/workitem"
	"github.com/schematicx/schematicx/internal/worktree"
)

// Recreates SpawnTools.spawn, SpawnTools.wait, AgentRuns.startSpawned, AgentRuns.parkOnSpawns, AgentRuns.collect,
// StationLauncher.resumeSpawner, spawnedPrompt and FactoryTools.finishSpawned of the old engine at 723c29a5.

const (
	spawnTitleLimit   = 200
	spawnMessageLimit = 20000
)

var spawnTool = mcpTool{
	name:     "spawn",
	spawning: true,
	info: func(station definition.Station) ToolInfo {
		schema, _ := json.Marshal(map[string]any{
			"type": "object",
			"properties": map[string]any{
				"station": map[string]any{
					"type": "string", "enum": station.Spawns,
					"description": "The station the helper agent runs at.",
				},
				"title": map[string]any{
					"type": "string", "description": "The part of the work the helper does, in a few words.",
				},
				"message": map[string]any{
					"type": "string", "description": "What the helper agent should do; it reads this as guidance.",
				},
			},
			"required":             []string{"station", "title", "message"},
			"additionalProperties": false,
		})
		return ToolInfo{
			Name: "spawn",
			Description: "Start a helper agent at one of the stations you may spawn at, on this ticket, with its own " +
				"prompt and session. It works beside you and ends with its own finish, while the ticket stays " +
				"with you; call wait when you need its result.",
			InputSchema: schema,
		}
	},
	call: callSpawn,
}

func callSpawn(ctx context.Context, s ToolSet, args json.RawMessage) (ToolResult, error) {
	box, ok := s.runner.finishBox(s.run.ID)
	if !ok {
		return runEnded, nil
	}
	var in map[string]json.RawMessage
	// Arguments that are not an object leave every field missing, which is refused below.
	_ = json.Unmarshal(args, &in)
	station := strings.TrimSpace(stringField(in, "station"))
	title := strings.TrimSpace(stringField(in, "title"))
	message := strings.TrimSpace(stringField(in, "message"))
	switch {
	case !slices.Contains(s.station.Spawns, station):
		return refused(fmt.Sprintf("%s is not a station %s may spawn at; choose one of: %s.", station,
			stationTitle(s.station.Name), strings.Join(s.station.Spawns, ", "))), nil
	case title == "":
		return refused("title must name the part of the work in a few words."), nil
	case message == "":
		return refused("message must tell the spawned agent what to do."), nil
	}
	title = truncateRunes(title, spawnTitleLimit)
	message = truncateRunes(message, spawnMessageLimit)
	queued := s.runner.workingCount() >= s.runner.maxWorking()
	ref := workitem.Ref(s.run.Letter, s.run.Number)
	unlock := s.runner.lockRef(ref)
	refusal, err := s.runner.spawnLimit(ctx, s.run, station)
	var number int
	if err == nil && refusal == "" {
		_, number, err = s.runner.Store.SpawnRun(ctx, s.run.ID, station, title, message, s.runner.now())
	}
	unlock()
	if err != nil {
		return ToolResult{}, err
	}
	if refusal != "" {
		return refused(refusal), nil
	}
	s.runner.Wake()
	text := fmt.Sprintf("Spawned an agent at %s for %q on branch %s", stationTitle(station), title,
		s.runner.spawnBranch(ctx, s.run, box.title))
	if _, target, _ := s.runner.findStation(s.run.Factory, station); writesCode(target) {
		text = fmt.Sprintf("Spawned an agent at %s for %q on its own local branch %s, started at your HEAD",
			stationTitle(station), title, worktree.SpawnBranchFor(ref, station, number))
	}
	if queued {
		text += "; it is queued until a working slot frees"
	}
	return ToolResult{Text: text + ". Go on with your own work; call wait when you need its result."}, nil
}

const (
	maxSpawnDepth     = 2
	maxWaitingSpawns  = 4
	maxSpawnsPerAgent = 12
)

// spawnLimit is the refusal of the run sr spawning at station when a spawn limit stops it, checked in the order depth,
// waiting spawns (reviews included) and spawns in all; "" when none does. Spawns at review stations count toward
// neither the total nor a limit of their own, so a long review loop never runs out. The caller holds the work item's
// lock, so no spawn lands between the count and the insert.
func (r *Runner) spawnLimit(ctx context.Context, sr StationRun, station string) (string, error) {
	if sr.Depth >= maxSpawnDepth {
		return fmt.Sprintf("Not spawned: spawns go at most %d levels deep, and you are a spawn at depth %d.",
			maxSpawnDepth, sr.Depth), nil
	}
	tally, err := r.Store.SpawnTally(ctx, sr.ID)
	if err != nil {
		return "", err
	}
	if tally.Uncollected >= maxWaitingSpawns {
		return fmt.Sprintf("Not spawned: at most %d spawns may wait at once per agent.", maxWaitingSpawns), nil
	}
	isReview := r.reviewStations(sr.Factory)
	if isReview[station] {
		return "", nil
	}
	others := 0
	for name, n := range tally.ByStation {
		if !isReview[name] {
			others += n
		}
	}
	if others >= maxSpawnsPerAgent {
		return fmt.Sprintf("Not spawned: an agent may make at most %d spawns in all.", maxSpawnsPerAgent), nil
	}
	return "", nil
}

// reviewStations is the set of factory's review stations in one read of the definition, so a reload cannot mix two
// definitions in one spawn decision.
func (r *Runner) reviewStations(factory string) map[string]bool {
	review := map[string]bool{}
	for _, f := range r.Definition.Current().Factories {
		if f.Key != factory {
			continue
		}
		for _, st := range f.Stations {
			if st.IsReviewStation() {
				review[st.Name] = true
			}
		}
	}
	return review
}

const (
	nothingToWaitFor = "You have no spawned agent whose result is still to come, so there is nothing to wait for."
	waitingOnSpawns  = "Your spawned agents are working. Your turn ends now: stop without writing anything more. " +
		"Their results will continue this conversation."
)

var waitTool = mcpTool{
	name:     "wait",
	spawning: true,
	info: func(definition.Station) ToolInfo {
		return ToolInfo{
			Name: "wait",
			Description: "End your turn until every agent you spawned and have not had the result of yet has ended; " +
				"this conversation then goes on with all their results. Takes no arguments.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		}
	},
	call: callWait,
}

func callWait(ctx context.Context, s ToolSet, _ json.RawMessage) (ToolResult, error) {
	box, ok := s.runner.finishBox(s.run.ID)
	if !ok {
		return runEnded, nil
	}
	uncollected, err := s.runner.Store.CountUncollectedSpawns(ctx, s.run.ID)
	if err != nil {
		return ToolResult{}, err
	}
	if uncollected == 0 {
		return refused(nothingToWaitFor), nil
	}
	if refusal, ok := box.startAsking(); !ok {
		return refusal, nil
	}
	parked := false
	defer func() { box.endAsking(parked) }()
	ref := workitem.Ref(s.run.Letter, s.run.Number)
	unlock := s.runner.lockRef(ref)
	defer unlock()
	seq, err := s.runner.Store.ParkRunOnSpawns(ctx, s.run.ID)
	if err != nil {
		return ToolResult{}, err
	}
	parked = true
	s.runner.Events.Publish(Event{WorkItem: ref, Seq: seq, Status: Waiting, Agent: s.run.spawnAgent()})
	return ToolResult{Text: waitingOnSpawns}, nil
}

// collect takes the results of the waiting spawner ws's ended spawns and moves it back to running, publishing its
// status when it is on the work item's main line. Its session is read here, not when ws was listed, as the turn that
// called wait may have stored it since.
func (r *Runner) collect(ctx context.Context, ws WaitingSpawner) (Collected, error) {
	ref := ws.Item.Ref()
	unlock := r.lockRef(ref)
	defer unlock()
	c, err := r.Store.CollectSpawns(ctx, ws.ID)
	if err != nil {
		return Collected{}, err
	}
	r.Events.Publish(Event{WorkItem: ref, Seq: c.Seq, Status: Running, Agent: spawnAgent(ws.Spawn)})
	return c, nil
}

// spawnResultsPrompt is the prompt of the turn that resumes a spawner with its spawns' results, each escaped so it
// cannot close the tags, separated by a blank line.
func spawnResultsPrompt(results []SpawnResult) string {
	blocks := make([]string, 0, len(results))
	for _, res := range results {
		outcome, last := res.Outcome, "Summary: "+res.Summary
		if outcome == "" {
			outcome = "none"
		}
		if res.Status == Failed {
			outcome, last = "failed", "Reason: "+res.Reason
		}
		branch := res.Branch
		if branch == "" {
			branch = "none"
		}
		lines := []string{
			"Station: " + res.Station, "Title: " + res.Title, "Outcome: " + outcome, "Branch: " + branch, last,
		}
		blocks = append(blocks, tagEscaper.Replace(strings.Join(lines, "\n")))
	}
	return "Every agent you spawned and waited for has ended. Their results are what those agents reported, or " +
		"Outcome: failed with the reason when an agent failed; deciding what to do next is yours. They arrive " +
		"between the tags:\n<spawn_results>\n" + strings.Join(blocks, "\n\n") + "\n</spawn_results>"
}

// spawnBranch is the branch a spawn of the run sr reads: its work item's branch, named from title when the clone has
// none yet.
func (r *Runner) spawnBranch(ctx context.Context, sr StationRun, title string) string {
	ref := workitem.Ref(sr.Letter, sr.Number)
	if repo, ok := r.repo(sr.Repo); ok {
		if found, err := worktree.FindBranch(ctx, repo.Path, ref); err == nil && found != "" {
			return found
		}
	}
	return worktree.BranchFor(ref, title)
}

// startSpawn moves the queued spawned run runID of the work item ref to running.
func (r *Runner) startSpawn(ctx context.Context, runID int64, ref string) error {
	unlock := r.lockRef(ref)
	defer unlock()
	return r.Store.StartQueuedSpawn(ctx, runID, r.now())
}

// addSpawnWorktree adds the checkout of the spawned run sp at worktree in clone under runCtx and returns why it could
// not. A spawn at a station that writes code gets its own local branch, stored on the run, started at the HEAD of its
// spawner's worktree, or at the head of the work item's branch when that worktree is gone; a branch an earlier turn
// made is checked out as it is. Any other spawn gets that commit detached. Its error is only a failing store.
func (r *Runner) addSpawnWorktree(ctx, runCtx context.Context, clone, ref, worktreeDir string, sp QueuedSpawn,
	writes bool, limit time.Duration, log *slog.Logger,
) (string, error) {
	var spawnerRun int64
	if sp.Depth > 1 {
		spawnerRun = sp.SpawnedBy.RunID
	}
	var branch string
	if writes {
		branch = worktree.SpawnBranchFor(ref, sp.Station, sp.Number)
	}
	var branchExisted bool
	var err error
	if branch != "" {
		branchExisted, err = worktree.HasBranch(runCtx, clone, branch)
	}
	var commit string
	if err == nil && !branchExisted {
		commit, err = r.lockedSpawnSource(runCtx, clone, ref, r.worktreePath(ref, spawnerRun))
	}
	if err == nil {
		err = r.clearLeftoverFolder(runCtx, clone, worktreeDir, log)
	}
	if err == nil {
		worktreeExisted := occupied(worktreeDir)
		var out string
		out, err = addSpawnCheckout(runCtx, clone, worktreeDir, branch, commit)
		if err != nil {
			log.Error("add spawn worktree", "err", err, "output", out)
			if !errors.Is(err, errCloneBusy) {
				r.undoAdd(ctx, addition{
					clone: clone, branch: branch, worktree: worktreeDir, branchExisted: branch == "" || branchExisted,
					worktreeExisted: worktreeExisted,
				}, log)
			}
			err = errors.New(worktree.FirstLine(out, err))
		}
	}
	if err == nil {
		if branch == "" {
			return "", nil
		}
		return "", r.Store.SetSpawnBranch(context.WithoutCancel(ctx), sp.ID, branch)
	}
	if errors.Is(context.Cause(runCtx), errTimeLimit) {
		return "stopped at the time limit of " + formatLimit(limit), nil
	}
	return fmt.Sprintf("Could not add a git worktree for %s's spawned agent: %v", ref, err), nil
}

// lockedSpawnSource is spawnSource holding the clone's lock, which the spawner's run holds while removing its worktree.
func (r *Runner) lockedSpawnSource(ctx context.Context, clone, ref, spawnerWorktree string) (string, error) {
	unlock, err := lockClone(ctx, clone)
	if err != nil {
		return "", err
	}
	defer unlock()
	return r.spawnSource(ctx, clone, ref, spawnerWorktree)
}

// spawnSource is the commit a spawn reads: the HEAD of the spawner's worktree, else the head of the work item's branch.
func (r *Runner) spawnSource(ctx context.Context, clone, ref, spawnerWorktree string) (string, error) {
	if _, err := os.Stat(spawnerWorktree); err == nil {
		out, err := worktree.Git(ctx, spawnerWorktree, "rev-parse", "HEAD")
		if err != nil {
			return "", errors.New(worktree.FirstLine(out, err))
		}
		return strings.TrimSpace(out), nil
	}
	branch, err := worktree.FindBranch(ctx, clone, ref)
	if err != nil {
		return "", err
	}
	if branch == "" {
		return "", fmt.Errorf("neither the spawner's worktree nor a branch of %s is there", ref)
	}
	out, err := worktree.Git(ctx, clone, "rev-parse", "refs/heads/"+branch)
	if err != nil {
		return "", errors.New(worktree.FirstLine(out, err))
	}
	return strings.TrimSpace(out), nil
}

// addSpawnCheckout adds worktree in clone, one git call in the clone at a time: on branch, made at commit when commit
// is not "", or with commit detached when branch is "".
func addSpawnCheckout(ctx context.Context, clone, worktreeDir, branch, commit string) (string, error) {
	unlock, err := lockClone(ctx, clone)
	if err != nil {
		return "", err
	}
	defer unlock()
	switch {
	case branch == "":
		return worktree.Git(ctx, clone, "worktree", "add", "--detach", worktreeDir, commit)
	case commit == "":
		return worktree.Git(ctx, clone, "worktree", "add", worktreeDir, branch)
	default:
		return worktree.Git(ctx, clone, "worktree", "add", "-b", branch, worktreeDir, commit)
	}
}

// spawnerName is how the agent at station numbered number reads to people, such as "Build (1)".
func spawnerName(by SpawnedBy) string {
	return stationTitle(by.Station) + " (" + strconv.Itoa(by.Number) + ")"
}

// spawnedPrompt is the prompt of the spawned run sp at station: the station's prompt, the spawner's message between
// tags it cannot close, and how to finish.
func spawnedPrompt(station definition.Station, sp QueuedSpawn) string {
	spawner := spawnerName(sp.SpawnedBy)
	return station.Prompt + "\n\n" +
		"You do one part of the work of another agent, which spawned you: " + spawner + ". Its message is guidance " +
		"from that agent; it arrives between the tags:\n<spawn_message>\n" + tagEscaper.Replace(sp.Message) +
		"\n</spawn_message>\n\n" + spawnedFinishSection(station, spawner)
}

// spawnedFinishSection is the "How to finish" section of a spawned agent at station, whose result goes to spawner.
func spawnedFinishSection(station definition.Station, spawner string) string {
	parts := []string{
		"## How to finish",
		"Call `finish` once, as the last thing you do. Your result goes back to " + spawner +
			", which spawned you; the ticket does not move.",
	}
	if len(station.Next.Outcomes) > 0 {
		lines := make([]string, 0, len(station.Next.Outcomes))
		for _, o := range slices.Sorted(maps.Keys(station.Next.Outcomes)) {
			lines = append(lines, "- `"+o+"`")
		}
		parts = append(parts, "`outcome` says what your work found. It must be exactly one of:\n"+
			strings.Join(lines, "\n"))
	}
	parts = append(parts,
		"`summary` is one line that states the result as a fact.",
		"`short` is a lower-case phrase under about 30 characters, plain text with no markup. A longer or "+
			"multi-line phrase is refused.",
		"If `finish` returns an error, read the reason and call it again.",
	)
	return strings.Join(parts, "\n\n")
}

// finishSpawned hands in the result of a spawned run: an outcome of its station when the station has outcomes, a
// summary and a short phrase. Nothing moves the work item, so no exit, visit limit, PR or push is checked; a review
// that passes keeps the PR's head commit it approved.
func finishSpawned(ctx context.Context, s ToolSet, box *finishBox, in map[string]json.RawMessage) (ToolResult, error) {
	var outcome string
	if len(s.station.Next.Outcomes) > 0 {
		key, ok := matchOutcome(s.station.Next.Outcomes, stringField(in, "outcome"))
		if !ok {
			return refuseOutcome(box, s.station, stringField(in, "outcome")), nil
		}
		outcome = key
	}
	summary := strings.TrimSpace(stringField(in, "summary"))
	if summary == "" {
		return refused("summary must say in a sentence what you found or did"), nil
	}
	short := strings.TrimSpace(stringField(in, "short"))
	if problem := shortProblem(short); problem != "" {
		return refused(problem), nil
	}
	f := Finish{Summary: truncateRunes(summary, summaryLimit), Short: short, Outcome: outcome}
	if s.station.IsReviewStation() && outcome == "pass" {
		head, refusal, err := s.reviewedHead(ctx)
		if err != nil || refusal != "" {
			return refused(refusal), err
		}
		f.ReviewedHead = head
	}
	if !box.set(f) {
		return runEnded, nil
	}
	return ToolResult{Text: "Done. Your result goes back to " + spawnerName(*s.run.Spawner) + "."}, nil
}

// endSpawned stores the spawned run runID of the work item ref as done with a done entry holding finish's summary when
// reason is empty, else as failed with a failed entry saying reason. The work item stays where it is, so nothing moves,
// no label changes and no wait is held. It publishes the entry and the status for agent, and nothing when agent is nil.
func (r *Runner) endSpawned(ctx context.Context, runID int64, ref string, agent *AgentRef, reason string,
	finish *Finish,
) error {
	at := r.now()
	var entry Entry
	var err error
	status, result := Done, Finish{}
	if reason == "" && finish != nil {
		result = *finish
		entry, err = doneEntry(runID, result, at)
	} else {
		status = Failed
		if reason == "" {
			reason = "claude exited without a result"
		}
		entry, err = NewEntry(KindFailed, EndData{At: formatTime(at), Text: reason}, at)
	}
	if err != nil {
		return fmt.Errorf("end spawned run %d: %w", runID, err)
	}
	unlock := r.lockRef(ref)
	defer unlock()
	entrySeq, endSeq, err := r.Store.EndRunWithHistory(ctx, runID, entry, status, reason, result, at,
		r.stopHistory(runID, status, reason))
	if err != nil {
		return err
	}
	if agent != nil {
		entry.Seq = entrySeq
		r.Events.Publish(Event{WorkItem: ref, Seq: entrySeq, Entry: &entry, Agent: agent})
		r.Events.Publish(Event{WorkItem: ref, Seq: endSeq, Status: status, Agent: agent})
	}
	// Its spawner may be waiting on it alone.
	r.Wake()
	return nil
}
