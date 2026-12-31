// Package workitem finds new work items, schedules them and sets their tickets' state.
package workitem

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/ticket"
)

// FactoryLabelPrefix starts the label that puts an issue in a factory: factory:<key>.
const FactoryLabelPrefix = github.FactoryLabelPrefix

// DefaultPollInterval is how often GitHub is polled for labelled issues.
const DefaultPollInterval = 60 * time.Second

// Trust says whether a GitHub login may start work by labelling an issue.
type Trust interface {
	MayStart(login string) bool
}

// resolvingTrust is a Trust that can read again the logins it failed to read, as *github.Trust does.
type resolvingTrust interface {
	Resolved(ctx context.Context) *github.Trust
}

// Store keeps work items.
type Store interface {
	// HasWorkItem reports whether a work item holds the ticket with key or, when trackerID is not empty, trackerID.
	HasWorkItem(ctx context.Context, tracker, key, trackerID string) (bool, error)
	InsertWorkItem(ctx context.Context, w factory.WorkItem) (int, error)
	// LastTick is when station's schedule last ticked for repo in factory, and false when it never has.
	LastTick(ctx context.Context, factory, station, repo string) (time.Time, bool, error)
	SetLastTick(ctx context.Context, factory, station, repo string, at time.Time) error
	// HasOpenScheduled reports whether the latest work item station scheduled on repo in factory has not ended.
	HasOpenScheduled(ctx context.Context, factory, station, repo string) (bool, error)
	TicketWrites
}

// Poller admits labelled tickets as work items.
type Poller struct {
	// Tracker lists each repo's tickets labelled factory:<key>; a ticket one listing misses is admitted in a later one.
	Tracker ticket.Tracker
	// Trust decides whose labels admit an issue; nil trusts nobody.
	Trust Trust
	Store Store
	// Definition is read again at the start of every pass when its folder changed.
	Definition *definition.Holder
	// Repos are the GitHub repositories polled, as owner/repo, or with RepoOf the tracker's scopes polled.
	Repos []string
	// RepoOf, when set, makes Repos the tracker's scopes, such as Jira projects: a ticket listed for scope s becomes a
	// work item of the repo RepoOf[s], and no schedule ticks, since schedules name repos. Nil keeps Repos as repos.
	RepoOf map[string]string
	// WritesOf names the tracker, such as jira, whose tickets' pending writes Run tries again through Tracker, beside its
	// polls; "" tries none.
	WritesOf string
	// Comments, when set, sends the pending comments of WritesOf's tickets; nil leaves them pending.
	Comments TicketCommenter
	// Interval is the time between polls; zero means DefaultPollInterval.
	Interval time.Duration
	Logger   *slog.Logger
	Now      func() time.Time
	// Zone is where the stations' schedules read their wall-clock times; nil means UTC.
	Zone *time.Location
	// Paused, when set and true, keeps a pass from starting work: no schedule ticks and no issue is admitted. Nil means
	// never paused.
	Paused func() bool
	// Admit, when set, makes each admission's store write: it calls start unless the factory is paused, holding off a
	// pause until start returns, and reports whether it did. Nil admits every one.
	Admit func(start func() error) (bool, error)
	// AfterPass, when set, runs at the end of every PollOnce, whatever its result.
	AfterPass func(context.Context)
	// Created, when set, is told the reference of each work item the poller stores, such as G-12.
	Created func(workItem string)
	// ReadingChanged, when set, is called each time Problem or UnreadableRepos changes.
	ReadingChanged func()
	// ProblemOf names the tool and fix for an error that stops the whole poll, or nil for one about a single repo or
	// ticket; nil reads errors as GitHub's.
	ProblemOf func(error) *GitHubProblem
	// ListProblemOf, when set, names the tool and fix for a repo or scope whose tickets could not be listed, when
	// ProblemOf names none: the poll goes on with the others, and Problem then keeps the first of these.
	ListProblemOf func(repo string, err error) *GitHubProblem

	mu         sync.Mutex
	problem    *GitHubProblem
	unreadable map[string]bool
	// untrustedLogged holds the issues already logged as labelled by an untrusted login, keyed by untrustedKey.
	untrustedLogged map[string]bool
}

// GitHubProblem is why the last poll could not read its tracker, GitHub unless ProblemOf says otherwise: the tool
// that is not signed in or cannot be reached, and what fixes it.
type GitHubProblem struct {
	Tool string
	Fix  string
}

// Problem returns why the last poll could not read GitHub, or nil when it could or no poll has run.
func (p *Poller) Problem() *GitHubProblem {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.problem == nil {
		return nil
	}
	problem := *p.problem
	return &problem
}

