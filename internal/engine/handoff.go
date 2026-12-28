package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/factory"
)

// newHandoff is what a work item's earlier agents, in start order, hand to its next agent: the latest done agent's
// finish and a line per earlier agent. A work item without a done earlier agent has no handoff.
func newHandoff(earlier []factory.Agent) (factory.HandoffData, bool) {
	prev, ok := handoffSource(earlier)
	if !ok {
		return factory.HandoffData{}, false
	}
	lines := make([]string, 0, len(earlier))
	for _, a := range earlier {
		lines = append(lines, fmt.Sprintf("%s (%d): %s", stationTitle(a.Station), a.Number, a.Finish.Short))
	}
	return factory.HandoffData{
		From:    stationTitle(prev.Station),
		At:      formatTime(prev.EndedAt),
		Text:    prev.Finish.Summary,
		Outcome: prev.Finish.Outcome,
		Earlier: lines,
	}, true
}

// handoffSource is the latest of earlier whose latest run is done, the agent a handoff is written from.
func handoffSource(earlier []factory.Agent) (factory.Agent, bool) {
	for _, a := range slices.Backward(earlier) {
		if a.Status == factory.RunDone {
			return a, true
		}
	}
	return factory.Agent{}, false
}

// heldConflict is the PR whose conflict with its base ended the hold of the run the handoff from earlier is written
// from, 0 when that run is at a station other than w's or its last event is no conflict.
func (r *Engine) heldConflict(ctx context.Context, w factory.WorkItem, earlier []factory.Agent) (int, error) {
	prev, ok := handoffSource(earlier)
	if !ok || prev.Station != w.Station {
		return 0, nil
	}
	entries, err := r.Store.RunEntries(ctx, prev.RunID)
	if err != nil {
		return 0, fmt.Errorf("read the entries of run %d: %w", prev.RunID, err)
	}
	for _, e := range slices.Backward(entries) {
		if e.Kind != factory.KindEvent {
			continue
		}
		var data factory.EventData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return 0, fmt.Errorf("read the event of run %d: %w", prev.RunID, err)
		}
		if data.Event != factory.EventConflict {
			return 0, nil
		}
		return data.PR, nil
	}
	return 0, nil
}

// handoffBlock is the <handoff> block of the prompt, written from h.
func handoffBlock(h factory.HandoffData) string {
	var b strings.Builder
	b.WriteString("<handoff>\n")
	fmt.Fprintf(&b, "The previous agent, at %s, finished at %s.\n\n", h.From, h.At)
	b.WriteString("Its summary:\n" + h.Text + "\n")
	if h.Outcome != "" {
		b.WriteString("\nIts outcome: " + h.Outcome + "\n")
	}
	if h.Conflict != 0 {
		fmt.Fprintf(&b, "\nThe hold ended because pull request #%d had conflicts with its base, and GitHub will not "+
			"merge it while it does, whatever approves it. If it still has them, resolve the conflict or pick another "+
			"exit.\n", h.Conflict)
	}
	b.WriteString("\nAgents on this work item so far, in start order:\n")
	for _, line := range h.Earlier {
		b.WriteString("- " + line + "\n")
	}
	b.WriteString("</handoff>")
	return b.String()
}

// freshPrompt is the prompt of a fresh session of station for w: the station's prompt, the issue, the handoff when it
// is not nil, the person's retry note when it is not "", and the finish section.
func freshPrompt(station factory.Station, w factory.WorkItem, handoff *factory.HandoffData, note string) string {
	prompt := station.Prompt + "\n\n" + issueBlock(w)
	if handoff != nil {
		prompt += handoffBlock(*handoff) + "\n\n"
	}
	if note != "" {
		prompt += "A person's note on this retry: " + note + "\n\n"
	}
	return prompt + finishSection(station)
}

// returnPrompt is the prompt of the turn that resumes a context: resume station's earlier session when w comes back to
// it: what happened since, the station's current prompt when it differs from the one the session got earlier or that
// one is unknown, w's issue when it differs from the issue text that session started with, and the finish section.
func returnPrompt(station factory.Station, w factory.WorkItem, earlier factory.EarlierSession, handoff *factory.HandoffData) string {
	prompt := "The work item is back at this station. You worked on it here before; your session goes on from " +
		"there, in a fresh checkout of the branch's current head.\n\n"
	if handoff != nil {
		prompt += handoffBlock(*handoff) + "\n\n"
	}
	if !earlier.PromptKnown || earlier.Prompt != station.Prompt {
		prompt += "These are the station's current instructions. They replace the instructions you got earlier in " +
			"this session:\n\n" + station.Prompt + "\n\n"
	}
	if w.Title != earlier.Issue.Title || w.Body != earlier.Issue.Body {
		prompt += "The issue changed since then. It now reads:\n\n" + issueBlock(w)
	}
	return prompt + finishSection(station)
}
