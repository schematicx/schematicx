package engine

import (
	"fmt"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

// OutputEntry is the run entry of what an agent's program printed, made at the output's time.
func OutputEntry(o runner.Output) (factory.Entry, error) {
	switch o.Kind {
	case runner.Text:
		return factory.NewEntry(factory.KindMessage, factory.MessageData{Text: o.Text}, o.At)
	case runner.Report:
		return factory.NewEntry(factory.KindReport, factory.ReportData{Text: o.Text}, o.At)
	case runner.Tools:
		tools := make([]factory.ToolCall, 0, len(o.Tools))
		for _, c := range o.Tools {
			tools = append(tools, factory.ToolCall{
				Name: c.Name, Arg: c.Arg, Detail: c.Detail, State: c.State,
				Input: c.Input, InputCut: c.InputCut, Output: c.Output, OutputCut: c.OutputCut,
			})
		}
		return factory.NewEntry(factory.KindTools, factory.ToolsData{Tools: tools}, o.At)
	case runner.End:
		return factory.NewEntry(factory.KindDone, factory.EndData{At: formatTime(o.At), Text: o.Text}, o.At)
	default:
		return factory.Entry{}, fmt.Errorf("agent output of unknown kind %d", o.Kind)
	}
}
