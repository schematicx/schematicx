package workitem

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/schedule"
)

// startDueStations starts one work item for each due tick of each station's schedule on each repo it serves. Recreates
// AgentsScheduler.startDueStations and ScheduledWorkItems.startScheduled of the Kotlin engine. A failure on one
// station and repo is in the returned error and the others carry on.
func (p *Poller) startDueStations(ctx context.Context, def *definition.Definition) error {
	var errs []error
	for _, f := range def.Factories {
		for _, st := range f.Stations {
			if strings.TrimSpace(st.StartsOn.Schedule) == "" {
				continue
			}
			cron, err := schedule.Parse(st.StartsOn.Schedule)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", st.Name, err))
				continue
			}
			for _, repo := range p.Repos {
				if !servesRepo(st.StartsOn.Repos, repo) {
					continue
				}
				_, err := p.admit(func() error { return p.tick(ctx, f, st, cron, repo) })
				if err != nil {
					errs = append(errs, err)
				}
			}
		}
	}
	return errors.Join(errs...)
}

// tick starts st's work item on repo when its schedule has run since the stored tick. The tick is stored before the
// item is started, so a failure or restart in between skips that tick rather than starting it twice. It only reads and
// writes the store, so it can run inside the poller's Admit.
func (p *Poller) tick(ctx context.Context, f definition.Factory, st definition.Station, cron schedule.Cron,
	repo string,
) error {
	now := p.now()
	last, ok, err := p.Store.LastTick(ctx, f.Key, st.Name, repo)
	if err != nil {
		return err
	}
	if !ok {
		return p.Store.SetLastTick(ctx, f.Key, st.Name, repo, now)
	}
	due := cron.Next(last, p.zone())
	if due.IsZero() || due.After(now) {
		return nil
	}
	if err := p.Store.SetLastTick(ctx, f.Key, st.Name, repo, now); err != nil {
		return err
	}
	open, err := p.Store.HasOpenScheduled(ctx, f.Key, st.Name, repo)
	if err != nil {
		return fmt.Errorf("%s on %s: cannot start the work item: %w", st.Name, repo, err)
	}
	if open {
		p.Logger.Info(fmt.Sprintf("skipping the tick of %s on %s: its previous work item is still open", st.Name, repo))
		return nil
	}
	w := WorkItem{
		Factory:     f.Key,
		Letter:      f.Letter,
		Repo:        repo,
		Station:     st.Name,
		ScheduledBy: st.Name,
		Title:       StationTitle(st.Name) + " · " + due.In(p.zone()).Format("Mon 15:04"),
		CreatedAt:   now,
	}
	number, err := p.Store.InsertWorkItem(ctx, w)
	if err != nil {
		return fmt.Errorf("%s on %s: cannot start the work item: %w", st.Name, repo, err)
	}
	w.Number = number
	p.created(w)
	return nil
}

// servesRepo reports whether a schedule limited to repos ticks on repo; no repos means every served repo.
func servesRepo(repos []string, repo string) bool {
	if len(repos) == 0 {
		return true
	}
	for _, r := range repos {
		if strings.EqualFold(strings.TrimSpace(r), repo) {
			return true
		}
	}
	return false
}

func (p *Poller) zone() *time.Location {
	if p.Zone == nil {
		return time.UTC
	}
	return p.Zone
}

// StationTitle is how a station's name reads to people: underscores as spaces, the first letter upper case.
func StationTitle(name string) string {
	name = strings.ReplaceAll(name, "_", " ")
	first, size := utf8.DecodeRuneInString(name)
	if size == 0 {
		return name
	}
	return string(unicode.ToUpper(first)) + name[size:]
}