// UnreadableRepos returns the repos, in Repos order, that GitHub answered 404 for in the last poll that reached every
// repo, or none when no poll has.
func (p *Poller) UnreadableRepos() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	repos := []string{}
	for _, repo := range p.Repos {
		if p.unreadable[repo] {
			repos = append(repos, repo)
		}
	}
	return repos
}

// NoteFailure keeps as Problem what ProblemOf makes of err, a failure outside a poll, until a poll clears it; an err
// it names no problem for leaves Problem as it was.
func (p *Poller) NoteFailure(err error) {
	if problem := p.problemOf(err); problem != nil {
		p.setProblem(problem)
	}
}

func (p *Poller) problemOf(err error) *GitHubProblem {
	if p.ProblemOf == nil {
		return gitHubProblem(err)
	}
	return p.ProblemOf(err)
}

func (p *Poller) setProblem(problem *GitHubProblem) {
	p.mu.Lock()
	changed := !sameProblem(p.problem, problem)
	p.problem = problem
	p.mu.Unlock()
	p.changed(changed)
}

func (p *Poller) setUnreadable(unreadable map[string]bool) {
	p.mu.Lock()
	changed := !maps.Equal(p.unreadable, unreadable)
	p.unreadable = unreadable
	p.mu.Unlock()
	p.changed(changed)
}

func (p *Poller) changed(changed bool) {
	if changed && p.ReadingChanged != nil {
		p.ReadingChanged()
	}
}

// listError is a failure to list a repo's labelled tickets.
type listError struct{ err error }

func (e *listError) Error() string { return e.err.Error() }
func (e *listError) Unwrap() error { return e.err }

func listedNotFound(err error) bool {
	var listed *listError
	var status *github.StatusError
	return errors.As(err, &listed) && errors.As(listed.err, &status) && status.Code == http.StatusNotFound
}

func sameProblem(a, b *GitHubProblem) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// gitHubProblem names the tool and fix for an error from reading GitHub, or nil when err is not about reaching or
// signing in to GitHub.
func gitHubProblem(err error) *GitHubProblem {
	signInWithGH := &GitHubProblem{Tool: "gh", Fix: "gh auth login"}
	setVariable := func(name string) *GitHubProblem {
		return &GitHubProblem{Tool: name, Fix: "set " + name + " to a valid token"}
	}
	var unauthorized *github.UnauthorizedError
	var noToken *github.TokenSourceError
	var urlErr *url.Error
	var bodyErr *github.BodyReadError
	var status *github.StatusError
	switch {
	case errors.Is(err, github.ErrNoToken):
		return signInWithGH
	case errors.As(err, &unauthorized):
		if unauthorized.Source == "" || unauthorized.Source == github.SourceGH {
			return signInWithGH
		}
		return setVariable(unauthorized.Source)
	case errors.As(err, &noToken) && noToken.Env != "":
		return setVariable(noToken.Env)
	case errors.As(err, &urlErr), errors.As(err, &bodyErr):
		return &GitHubProblem{Tool: "github.com", Fix: "check this machine's network connection"}
	case errors.As(err, &status) && refusesEveryRepo(status.Code):
		return &GitHubProblem{Tool: "github.com", Fix: "wait for GitHub to answer again; it answered " + status.Status}
	}
	return nil
}

// A rate limit or GitHub being down stops the whole poll; a 404 is about one repo only.
func refusesEveryRepo(code int) bool {
	return code == http.StatusForbidden || code == http.StatusTooManyRequests || code >= http.StatusInternalServerError
}

// Run polls at once and then every Interval until ctx is done, logging each failed poll. It calls RetryWrites as often,
// in a loop of its own so that slow writes hold back no admission, and answers once both have stopped.
func (p *Poller) Run(ctx context.Context) {
	var retries sync.WaitGroup
	defer retries.Wait()
	if p.WritesOf != "" {
		retries.Go(func() { p.every(ctx, "try the pending ticket writes again", p.RetryWrites) })
	}
	p.every(ctx, "poll the tracker", p.PollOnce)
}

// RetryWrites tries the pending writes of WritesOf's tickets that are due again.
func (p *Poller) RetryWrites(ctx context.Context) error {
	return RetryTicketWrites(ctx, p.Tracker, p.Comments, p.Store, p.Logger, p.WritesOf, p.now())
}

