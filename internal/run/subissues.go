package run

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/workitem"
)

// Recreates create_subissue of PlanSubIssues of the old engine at 723c29a5.

const createSubissueName = "create_subissue"

// maxPlanTasks is the most sub-issues a plan may have.
const maxPlanTasks = 12

const (
	maxSubissueTitle = 256
	maxSubissueText  = 20000
)

var noIssue = refused("This work item has no GitHub issue.")

var createSubissueTool = mcpTool{
	name:   createSubissueName,
	listed: true,
	info: func(definition.Station) ToolInfo {
		return ToolInfo{
			Name: createSubissueName,
			Description: "File one task of the plan as a sub-issue of the work item's issue. A sub-issue with the same " +
				"title is answered as it is. At most 12 per plan.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"title":{"type":"string","description":"One line, at most 256 characters."},` +
				`"why":{"type":"string","description":"Why the task is needed."},` +
				`"do":{"type":"array","items":{"type":"string"},"description":"The steps of the task."},` +
				`"done_when":{"type":"array","items":{"type":"string"},"description":"Checks that tell it is done."},` +
				`"not_included":{"type":"array","items":{"type":"string"},"description":"What the task leaves out."},` +
				`"blocked_by":{"type":"array","items":{"type":"integer"},` +
				`"description":"Numbers of earlier sub-issues this one waits for."}},` +
				`"required":["title","why","do","done_when"],"additionalProperties":false}`),
		}
	},
	call: callCreateSubissue,
}

type subissueInput struct {
	Title       string   `json:"title"`
	Why         string   `json:"why"`
	Do          []string `json:"do"`
	DoneWhen    []string `json:"done_when"`
	NotIncluded []string `json:"not_included"`
	BlockedBy   []int    `json:"blocked_by"`
}

// subIssueClient answers the GitHub client of the run's sub-issue tools, or the refusal when there is none or the
// work item has no issue.
func (s ToolSet) subIssueClient(tool string) (SubIssues, ToolResult, bool) {
	if s.run.Issue == 0 {
		return nil, noIssue, false
	}
	if s.runner.SubIssues == nil {
		return nil, refused(tool + " cannot reach GitHub: no GitHub client is set up."), false
	}
	return s.runner.SubIssues, ToolResult{}, true
}

func callCreateSubissue(ctx context.Context, s ToolSet, args json.RawMessage) (ToolResult, error) {
	gh, refusal, ok := s.subIssueClient(createSubissueName)
	if !ok {
		return refusal, nil
	}
	in, problem := readSubissueInput(args)
	if problem != "" {
		return refused(problem), nil
	}
	subs, err := gh.ListSubIssues(ctx, s.run.Repo, s.run.Issue)
	if err != nil {
		return refused("create_subissue could not read GitHub: " + firstLine(err.Error(), err)), nil
	}
	if i := slices.IndexFunc(subs, func(sub github.SubIssue) bool { return strings.TrimSpace(sub.Title) == in.Title }); i >= 0 {
		return ToolResult{Text: fmt.Sprintf("#%d %s already exists as a sub-issue; it is not filed again.",
			subs[i].Number, subs[i].Title)}, nil
	}
	blockerIDs := make([]int64, 0, len(in.BlockedBy))
	for _, n := range in.BlockedBy {
		i := slices.IndexFunc(subs, func(sub github.SubIssue) bool { return sub.Number == n })
		if i < 0 {
			return refused(fmt.Sprintf("blocked_by #%d is not a sub-issue of #%d.", n, s.run.Issue)), nil
		}
		blockerIDs = append(blockerIDs, subs[i].ID)
	}
	if len(subs) >= maxPlanTasks {
		return refused(fmt.Sprintf("The plan already has %d tasks, the most a plan may have; finish with these.",
			len(subs))), nil
	}
	created, err := gh.CreateIssue(ctx, s.run.Repo, in.Title, subissueBody(in))
	if err != nil {
		return refused("create_subissue could not create the issue: " + firstLine(err.Error(), err)), nil
	}
	var blockerProblem string
	for i, id := range blockerIDs {
		if err := gh.AddBlockedBy(ctx, s.run.Repo, created.Number, id); err != nil && blockerProblem == "" {
			blockerProblem = fmt.Sprintf("could not mark it blocked by #%d: %s", in.BlockedBy[i], firstLine(err.Error(), err))
		}
	}
	if err := gh.AddSubIssue(ctx, s.run.Repo, s.run.Issue, created.ID); err != nil {
		return refused(fmt.Sprintf("create_subissue created #%d but could not add it as a sub-issue of #%d: %s",
			created.Number, s.run.Issue, firstLine(err.Error(), err))), nil
	}
	at := s.runner.now()
	entry, err := NewEntry(KindSubissue, SubissueData{
		Action: SubissuePlanned, Number: created.Number, Title: in.Title, At: formatTime(at),
	}, at)
	if err != nil {
		return ToolResult{}, fmt.Errorf("record sub-issue #%d of run %d: %w", created.Number, s.run.ID, err)
	}
	ref := workitem.Ref(s.run.Letter, s.run.Number)
	if err := s.runner.addRunEntry(ctx, s.run.ID, ref, entry, s.run.spawnAgent()); err != nil {
		return ToolResult{}, fmt.Errorf("record sub-issue #%d of run %d: %w", created.Number, s.run.ID, err)
	}
	if blockerProblem != "" {
		return refused(fmt.Sprintf("Created sub-issue #%d: %s, but %s", created.Number, in.Title, blockerProblem)), nil
	}
	return ToolResult{Text: fmt.Sprintf("Created sub-issue #%d: %s", created.Number, in.Title)}, nil
}

