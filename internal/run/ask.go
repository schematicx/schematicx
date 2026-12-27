package run

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/workitem"
)

// Recreates FactoryTools.ask_person of the old engine at 723c29a5.

const (
	askPersonName = "ask_person"
	questionLimit = 4000
)

var askPersonTool = mcpTool{
	name:   askPersonName,
	listed: true,
	info: func(factory.Station) ToolInfo {
		return ToolInfo{
			Name: askPersonName,
			Description: "Ask the person a question and wait for the reply; your turn ends once you ask and goes on " +
				"with the reply. Ask once, with every question in one batch, numbered, each with its options and " +
				"your recommendation, ending with `Reply \"accept all\", or override any by number.`",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"question":{"type":"string",` +
				`"description":"The numbered questions, each with options and a recommendation."}},` +
				`"required":["question"],"additionalProperties":false}`),
		}
	},
	call: callAskPerson,
}

func callAskPerson(ctx context.Context, s ToolSet, args json.RawMessage) (ToolResult, error) {
	box, ok := s.runner.finishBox(s.run.ID)
	if !ok {
		return runEnded, nil
	}
	var in map[string]json.RawMessage
	// Arguments that are not an object leave the question missing, which is refused below.
	_ = json.Unmarshal(args, &in)
	question := strings.TrimSpace(stringField(in, "question"))
	if question == "" {
		return refused("question must say what you need to know"), nil
	}
	// A spawn's station is never its work item's, and its spawner holds the work item there.
	if s.run.Spawner == nil && s.run.RunStation != s.run.Station {
		return refused(fmt.Sprintf("the ticket has moved from %s to %s, so you can no longer ask about it; "+
			"end your turn", stationTitle(s.run.RunStation), stationTitle(s.run.Station))), nil
	}
	question = truncateRunes(question, questionLimit)
	if refusal, ok := box.startAsking(); !ok {
		return refusal, nil
	}
	parked := false
	defer func() { box.endAsking(parked) }()
	at := s.runner.now()
	entry, err := NewEntry(factory.KindQuestion, factory.QuestionData{Text: question, At: formatTime(at)}, at)
	if err != nil {
		return ToolResult{}, fmt.Errorf("ask for run %d: %w", s.run.ID, err)
	}
	ref := workitem.Ref(s.run.Letter, s.run.Number)
	unlock := s.runner.lockRef(ref)
	defer unlock()
	entrySeq, waitSeq, err := s.runner.Store.ParkRun(ctx, s.run.ID, entry, question)
	if err != nil {
		return ToolResult{}, err
	}
	parked = true
	entry.Seq = entrySeq
	s.runner.Events.Publish(Event{WorkItem: ref, Seq: entrySeq, Entry: &entry, Agent: stationRunAgent(s.run)})
	s.runner.Events.Publish(Event{WorkItem: ref, Seq: waitSeq, Status: factory.RunWaiting, Agent: stationRunAgent(s.run)})
	return ToolResult{Text: "Your turn ends now: stop without writing anything more."}, nil
}
