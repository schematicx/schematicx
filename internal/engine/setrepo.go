package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

const setRepoName = "set_repo"

var setRepoTool = mcpTool{
	name:   setRepoName,
	listed: true,
	info: func(factory.Station) ToolInfo {
		return ToolInfo{
			Name: setRepoName,
			Description: "Record which served repo the work item belongs to, so its later stations work on a branch of " +
				"it. The repo cannot change once the work item has a branch or a pull request, nor for a work item " +
				"from a ticket or a schedule.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"repo":{"type":"string","description":"The repo as owner/repo, one of the repos the factory serves."}},` +
				`"required":["repo"],"additionalProperties":false}`),
		}
	},
	call: callSetRepo,
}

func callSetRepo(ctx context.Context, s ToolSet, args json.RawMessage) (ToolResult, error) {
	var in struct {
		Repo string `json:"repo"`
	}
	// Arguments that are not an object with a string repo leave it empty, which is refused below.
	_ = json.Unmarshal(args, &in)
	asked := strings.TrimSpace(in.Repo)
	if asked == "" {
		return refused("set_repo needs repo: one of the served repos as owner/repo."), nil
	}
	e := s.engine
	repo, served := e.repo(asked)
	if !served {
		return refused(fmt.Sprintf("set_repo refuses %s: the factory does not serve it. Served repos: %s.", asked,
			strings.Join(e.Repos, ", "))), nil
	}
	w, err := e.Store.WorkItem(ctx, s.run.Letter, s.run.Number)
	if err != nil {
		return ToolResult{}, fmt.Errorf("set_repo of run %d: %w", s.run.ID, err)
	}
	if strings.EqualFold(w.Repo, repo) {
		return ToolResult{Text: "The work item's repo is already " + repo + "."}, nil
	}
	if github.IssueNumber(w.Ticket) != 0 {
		return refused(fmt.Sprintf("set_repo refuses %s: the work item's repo stays %s, as its ticket is an issue there.",
			repo, w.Repo)), nil
	}
	if w.Ticket != nil && w.Repo != "" {
		return refused(fmt.Sprintf("set_repo refuses %s: the work item's repo stays %s, as its ticket %s was admitted there.",
			repo, w.Repo, w.Ticket.Key)), nil
	}
	if w.ScheduledBy != "" {
		return refused(fmt.Sprintf("set_repo refuses %s: the work item's repo stays %s, as %s's schedule started it there.",
			repo, w.Repo, w.ScheduledBy)), nil
	}
	history := factory.HistoryEntry{At: e.now(), Connection: s.run.Station, Action: factory.ActionSetRepo, Reason: repo}
	set, err := e.Store.SetWorkItemRepo(ctx, s.run.Letter, s.run.Number, repo, &history)
	if err != nil {
		return ToolResult{}, fmt.Errorf("set_repo of run %d: %w", s.run.ID, err)
	}
	if !set {
		return refused(fmt.Sprintf("set_repo refuses %s: the work item's repo stays %s, as its branch or pull request "+
			"already exists, or a spawned agent works on it or made a branch of it.", repo, w.Repo)), nil
	}
	e.Events.Changed(w.Ref())
	return ToolResult{Text: "The work item's repo is now " + repo + "."}, nil
}

// onlyServedRepo stores the factory's one served repo as w's repo when w has none, and answers w as it then is.
func (r *Engine) onlyServedRepo(ctx context.Context, w factory.WorkItem) (factory.WorkItem, error) {
	if w.Repo != "" || len(r.Repos) != 1 {
		return w, nil
	}
	set, err := r.Store.SetWorkItemRepo(ctx, w.Letter, w.Number, r.Repos[0], nil)
	if err != nil {
		return w, err
	}
	if set {
		w.Repo = r.Repos[0]
		r.Events.Changed(w.Ref())
	}
	return w, nil
}
