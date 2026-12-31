package factory

import (
	"maps"
	"slices"
)

// Edge kinds: next follows a station's next, spawn goes to a station it spawns.
const (
	EdgeNext  = "next"
	EdgeSpawn = "spawn"
)

// Station kinds: an agent runs at an agent station, a wait station only waits.
const (
	KindAgent = "agent"
	KindWait  = "wait"
)

// Edge is a line on the factory's map from one station to another, or to end.
type Edge struct {
	From    string
	To      string
	Outcome string
	Kind    string
}

// Kind is KindWait for a wait station, else KindAgent.
func (s Station) Kind() string {
	if s.IsWaitStation() {
		return KindWait
	}
	return KindAgent
}

// Edges are the factory's lines in station order: for each station one next edge per target, an outcome's in outcome
// order, then one spawn edge per station it spawns. A station only spawns reach, one without starts_on that no other
// station's next leads to, has its next edges left out: its finish never moves the work item.
func (f Factory) Edges() []Edge {
	var edges []Edge
	for _, station := range f.Stations {
		if !f.onlySpawned(station) {
			edges = append(edges, nextEdges(station)...)
		}
		for _, spawned := range station.Spawns {
			edges = append(edges, Edge{From: station.Name, To: spawned, Kind: EdgeSpawn})
		}
	}
	return edges
}

func nextEdges(station Station) []Edge {
	if station.Next.Outcomes == nil {
		if station.Next.Station == "" {
			return nil
		}
		return []Edge{{From: station.Name, To: station.Next.Station, Kind: EdgeNext}}
	}
	edges := make([]Edge, 0, len(station.Next.Outcomes))
	for _, outcome := range slices.Sorted(maps.Keys(station.Next.Outcomes)) {
		edges = append(edges, Edge{
			From: station.Name, To: station.Next.Outcomes[outcome], Outcome: outcome, Kind: EdgeNext,
		})
	}
	return edges
}

func (f Factory) onlySpawned(station Station) bool {
	if !station.StartsOn.IsZero() {
		return false
	}
	for _, other := range f.Stations {
		if other.Name == station.Name {
			continue
		}
		for _, edge := range nextEdges(other) {
			if edge.To == station.Name {
				return false
			}
		}
	}
	return true
}

// IsZero reports whether the station starts on nothing: no label, schedule, repos or manual start.
func (s StartsOn) IsZero() bool {
	return s.Label == "" && s.Schedule == "" && len(s.Repos) == 0 && !s.Manual
}

// repoTools are the tools that write in a working copy or work on a pull request.
var repoTools = []string{
	"Edit", "Write", "Bash",
	"open_pr", "push_branch", "read_pr", "review_pr", "comment_pr", "answer_thread", "merge_pr", "merge_subissue",
}

// NeedsRepo reports whether a work item needs a repo at the station: it lists a tool that writes in a working copy or
// works on a pull request, it waits for something on a pull request, or every exit requires something of one.
func (s Station) NeedsRepo() bool {
	return slices.ContainsFunc(repoTools, s.Lists) || WaitingOn(s.WaitsFor) == "github" || s.exitsNeedPR()
}

// exitsNeedPR reports whether every exit of the station requires review threads, checks or approvals, which are only
// read on a pull request. A station with no exit leaves to none, so it needs none.
func (s Station) exitsNeedPR() bool {
	outcomes := slices.Collect(maps.Keys(s.Next.Outcomes))
	if s.Next.Station != "" {
		outcomes = append(outcomes, "")
	}
	if len(outcomes) == 0 {
		return false
	}
	for _, outcome := range outcomes {
		if !s.Next.ExitRequires(outcome).needsPR() {
			return false
		}
	}
	return true
}

// needsPR reports whether the conditions can only hold on a pull request: an approval is a review of one.
func (r *Requires) needsPR() bool {
	return r != nil && (r.ThreadsAnswered || r.ChecksPassed || len(r.Approved) > 0)
}
