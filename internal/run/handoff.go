package run

import (
	"fmt"
	"strings"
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

// handoffBlock is the <handoff> block of the prompt, written from h.
func handoffBlock(h HandoffData) string {
	var b strings.Builder
	b.WriteString("<handoff>\n")
	fmt.Fprintf(&b, "The previous agent, at %s, finished at %s.\n\n", h.From, h.At)
	b.WriteString("Its summary:\n" + h.Text + "\n")
	if h.Outcome != "" {
		b.WriteString("\nIts outcome: " + h.Outcome + "\n")
	}
	b.WriteString("\nAgents on this work item so far, in start order:\n")
	for _, line := range h.Earlier {
		b.WriteString("- " + line + "\n")
	}
	b.WriteString("</handoff>")
	return b.String()
}
