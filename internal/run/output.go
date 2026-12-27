package run

import (
	"fmt"

	"github.com/schematicx/schematicx/internal/agentcli"
)

// Usage is the tokens a run's result reports, as the agents' programs report them.
type Usage = agentcli.Usage

// OutputEntry is the run entry of what an agent's program printed, made at the output's time.
func OutputEntry(o agentcli.Output) (Entry, error) {
	switch o.Kind {
	case agentcli.Text:
		return NewEntry(KindMessage, MessageData{Text: o.Text}, o.At)
	case agentcli.Report:
		return NewEntry(KindReport, ReportData{Text: o.Text}, o.At)
	case agentcli.Tools:
		tools := make([]ToolCall, 0, len(o.Tools))
		for _, c := range o.Tools {
			tools = append(tools, ToolCall{Name: c.Name, Arg: c.Arg, Detail: c.Detail, State: toolState(c.State)})
		}
		return NewEntry(KindTools, ToolsData{Tools: tools}, o.At)
	case agentcli.End:
		return NewEntry(KindDone, EndData{At: formatTime(o.At), Text: o.Text}, o.At)
	default:
		return Entry{}, fmt.Errorf("agent output of unknown kind %d", o.Kind)
	}
}

func toolState(s string) string {
	switch s {
	case agentcli.ToolOK:
		return ToolOK
	case agentcli.ToolFailed:
		return ToolFailed
	default:
		return s
	}
}
