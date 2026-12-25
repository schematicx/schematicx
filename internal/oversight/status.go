package oversight

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/store"
	"github.com/schematicx/schematicx/internal/workitem"
)

// FactoryStatus is the counts of one factory's work items that factory_status answers.
type FactoryStatus struct {
	Key             string `json:"key"`
	Name            string `json:"name"`
	Running         int    `json:"running"`
	WaitingOnPerson int    `json:"waitingOnPerson"`
	Failed          int    `json:"failed"`
	Stalled         int    `json:"stalled"`
}

func callFactoryStatus(ctx context.Context, o *Oversight, args json.RawMessage) (run.ToolResult, error) {
	if !noArgs(args) {
		return run.ToolResult{Text: "factory_status takes no arguments.", IsError: true}, nil
	}
	statuses, err := o.FactoryStatus(ctx)
	if err != nil {
		return run.ToolResult{}, err
	}
	// Read before the count: Pause waits for every admission, so a paused answer counts each agent admitted before it.
	p, paused := o.runner.Paused()
	agents, err := o.runningAgents(ctx)
	if err != nil {
		return run.ToolResult{}, fmt.Errorf("factory status: %w", err)
	}
	answer := map[string]any{"factories": statuses, "runningAgents": agents, "paused": false}
	if paused {
		answer["paused"] = true
		answer["pausedSince"] = formatTime(p.Since)
		answer["pausedBy"] = p.Connection
		answer["pauseReason"] = p.Reason
	}
	text, err := json.Marshal(answer)
	if err != nil {
		return run.ToolResult{}, fmt.Errorf("factory status: %w", err)
	}
	return run.ToolResult{Text: string(text)}, nil
}

// runningAgents counts again while a turn registered during the count: one that started and parked its run meanwhile
// is in neither the turns read before nor the stored count.
func (o *Oversight) runningAgents(ctx context.Context) (int, error) {
	active := o.runner.ActiveRuns()
	for {
		n, err := o.workItems.RunningAgents(ctx, active)
		if err != nil {
			return 0, err
		}
		added := false
		for _, id := range o.runner.ActiveRuns() {
			if !slices.Contains(active, id) {
				active = append(active, id)
				added = true
			}
		}
		if !added {
			return n, nil
		}
	}
}

func noArgs(args json.RawMessage) bool {
	if len(args) == 0 || string(args) == "null" {
		return true
	}
	var fields map[string]json.RawMessage
	return json.Unmarshal(args, &fields) == nil && len(fields) == 0
}

// FactoryStatus counts each factory's work items by state, factories in definition order.
func (o *Oversight) FactoryStatus(ctx context.Context) ([]FactoryStatus, error) {
	items, err := o.workItems.ListWorkItemsWithRuns(ctx)
	if err != nil {
		return nil, fmt.Errorf("factory status: %w", err)
	}
	factories := o.definition.Current().Factories
	statuses := make([]FactoryStatus, 0, len(factories))
	byLetter := make(map[string]int, len(factories))
	for i, f := range factories {
		statuses = append(statuses, FactoryStatus{Key: f.Key, Name: f.Name})
		byLetter[workitem.NormalLetter(f.Letter)] = i
	}
	for _, item := range items {
		i, ok := byLetter[workitem.NormalLetter(item.Item.Letter)]
		if !ok {
			continue
		}
		s := &statuses[i]
		switch stateOf(item) {
		case stateEnded:
		case stateRunning:
			s.Running++
		case stateWaitingOnPerson:
			s.WaitingOnPerson++
		case stateFailed:
			s.Failed++
		case stateStalled:
			s.Stalled++
		}
	}
	return statuses, nil
}

type state int

const (
	stateEnded state = iota
	stateRunning
	stateWaitingOnPerson
	stateFailed
	stateStalled
)

func stateOf(item store.WorkItemRun) state {
	r := item.Run
	switch {
	case item.Item.Ended:
		return stateEnded
	case item.WaitFor != "", item.AskingStation != "":
		return stateWaitingOnPerson
	case r == nil:
		return stateRunning
	}
	switch r.Status {
	case run.Running, run.Queued:
		return stateRunning
	case run.Waiting:
		if r.WaitsOnSpawns {
			return stateRunning
		}
		return stateWaitingOnPerson
	case run.Failed:
		return stateFailed
	case run.Done:
		return stateStalled
	default:
		return stateStalled
	}
}
