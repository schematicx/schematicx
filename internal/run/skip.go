package run

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/workitem"
)

// arrival is where a finish of run runID sending w to station takes it: past each station whose skip conditions all
// hold, judged for w's run as the station's exit conditions are, on to that skip's target, whose own skip is judged
// next. A station already passed over stops the chain there, so skips that lead in a circle cannot loop.
func (r *Runner) arrival(ctx context.Context, w workitem.WorkItem, runID int64, station string) (Arrival, error) {
	var skipped []Entry
	var passed []string
	for station != End && !slices.Contains(passed, station) && r.skips(ctx, w, runID, station) {
		_, st, _ := r.findStation(w.Factory, station)
		at := r.now()
		entry, err := NewEntry(KindEvent, EventData{Event: EventSkipped, At: formatTime(at), Station: station}, at)
		if err != nil {
			return Arrival{}, fmt.Errorf("skip %s for %s: %w", station, w.Ref(), err)
		}
		skipped = append(skipped, entry)
		passed = append(passed, station)
		station = st.Skip.To
	}
	return Arrival{Station: station, Wait: r.waitStation(w.Factory, station), Skipped: skipped}, nil
}

// skips reports whether station has a skip whose conditions all hold for w's run runID now. A condition that fails to
// be judged, does not hold or still waits on GitHub lets the station run.
func (r *Runner) skips(ctx context.Context, w workitem.WorkItem, runID int64, station string) bool {
	_, st, found := r.findStation(w.Factory, station)
	if !found || st.Skip == nil || st.Skip.When == nil {
		return false
	}
	s := ToolSet{run: StationRun{
		RunningRun: RunningRun{ID: runID, Letter: w.Letter, Number: w.Number, Repo: w.Repo},
		Factory:    w.Factory, Station: station, RunStation: station, Issue: w.Issue,
	}, station: st, runner: r}
	log := r.Logger.With("work_item", w.Ref(), "station", station)
	pr, err := s.workItemPR(ctx, st.Skip.When)
	var unmet []string
	var hold exitHold
	if err == nil {
		unmet, hold, err = s.requiresOn(ctx, st.Skip.When, pr)
	}
	switch {
	case err != nil:
		log.Error("judge the skip conditions of a station; the station runs", "err", err)
		return false
	case len(unmet) > 0:
		log.Info("the skip conditions of the station are not met; the station runs", "unmet", strings.Join(unmet, "; "))
		return false
	case hold.waitFor != "":
		log.Info("the skip conditions of the station wait for GitHub; the station runs", "why", hold.why)
		return false
	}
	return true
}