// readSubissueInput reads create_subissue's arguments, trimmed and without empty items, answering why they are
// refused, if they are.
func readSubissueInput(args json.RawMessage) (subissueInput, string) {
	var in subissueInput
	// Arguments of the wrong shape leave fields empty, which is refused below; blocked_by is read on its own.
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(args, &fields)
	for name, raw := range fields {
		switch name {
		case "title":
			_ = json.Unmarshal(raw, &in.Title)
		case "why":
			_ = json.Unmarshal(raw, &in.Why)
		case "do":
			_ = json.Unmarshal(raw, &in.Do)
		case "done_when":
			_ = json.Unmarshal(raw, &in.DoneWhen)
		case "not_included":
			_ = json.Unmarshal(raw, &in.NotIncluded)
		}
	}
	in.Title, in.Why = strings.TrimSpace(in.Title), strings.TrimSpace(in.Why)
	in.Do, in.DoneWhen, in.NotIncluded = nonEmpty(in.Do), nonEmpty(in.DoneWhen), nonEmpty(in.NotIncluded)
	switch {
	case in.Title == "" || strings.ContainsAny(in.Title, "\r\n") || utf8.RuneCountInString(in.Title) > maxSubissueTitle:
		return in, "title is one line of 1 to 256 characters."
	case in.Why == "":
		return in, "why must say in a sentence or two why the task is needed."
	case len(in.Do) == 0:
		return in, "do must list at least one step of the task."
	case len(in.DoneWhen) == 0:
		return in, "done_when must list at least one check that tells the task is done."
	case textLength(in) > maxSubissueText:
		return in, "The sub-issue's text is over 20,000 characters; shorten it."
	}
	if raw, ok := fields["blocked_by"]; ok {
		if json.Unmarshal(raw, &in.BlockedBy) != nil || hasRepeat(in.BlockedBy) {
			return in, "blocked_by lists sub-issue numbers, each once."
		}
	}
	return in, ""
}

func nonEmpty(items []string) []string {
	var kept []string
	for _, item := range items {
		if item = strings.TrimSpace(item); item != "" {
			kept = append(kept, item)
		}
	}
	return kept
}

func textLength(in subissueInput) int {
	n := utf8.RuneCountInString(in.Title) + utf8.RuneCountInString(in.Why)
	for _, list := range [][]string{in.Do, in.DoneWhen, in.NotIncluded} {
		for _, item := range list {
			n += utf8.RuneCountInString(item)
		}
	}
	return n
}

func hasRepeat(numbers []int) bool {
	seen := map[int]bool{}
	for _, n := range numbers {
		if seen[n] {
			return true
		}
		seen[n] = true
	}
	return false
}

func subissueBody(in subissueInput) string {
	var b strings.Builder
	b.WriteString("## Why\n\n" + in.Why + "\n")
	section := func(heading string, items []string) {
		b.WriteString("\n## " + heading + "\n\n")
		for _, item := range items {
			b.WriteString("- " + item + "\n")
		}
	}
	section("Do", in.Do)
	section("Done when", in.DoneWhen)
	if len(in.NotIncluded) > 0 {
		section("Not included", in.NotIncluded)
	}
	return b.String()
}

// needsSubIssue is why a finish at a station listing create_subissue is refused: the work item's issue has no
// sub-issue yet. A work item without an issue can file none, so it is not held back.
func (s ToolSet) needsSubIssue(ctx context.Context) string {
	if s.run.Issue == 0 ||
		!slices.ContainsFunc(s.station.Tools, func(t definition.Tool) bool { return t.Name == createSubissueName }) {
		return ""
	}
	const refusal = "this station needs at least one sub-issue before finish: call create_subissue"
	if s.runner.SubIssues == nil {
		return refusal + "; no GitHub client is set up to check"
	}
	subs, err := s.runner.SubIssues.ListSubIssues(ctx, s.run.Repo, s.run.Issue)
	if err != nil {
		return refusal + "; could not read GitHub: " + firstLine(err.Error(), err)
	}
	if len(subs) == 0 {
		return refusal
	}
	return ""
}
