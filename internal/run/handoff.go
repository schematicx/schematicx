package run

import (
	"fmt"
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

// earlierInstructions is what a resumed session last got: the issue text it started with and the station prompt, which
// is unknown unless promptKnown.
type earlierInstructions struct {
	issue       IssueText
	prompt      string
	promptKnown bool
}

// returnPrompt is the prompt of the turn that resumes a context: resume station's earlier session when w comes back to
// it: what happened since, the station's current prompt when it differs from the one the session got earlier or that
// one is unknown, w's issue when it differs from the issue text that session started with, and the finish section.
func returnPrompt(station definition.Station, w workitem.WorkItem, earlier earlierInstructions,
	handoff *HandoffData,
) string {
	prompt := "The work item is back at this station. You worked on it here before; your session goes on from " +
		"there, in a fresh checkout of the branch's current head.\n\n"
	if handoff != nil {
		prompt += handoffBlock(*handoff) + "\n\n"
	}
	if !earlier.promptKnown || earlier.prompt != station.Prompt {
		prompt += "These are the station's current instructions. They replace the instructions you got earlier in " +
			"this session:\n\n" + station.Prompt + "\n\n"
	}
	if w.Title != earlier.issue.Title || w.Body != earlier.issue.Body {
		prompt += "The issue changed since then. It now reads:\n\n" + issueBlock(w)
	}
	return prompt + finishSection(station)
}
