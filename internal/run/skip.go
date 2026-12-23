package run

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/workitem"
)

// pendingReview is the review a finishing run hands in at station, not stored yet: whether it passes the PR's head.
type pendingReview struct {
	station string
	passes  bool
}

// moveToolSet is the tool set that judges the skips of a move of w by its run runID, as finish does for that run.
func (r *Runner) moveToolSet(w workitem.WorkItem, runID int64) ToolSet {
	_, st, _ := r.findStation(w.Factory, w.Station)
	return ToolSet{run: StationRun{
		RunningRun: RunningRun{ID: runID, Letter: w.Letter, Number: w.Number, Repo: w.Repo},
		Factory:    w.Factory, Station: w.Station, RunStation: w.Station, Issue: w.Issue,
	}, station: st, runner: r}
}

// finishArrival is where a finish with outcome toward next takes the work item, its own review counted as the latest
// of its station. A station that waits_for something holds the work item instead, and its settled wait judges the
// skips of next then.
func (s ToolSet) finishArrival(ctx context.Context, outcome, next string) (Arrival, error) {
	if s.station.WaitsFor != "" && next != s.station.Name {
		return Arrival{Station: next}, nil
	}
	judge := s
	if s.station.IsReviewStation() && !s.station.Merges() {
		judge.pending = &pendingReview{station: s.station.Name, passes: s.approvesHead(outcome, next)}
	}
	return judge.arrival(ctx, next)
}

// arrival is where a move of s's work item by s's run into station takes it: past each station whose skip conditions
// all hold for that run, judged as the station's exit conditions are, on to that skip's target, whose own skip is
// judged next. A station already passed over stops the chain there, so skips that lead in a circle cannot loop.
func (s ToolSet) arrival(ctx context.Context, station string) (Arrival, error) {
	var skipped []Entry
	var passed []string
	for station != End && !slices.Contains(passed, station) {
		to, ok := s.skipTo(ctx, station)
		if !ok {
			break
		}
		at := s.runner.now()
		entry, err := NewEntry(KindEvent, EventData{Event: EventSkipped, At: formatTime(at), Station: station}, at)
		if err != nil {
			return Arrival{}, fmt.Errorf("skip %s for %s: %w", station, workitem.Ref(s.run.Letter, s.run.Number), err)
		}
		skipped = append(skipped, entry)
		passed = append(passed, station)
		station = to
	}
	return Arrival{Station: station, Wait: s.runner.waitStation(s.run.Factory, station), Skipped: skipped}, nil
}

// skipTo is the station station's skip leads to, when its conditions all hold for s's run now and that station has
// not reached its max_visits. A condition that fails to be judged, does not hold or still waits on GitHub, or a full
// target, lets the station run.
func (s ToolSet) skipTo(ctx context.Context, station string) (string, bool) {
	_, st, found := s.runner.findStation(s.run.Factory, station)
	if !found || st.Skip == nil || st.Skip.When == nil {
		return "", false
	}
	judge := s
	judge.run.Station, judge.run.RunStation, judge.station = station, station, st
	log := s.runner.Logger.With("work_item", workitem.Ref(s.run.Letter, s.run.Number), "station", station)
	pr, err := judge.workItemPR(ctx, st.Skip.When)
	var unmet []string
	var hold exitHold
	if err == nil {
		unmet, hold, err = judge.requiresOn(ctx, st.Skip.When, pr)
	}
	var full bool
	if err == nil && len(unmet) == 0 && hold.waitFor == "" {
		_, full, err = s.full(ctx, st.Skip.To)
	}
	switch {
	case err != nil:
		log.Error("judge the skip conditions of a station; the station runs", "err", err)
		return "", false
	case len(unmet) > 0:
		log.Info("the skip conditions of the station are not met; the station runs", "unmet", strings.Join(unmet, "; "))
		return "", false
	case hold.waitFor != "":
		log.Info("the skip conditions of the station wait for GitHub; the station runs", "why", hold.why)
		return "", false
	case full:
		log.Info("the station a skip leads to has reached its max_visits; the station runs", "to", st.Skip.To)
		return "", false
	}
	return st.Skip.To, true
}
