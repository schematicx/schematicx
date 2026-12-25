package run

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/workitem"
)

// newHandoff is what a work item's earlier agents, in start order, hand to its next agent: the latest done agent's
// finish and a line per earlier agent. A work item without a done earlier agent has no handoff.
func newHandoff(earlier []Agent) (HandoffData, bool) {
	from := -1
	for i, a := range earlier {
		if a.Status == Done {
			from = i
		}
	}
	if from < 0 {
		return HandoffData{}, false
	}
	prev := earlier[from]
	lines := make([]string, 0, len(earlier))
	for _, a := range earlier {
		lines = append(lines, fmt.Sprintf("%s (%d): %s", stationTitle(a.Station), a.Number, a.Finish.Short))
	}
	return HandoffData{
		From:    stationTitle(prev.Station),
		At:      formatTime(prev.EndedAt),
		Text:    prev.Finish.Summary,
		Outcome: prev.Finish.Outcome,
		Earlier: lines,
	}, true
}

// heldConflict is the PR whose conflict with its base ended the hold of w's latest done main-line run, the one the
// handoff is written from, 0 when that run is at another station or its last event is no conflict. Failed attempts
// after it are passed over, so a retry is told about the conflict as the failed run was.
func (r *Runner) heldConflict(ctx context.Context, w workitem.WorkItem) (int, error) {
	runs, err := r.Store.Runs(ctx, w.Letter, w.Number)
	if err != nil {
		return 0, fmt.Errorf("read the runs of %s: %w", w.Ref(), err)
	}
	for _, prev := range slices.Backward(runs) {
		if prev.SpawnedBy != nil || prev.EndedAt.IsZero() || prev.Status != Done {
			continue
		}
		if prev.Station != w.Station {
			return 0, nil
		}
		entries, err := r.Store.RunEntries(ctx, prev.ID)
		if err != nil {
			return 0, fmt.Errorf("read the entries of run %d: %w", prev.ID, err)
		}
		for _, e := range slices.Backward(entries) {
			if e.Kind != KindEvent {
				continue
			}
			var data EventData
			if err := json.Unmarshal(e.Data, &data); err != nil {
				return 0, fmt.Errorf("read the event of run %d: %w", prev.ID, err)
			}
			if data.Event != EventConflict {
				return 0, nil
			}
			return data.PR, nil
		}
		return 0, nil
	}
	return 0, nil
}

// handoffBlock is the <handoff> block of the prompt, written from h.
func handoffBlock(h HandoffData) string {
	var b strings.Builder
	b.WriteString("<handoff>\n")
	fmt.Fprintf(&b, "The previous agent, at %s, finished at %s.\n\n", h.From, h.At)
	b.WriteString("Its summary:\n" + h.Text + "\n")
	if h.Outcome != "" {
		b.WriteString("\nIts outcome: " + h.Outcome + "\n")
	}
	if h.Conflict != 0 {
		fmt.Fprintf(&b, "\nPull request #%d now has conflicts with its base, so the hold ended: GitHub will not merge it, "+
			"whatever approves it. Resolve the conflict, or pick another exit.\n", h.Conflict)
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
func freshPrompt(station definition.Station, w workitem.WorkItem, handoff *HandoffData, note string) string {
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
func returnPrompt(station definition.Station, w workitem.WorkItem, earlier EarlierSession, handoff *HandoffData) string {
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
