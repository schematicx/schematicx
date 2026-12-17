package httpapi

import (
	"net/http"
	"time"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/usage"
	"github.com/schematicx/schematicx/internal/workitem"
)

type usageResponse struct {
	Factories    []usageFactoryWire `json:"factories"`
	PullRequests []usagePRWire      `json:"pullRequests"`
}

type usageFactoryWire struct {
	Key      string   `json:"key"`
	Name     string   `json:"name"`
	Letter   string   `json:"letter"`
	Stations []string `json:"stations"`
}

type usagePRWire struct {
	Repo         string           `json:"repo"`
	Number       int              `json:"number"`
	Ref          *string          `json:"ref"`
	Title        string           `json:"title"`
	Factory      *string          `json:"factory"`
	MergedAt     string           `json:"mergedAt"`
	ChangedLines int              `json:"changedLines"`
	Tokens       map[string]int64 `json:"tokens"`
}

// getUsage handles GET /api/usage?from=…&to=…: the factories by key, each with its stations in route order, and one
// entry per measured merged PR of the configured repos merged at or after from and before to (each an RFC 3339 time,
// either left out for an open end), by merge time, repo and number. A PR carries its work item's reference and
// factory, both null without a work item, its merge time in UTC, its changed lines and per station the weighted
// tokens its work item's agents spent there, stations at 0 left out. A from or to that is not an RFC 3339 time, or a
// from after to, answers 400.
func (a *api) getUsage(w http.ResponseWriter, r *http.Request) {
	var span usage.Range
	for _, bound := range []struct {
		name string
		into **time.Time
	}{{"from", &span.From}, {"to", &span.To}} {
		if !r.URL.Query().Has(bound.name) {
			continue
		}
		t, err := time.Parse(time.RFC3339, r.URL.Query().Get(bound.name))
		if err != nil {
			a.writeError(w, r, http.StatusBadRequest, bound.name+" is not an RFC 3339 time")
			return
		}
		*bound.into = &t
	}
	if span.From != nil && span.To != nil && span.From.After(*span.To) {
		a.writeError(w, r, http.StatusBadRequest, "from is after to")
		return
	}
	prs, err := a.store.PullRequestUsage(r.Context(), a.workItems.Repos, span)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	factories := definition.ByKey(a.workItems.Definition.Current().Factories)
	body := usageResponse{
		Factories:    make([]usageFactoryWire, 0, len(factories)),
		PullRequests: make([]usagePRWire, 0, len(prs)),
	}
	for _, f := range factories {
		body.Factories = append(body.Factories, usageFactoryWire{
			Key: f.Key, Name: f.Name, Letter: f.Letter, Stations: f.RouteOrder(),
		})
	}
	for _, pr := range prs {
		wire := usagePRWire{
			Repo: pr.Size.Repo, Number: pr.Size.Number, Title: pr.Size.Title, MergedAt: formatTime(pr.Size.MergedAt),
			ChangedLines: pr.Size.ChangedLines, Tokens: usage.WeightedByStation(pr.Tokens),
		}
		if item := pr.WorkItem; item != nil {
			ref, factory := workitem.Ref(item.Letter, item.Number), item.Factory
			wire.Ref, wire.Factory = &ref, &factory
		}
		body.PullRequests = append(body.PullRequests, wire)
	}
	a.writeJSON(w, r, http.StatusOK, body)
}
