package engine

import (
	"fmt"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

// OutputEntry is the run entry of what an agent's program printed, made at the output's time; an Answer output's is
// an answer, which sets a call of a tools entry before it.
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
				Name: c.Name, Arg: c.Arg, Detail: c.Detail, State: c.State, ID: c.ID,
				Input: c.Input, InputCut: c.InputCut, Output: c.Output, OutputCut: c.OutputCut, Waiting: c.Waiting,
			})
		}
		return factory.NewEntry(factory.KindTools, factory.ToolsData{Tools: tools}, o.At)
	case runner.Answer:
		if len(o.Tools) != 1 || o.Tools[0].ID == "" {
			return factory.Entry{}, fmt.Errorf("answer output with %d calls, not one with an id", len(o.Tools))
		}
		c := o.Tools[0]
		return factory.NewEntry(factory.KindAnswer, factory.AnswerData{
			ID: c.ID, State: c.State, Detail: c.Detail, Output: c.Output, OutputCut: c.OutputCut,
		}, o.At)
	case runner.End:
		return factory.NewEntry(factory.KindDone, factory.EndData{At: formatTime(o.At), Text: o.Text}, o.At)
	default:
		return factory.Entry{}, fmt.Errorf("agent output of unknown kind %d", o.Kind)
	}
}
