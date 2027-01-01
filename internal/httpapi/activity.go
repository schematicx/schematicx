package httpapi

import (
	"net/http"
	"time"

	"github.com/schematicx/schematicx/internal/activity"
	"github.com/schematicx/schematicx/internal/github"
)

type activityResponse struct {
	Events []activityEventWire `json:"events"`
	More   bool                `json:"more"`
}

type activityEventWire struct {
	At          string      `json:"at"`
	Kind        string      `json:"kind"`
	WorkItem    string      `json:"workItem"`
	Factory     string      `json:"factory"`
	Repo        string      `json:"repo"`
	IssueNumber int         `json:"issueNumber,omitempty"`
	Ticket      *ticketWire `json:"ticket,omitempty"`
	Title       string      `json:"title"`
	Text        string      `json:"text"`
}

// getActivity handles GET /api/activity?since=…: the newest activity.Limit events across factories, at or after since
// (an RFC 3339 time, optional), newest first, each with its work item's reference, factory key, repo, issue number
// (left out for a scheduled work item), ticket (only for a ticket in a tracker other than GitHub), title and the
// sentence that tells it; more is true when older ones were cut.
// A since that is not an RFC 3339 time answers 400.
func (a *api) getActivity(w http.ResponseWriter, r *http.Request) {
	var since *time.Time
	if r.URL.Query().Has("since") {
		t, err := time.Parse(time.RFC3339, r.URL.Query().Get("since"))
		if err != nil {
			a.writeError(w, r, http.StatusBadRequest, "since is not an RFC 3339 time")
			return
		}
		since = &t
	}
	events, more, err := a.store.Activity(r.Context(), since, activity.Limit)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	body := activityResponse{Events: make([]activityEventWire, 0, len(events)), More: more}
	for _, e := range events {
		body.Events = append(body.Events, activityEventWire{
			At: formatTime(e.At), Kind: string(e.Kind), WorkItem: e.Item.Ref(), Factory: e.Item.Factory,
			Repo: e.Item.Repo, IssueNumber: github.IssueNumber(e.Item.Ticket), Ticket: toTicketWire(e.Item.Ticket),
			Title: e.Item.Title, Text: e.Text(),
		})
	}
	a.writeJSON(w, r, http.StatusOK, body)
}