// every calls pass at once and then every Interval until ctx is done, logging each failure as what.
func (p *Poller) every(ctx context.Context, what string, pass func(context.Context) error) {
	interval := p.Interval
	if interval <= 0 {
		interval = DefaultPollInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := pass(ctx); err != nil && ctx.Err() == nil {
			p.Logger.Error(what, "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// PollOnce first reads the definition again when its folder
// changed, and starts the work items of the station schedules that are due, then lists, for each repo and factory,
// the open issues labelled factory:<key> and admits each new one at the starting station whose label it carries. It carries on past a failing repo or factory and returns every failure,
// except that GitHub being unreachable or refusing the token ends the poll at once and is kept as Problem; a poll that
// reaches every repo without such a failure sets Problem to the first ListProblemOf names, else clears it, and keeps as
// UnreadableRepos the repos GitHub answered 404 for, while a poll that ends early leaves UnreadableRepos as it was.
// While Paused, it ticks no schedule and admits nothing, but still lists the labelled issues so that Problem stays
// current. This recreates the Kotlin AgentsScheduler.enter and its "Factory labels" rules.
func (p *Poller) PollOnce(ctx context.Context) error {
	if p.AfterPass != nil {
		defer p.AfterPass(ctx)
	}
	p.Definition.ReloadIfChanged()
	def := p.Definition.Current()
	// A schedule's last tick stays put while paused, so after resume it ticks once, not once per missed tick.
	paused := p.Paused != nil && p.Paused()
	var scheduleErr error
	if !paused && p.RepoOf == nil {
		scheduleErr = p.startDueStations(ctx, def)
	}
	var errs []error
	skipped := map[string]bool{}
	unreadable := map[string]bool{}
	var listProblem *GitHubProblem
	for _, repo := range p.Repos {
		for _, f := range def.Factories {
			err := p.pollFactory(ctx, def, repo, f, skipped, paused)
			if err == nil {
				continue
			}
			if problem := p.problemOf(err); problem != nil && ctx.Err() == nil {
				p.setProblem(problem)
				return errors.Join(scheduleErr, err)
			}
			if listedNotFound(err) {
				unreadable[repo] = true
			}
			var listed *listError
			if listProblem == nil && p.ListProblemOf != nil && errors.As(err, &listed) {
				listProblem = p.ListProblemOf(repo, listed.err)
			}
			errs = append(errs, err)
		}
	}
	if ctx.Err() == nil {
		p.setUnreadable(unreadable)
		p.setProblem(listProblem)
	}
	return errors.Join(append([]error{scheduleErr}, errs...)...)
}

// pollFactory admits the new tickets of repo, a scope with RepoOf, into f; skipped holds the ambiguous tickets already logged in this poll, by
// key, since a ticket with two factory labels is listed for each factory. While paused it only lists them, so
// the pass still sees GitHub fail.
func (p *Poller) pollFactory(ctx context.Context, def *factory.Definition, repo string, f factory.Factory,
	skipped map[string]bool, paused bool,
) error {
	starting := startingStations(f)
	if len(starting) == 0 {
		return nil
	}
	tickets, err := p.Tracker.Started(ctx, repo, FactoryLabelPrefix+f.Key)
	if err != nil {
		return &listError{err: err}
	}
	if paused {
		return nil
	}
	for _, tk := range tickets {
		station, why := admittingStation(tk, starting, *def)
		if why != "" {
			if !skipped[tk.Key] {
				skipped[tk.Key] = true
				p.Logger.Info("skipping an issue: "+why, "repo", repo, "issue", keyInRepo(repo, tk))
			}
			continue
		}
		if station == "" {
			continue
		}
		known, err := p.Store.HasWorkItem(ctx, tk.Tracker, tk.Key, tk.TrackerID)
		if err != nil {
			return err
		}
		if known {
			continue
		}
		trusted, err := p.labelledByTrusted(ctx, repo, tk, station, f)
		if err != nil {
			return err
		}
		if !trusted {
			continue
		}
		stored := tk
		stored.State = factory.InProgress
		stored.Labels = nil
		w := factory.WorkItem{
			Factory:      f.Key,
			Letter:       f.Letter,
			Repo:         p.workRepo(repo),
			Ticket:       &stored,
			Title:        tk.Title,
			Body:         tk.Text,
			Station:      station,
			StartStation: station,
			CreatedAt:    p.now(),
		}
		admitted, err := p.admit(func() error {
			number, err := p.Store.InsertWorkItem(ctx, w)
			if err != nil {
				return fmt.Errorf("admit %s into %s: %w", tk.Key, f.Key, err)
			}
			w.Number = number
			p.created(w)
			return nil
		})
		if err != nil {
			return err
		}
		if !admitted {
			return nil
		}
		SetTicketState(ctx, p.Tracker, p.Store, p.Logger, w,
			ticket.StateChange{State: factory.InProgress, Factory: f.Key, To: station}, p.now())
	}
	return nil
}

// labelledByTrusted reports whether the latest adders of station's trigger label and of f's label both may start work,
// logging the first that is not once per issue and label set. A label never seen added counts as untrusted.
func (p *Poller) labelledByTrusted(ctx context.Context, repo string, tk factory.Ticket, station string,
	f factory.Factory,
) (bool, error) {
	adders, err := p.Tracker.StartedBy(ctx, tk.Key)
	if errors.Is(err, ticket.ErrMovedOn) {
		p.Logger.Debug("leaving a ticket to a later poll", "issue", keyInRepo(repo, tk), "why", err)
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// A login read that failed is kept until a 401, so it is read again here, or one 503 would refuse every label.
	trust := p.Trust
	if resolving, ok := p.Trust.(resolvingTrust); ok {
		trust = resolving.Resolved(ctx)
	}
	for _, label := range []string{triggerLabel(f, station), FactoryLabelPrefix + f.Key} {
		login := adders[label]
		if trust != nil && trust.MayStart(login) {
			continue
		}
		if p.firstUntrustedLog(untrustedKey(tk)) {
			p.Logger.Info("skipping an issue: a label was added by a login that is not trusted",
				"repo", repo, "issue", keyInRepo(repo, tk), "label", label, "login", login)
		}
		return false, nil
	}
	return true, nil
}

func (p *Poller) firstUntrustedLog(key string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.untrustedLogged[key] {
		return false
	}
	if p.untrustedLogged == nil {
		p.untrustedLogged = map[string]bool{}
	}
	p.untrustedLogged[key] = true
	return true
}

// keyInRepo is tk's key without its repo, such as 7 for acme/widgets#7.
func keyInRepo(repo string, tk factory.Ticket) string {
	return strings.TrimPrefix(tk.Key, repo+"#")
}

func untrustedKey(tk factory.Ticket) string {
	labels := slices.Sorted(slices.Values(tk.Labels))
	return fmt.Sprintf("%s %s %q", tk.Tracker, strings.ToLower(tk.Key), labels)
}

func triggerLabel(f factory.Factory, station string) string {
	for _, st := range f.Stations {
		if st.Name == station {
			return st.StartsOn.Label
		}
	}
	return ""
}

// admittingStation returns the one starting station whose label tk carries, or "" when it carries none. A ticket
// in two factories or at two starting stations is ambiguous, so it is left out with why rather than guessed at. A
// starting station's label counts as a trigger, not a factory, even when it begins with factory: (factory:ready).
func admittingStation(tk factory.Ticket, starting []factory.Station, def factory.Definition) (station, why string) {
	factories := 0
	for _, l := range tk.Labels {
		if isFactorySelector(def, l) {
			factories++
		}
	}
	if factories > 1 {
		return "", "it has more than one factory label"
	}
	var matches []string
	for _, st := range starting {
		if slices.Contains(tk.Labels, st.StartsOn.Label) {
			matches = append(matches, st.Name)
		}
	}
	switch len(matches) {
	case 0:
		return "", ""
	case 1:
		return matches[0], ""
	default:
		return "", "it has the labels of starting stations " + strings.Join(matches, ", ")
	}
}

// Defined factory labels still select their factory when used as triggers; trigger-only ones like factory:ready don't,
// nor do the station labels schematicx mirrors onto an admitted issue (factory:<station>, factory:done).
func isFactorySelector(def factory.Definition, label string) bool {
	key, ok := strings.CutPrefix(label, FactoryLabelPrefix)
	if !ok {
		return false
	}
	for _, f := range def.Factories {
		if f.Key == key {
			return true
		}
	}
	return !isTriggerLabel(def, label) && !isStationLabel(def, label)
}

func isStationLabel(def factory.Definition, label string) bool {
	if label == github.DoneLabel {
		return true
	}
	for _, f := range def.Factories {
		for _, st := range f.Stations {
			if github.StationLabel(st.Name) == label {
				return true
			}
		}
	}
	return false
}

func isTriggerLabel(def factory.Definition, label string) bool {
	for _, f := range def.Factories {
		for _, st := range f.Stations {
			if st.StartsOn.Label == label {
				return true
			}
		}
	}
	return false
}

// starts_on.repos limits only a schedule's ticks, so a labelled issue starts work in any served repo.
func startingStations(f factory.Factory) []factory.Station {
	var starting []factory.Station
	for _, st := range f.Stations {
		if st.StartsOn.Label != "" {
			starting = append(starting, st)
		}
	}
	return starting
}

// workRepo is the repo the work of scope's tickets is done in.
func (p *Poller) workRepo(scope string) string {
	if p.RepoOf == nil {
		return scope
	}
	return p.RepoOf[scope]
}

func (p *Poller) admit(start func() error) (bool, error) {
	if p.Admit == nil {
		return true, start()
	}
	return p.Admit(start)
}

func (p *Poller) created(w factory.WorkItem) {
	if p.Created != nil {
		p.Created(w.Ref())
	}
}

func (p *Poller) now() time.Time {
	if p.Now == nil {
		return time.Now()
	}
	return p.Now()
}
