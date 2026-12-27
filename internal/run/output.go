package run

import (
	"fmt"

	"github.com/schematicx/schematicx/internal/agentcli"
	"github.com/schematicx/schematicx/internal/factory"
)

// Usage is the tokens a run's result reports, as the agents' programs report them.
type Usage = factory.Usage

// OutputEntry is the run entry of what an agent's program printed, made at the output's time.
func OutputEntry(o agentcli.Output) (factory.Entry, error) {
	switch o.Kind {
	case agentcli.Text:
		return NewEntry(factory.KindMessage, factory.MessageData{Text: o.Text}, o.At)
	case agentcli.Report:
		return NewEntry(factory.KindReport, factory.ReportData{Text: o.Text}, o.At)
	case agentcli.Tools:
		tools := make([]factory.ToolCall, 0, len(o.Tools))
		for _, c := range o.Tools {
			tools = append(tools, factory.ToolCall{Name: c.Name, Arg: c.Arg, Detail: c.Detail, State: c.State})
		}
		return NewEntry(factory.KindTools, factory.ToolsData{Tools: tools}, o.At)
	case agentcli.End:
		return NewEntry(factory.KindDone, factory.EndData{At: formatTime(o.At), Text: o.Text}, o.At)
	default:
		return factory.Entry{}, fmt.Errorf("agent output of unknown kind %d", o.Kind)
	}
}
