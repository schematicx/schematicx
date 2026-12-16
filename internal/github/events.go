package github

import (
	"context"
	"fmt"
	"strconv"
	"time"
)

// LabelEvent is a label being added to an issue: by whom and when.
type LabelEvent struct {
	Label     string
	Actor     string
	CreatedAt time.Time
}

type eventWire struct {
	Event     string    `json:"event"`
	CreatedAt time.Time `json:"created_at"`
	Actor     struct {
		Login string `json:"login"`
	} `json:"actor"`
	Label struct {
		Name string `json:"name"`
	} `json:"label"`
}

// ListLabelEvents returns the labeled events of issue number in repo (owner/repo) in GitHub's order, following each
// page; removals and other events are left out.
func (c *Client) ListLabelEvents(ctx context.Context, repo string, number int) ([]LabelEvent, error) {
	next := c.base() + "/repos/" + repo + "/issues/" + strconv.Itoa(number) + "/events?per_page=100"
	var events []LabelEvent
	for next != "" {
		var page []eventWire
		link, err := c.get(ctx, next, &page)
		if err != nil {
			return nil, fmt.Errorf("list the events of %s#%d: %w", repo, number, err)
		}
		for _, e := range page {
			if e.Event == "labeled" {
				events = append(events, LabelEvent{Label: e.Label.Name, Actor: e.Actor.Login, CreatedAt: e.CreatedAt})
			}
		}
		next = nextLink(link)
	}
	return events, nil
}

// LabelAdders returns, per label name, the login that last added it to issue number in repo (owner/repo).
func (c *Client) LabelAdders(ctx context.Context, repo string, number int) (map[string]string, error) {
	events, err := c.ListLabelEvents(ctx, repo, number)
	if err != nil {
		return nil, err
	}
	return LatestLabelAdders(events), nil
}

// LatestLabelAdders returns, per label name, the actor of its latest event by CreatedAt; of events at the same
// instant, the one listed last wins.
func LatestLabelAdders(events []LabelEvent) map[string]string {
	adders := map[string]string{}
	latest := map[string]time.Time{}
	for _, e := range events {
		if at, seen := latest[e.Label]; seen && e.CreatedAt.Before(at) {
			continue
		}
		latest[e.Label] = e.CreatedAt
		adders[e.Label] = e.Actor
	}
	return adders
}
