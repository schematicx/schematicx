package run

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/workitem"
)

// pendingReview is the review a finishing run hands in at station, not stored yet: whether it passes the PR's head.
type pendingReview struct {
	station string
	passes  bool
}

// moveToolSet is the tool set that judges the skips of a move of w by its run runID, as finish does for that run.
func (r *Runner) moveToolSet(w factory.WorkItem, runID int64) ToolSet {
	_, st, _ := r.findStation(w.Factory, w.Station)
	return ToolSet{run: factory.StationRun{
		RunningRun: factory.RunningRun{ID: runID, Letter: w.Letter, Number: w.Number, Repo: w.Repo},
		Factory:    w.Factory, Station: w.Station, RunStation: w.Station, Issue: github.IssueNumber(w.Ticket),
		TicketKey: ticketKey(w.Ticket),
	}, station: st, runner: r}
}

// finishArrival is where a finish with outcome toward next takes the work item, its own review counted as the latest
// of its station and its own visit toward that station's max_visits, and whether every station on the way has reached
// its max_visits. A station that waits_for something holds the work item instead, and its settled wait judges the
// skips of next again then.
func (s ToolSet) finishArrival(ctx context.Context, outcome, next string) (to factory.Arrival, full bool, err error) {
	judge := s
	judge.visiting = s.station.Name
	if s.station.IsReviewStation() && !s.station.Merges() {
		judge.pending = &pendingReview{station: s.station.Name, passes: s.approvesHead(outcome, next)}
	}
	return judge.arrival(ctx, next)
}

// arrival is where a move of s's work item by s's run into station takes it: past each station whose skip conditions
// all hold for that run, judged as the station's exit conditions are, on to that skip's target, whose own skip is
// judged next. A station already passed over stops the chain there, so skips that lead in a circle cannot loop. When
// the chain's last station has reached its max_visits, the move stops at the last station before it that has not, and
// full reports that none on the chain is open, the move then going to the last. The error is only a failing store.
func (s ToolSet) arrival(ctx context.Context, station string) (to factory.Arrival, full bool, err error) {
	chain := []string{station}
	var skipped []factory.Entry
	for station != factory.End && !slices.Contains(chain[:len(chain)-1], station) {
		next, ok := s.skipTo(ctx, station)
		if !ok {
			break
		}
		at := s.runner.now()
		entry, err := NewEntry(factory.KindEvent, factory.EventData{Event: factory.EventSkipped, At: formatTime(at), Station: station}, at)
		if err != nil {
			return factory.Arrival{}, false, fmt.Errorf("skip %s for %s: %w", station, workitem.Ref(s.run.Letter, s.run.Number), err)
		}
		skipped = append(skipped, entry)
		station = next
		chain = append(chain, station)
	}
	stop := len(chain) - 1
	for ; stop >= 0; stop-- {
		_, stationFull, err := s.full(ctx, chain[stop])
		if err != nil {
			return factory.Arrival{}, false, err
		}
		if !stationFull {
			break
		}
	}
	if full = stop < 0; full {
		stop = len(chain) - 1
	}
	station = chain[stop]
	return factory.Arrival{Station: station, Wait: s.runner.waitStation(s.run.Factory, station), Skipped: skipped[:stop]}, full,
		nil
}

// skipTo is the station station's skip leads to, when its conditions all hold for s's run now. A condition that fails
// to be judged, does not hold or still waits on GitHub lets the station run.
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
	}
	return st.Skip.To, true
}
