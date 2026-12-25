package workitem

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
)

// FactoryLabelPrefix starts the label that puts an issue in a factory: factory:<key>.
const FactoryLabelPrefix = "factory:"

// DefaultPollInterval is how often GitHub is polled for labelled issues.
const DefaultPollInterval = 60 * time.Second

// Issues lists a repository's open issues carrying a label, and who last added each label of an issue.
type Issues interface {
	ListOpenIssues(ctx context.Context, repo, label string) ([]github.Issue, error)
	LabelAdders(ctx context.Context, repo string, number int) (map[string]string, error)
}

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
	HasWorkItem(ctx context.Context, repo string, issue int) (bool, error)
	InsertWorkItem(ctx context.Context, w WorkItem) (int, error)
	// LastTick is when station's schedule last ticked for repo in factory, and false when it never has.
	LastTick(ctx context.Context, factory, station, repo string) (time.Time, bool, error)
	SetLastTick(ctx context.Context, factory, station, repo string, at time.Time) error
	// HasOpenScheduled reports whether the latest work item station scheduled on repo in factory has not ended.
	HasOpenScheduled(ctx context.Context, factory, station, repo string) (bool, error)
}

// Poller admits labelled GitHub issues as work items.
type Poller struct {
	Issues Issues
	// Trust decides whose labels admit an issue; nil trusts nobody.
	Trust Trust
	Store Store
	// Labels puts each admitted issue's station label on it; nil writes no labels.
	Labels Labeler
	// Definition is read again at the start of every pass when its folder changed.
	Definition *definition.Holder
	// Repos are the GitHub repositories polled, as owner/repo.
	Repos []string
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
	// ProblemChanged, when set, is called each time Problem changes, from none to one, back, or to another problem.
	ProblemChanged func()

	mu      sync.Mutex
	problem *GitHubProblem
	// untrustedLogged holds the issues already logged as labelled by an untrusted login, keyed by untrustedKey.
	untrustedLogged map[string]bool
}

// GitHubProblem is why the last poll could not read GitHub: the tool that is not signed in and what fixes it.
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

func (p *Poller) setProblem(problem *GitHubProblem) {
	p.mu.Lock()
	changed := !sameProblem(p.problem, problem)
	p.problem = problem
	p.mu.Unlock()
	if changed && p.ProblemChanged != nil {
		p.ProblemChanged()
	}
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
	var unauthorized *github.UnauthorizedError
	var urlErr *url.Error
	var bodyErr *github.BodyReadError
	var status *github.StatusError
	switch {
	case errors.Is(err, github.ErrNoToken):
		return signInWithGH
	case errors.As(err, &unauthorized):
		if unauthorized.Source == github.SourceEnv {
			return &GitHubProblem{Tool: "GITHUB_TOKEN", Fix: "set GITHUB_TOKEN to a valid token"}
		}
		return signInWithGH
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

// Run polls at once and then every Interval until ctx is done, logging each failed poll.
func (p *Poller) Run(ctx context.Context) {
	interval := p.Interval
	if interval <= 0 {
		interval = DefaultPollInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := p.PollOnce(ctx); err != nil && ctx.Err() == nil {
			p.Logger.Error("poll GitHub", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// PollOnce first reads the definition again when its folder changed and starts the work items of the station schedules
// that are due, then lists, for each repo and factory, the open issues labelled factory:<key> and admits each new one at
// the starting station whose label it carries. It carries on past a failing repo or factory and returns every failure,
// except that GitHub being unreachable or refusing the token ends the poll at once and is kept as Problem; a poll
// without GitHub failures clears Problem. While Paused, it ticks no schedule and admits nothing, but still lists the
// labelled issues so that Problem stays current. This recreates the Kotlin AgentsScheduler.enter and its "Factory
// labels" rules.
func (p *Poller) PollOnce(ctx context.Context) error {
	if p.AfterPass != nil {
		defer p.AfterPass(ctx)
	}
	p.Definition.ReloadIfChanged()
	def := p.Definition.Current()
	// A schedule's last tick stays put while paused, so after resume it ticks once, not once per missed tick.
	paused := p.Paused != nil && p.Paused()
	var scheduleErr error
	if !paused {
		scheduleErr = p.startDueStations(ctx, def)
	}
	var errs []error
	skipped := map[string]bool{}
	for _, repo := range p.Repos {
		for _, f := range def.Factories {
			var err error
			if paused {
				err = p.listFactory(ctx, repo, f)
			} else {
				err = p.pollFactory(ctx, def, repo, f, skipped)
			}
			if err == nil {
				continue
			}
			if problem := gitHubProblem(err); problem != nil && ctx.Err() == nil {
				p.setProblem(problem)
				return errors.Join(scheduleErr, err)
			}
			errs = append(errs, err)
		}
	}
	if len(errs) == 0 {
		p.setProblem(nil)
	}
	return errors.Join(append([]error{scheduleErr}, errs...)...)
}

// listFactory reads repo's open issues labelled for f, admitting none, so that a paused pass still sees GitHub fail.
func (p *Poller) listFactory(ctx context.Context, repo string, f definition.Factory) error {
	if len(startingStations(f)) == 0 {
		return nil
	}
	_, err := p.Issues.ListOpenIssues(ctx, repo, FactoryLabelPrefix+f.Key)
	return err
}

// pollFactory admits repo's new issues into f; skipped holds the ambiguous issues already logged in this poll, as
// repo#number, since an issue with two factory labels is listed for each factory.
func (p *Poller) pollFactory(ctx context.Context, def *definition.Definition, repo string, f definition.Factory,
	skipped map[string]bool,
) error {
	starting := startingStations(f)
	if len(starting) == 0 {
		return nil
	}
	issues, err := p.Issues.ListOpenIssues(ctx, repo, FactoryLabelPrefix+f.Key)
	if err != nil {
		return err
	}
	for _, issue := range issues {
		if issue.PullRequest {
			continue
		}
		station, why := admittingStation(issue, starting, *def)
		if why != "" {
			if key := fmt.Sprintf("%s#%d", repo, issue.Number); !skipped[key] {
				skipped[key] = true
				p.Logger.Info("skipping an issue: "+why, "repo", repo, "issue", issue.Number)
			}
			continue
		}
		if station == "" {
			continue
		}
		known, err := p.Store.HasWorkItem(ctx, repo, issue.Number)
		if err != nil {
			return err
		}
		if known {
			continue
		}
		trusted, err := p.labelledByTrusted(ctx, repo, issue, station, f)
		if err != nil {
			return err
		}
		if !trusted {
			continue
		}
		w := WorkItem{
			Factory:        f.Key,
			Letter:         f.Letter,
			Repo:           repo,
			Issue:          issue.Number,
			Title:          issue.Title,
			Body:           issue.Body,
			Author:         issue.Author,
			IssueCreatedAt: issue.CreatedAt,
			Station:        station,
			StartStation:   station,
			CreatedAt:      p.now(),
		}
		admitted, err := p.admit(func() error {
			number, err := p.Store.InsertWorkItem(ctx, w)
			if err != nil {
				return fmt.Errorf("admit %s#%d into %s: %w", repo, issue.Number, f.Key, err)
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
		MoveLabels(ctx, p.Labels, p.Logger, w, "", station)
	}
	return nil
}

// labelledByTrusted reports whether the latest adders of station's trigger label and of f's label both may start work,
// logging the first that is not once per issue and label set. A label never seen added counts as untrusted.
func (p *Poller) labelledByTrusted(ctx context.Context, repo string, issue github.Issue, station string,
	f definition.Factory,
) (bool, error) {
	adders, err := p.Issues.LabelAdders(ctx, repo, issue.Number)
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
		if p.firstUntrustedLog(untrustedKey(repo, issue)) {
			p.Logger.Info("skipping an issue: a label was added by a login that is not trusted",
				"repo", repo, "issue", issue.Number, "label", label, "login", login)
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

func untrustedKey(repo string, issue github.Issue) string {
	labels := slices.Sorted(slices.Values(issue.Labels))
	return fmt.Sprintf("%s#%d %q", strings.ToLower(repo), issue.Number, labels)
}

func triggerLabel(f definition.Factory, station string) string {
	for _, st := range f.Stations {
		if st.Name == station {
			return st.StartsOn.Label
		}
	}
	return ""
}

// admittingStation returns the one starting station whose label issue carries, or "" when it carries none. An issue
// in two factories or at two starting stations is ambiguous, so it is left out with why rather than guessed at. A
// starting station's label counts as a trigger, not a factory, even when it begins with factory: (factory:ready).
func admittingStation(issue github.Issue, starting []definition.Station, def definition.Definition) (station, why string) {
	factories := 0
	for _, l := range issue.Labels {
		if isFactorySelector(def, l) {
			factories++
		}
	}
	if factories > 1 {
		return "", "it has more than one factory label"
	}
	var matches []string
	for _, st := range starting {
		if slices.Contains(issue.Labels, st.StartsOn.Label) {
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
func isFactorySelector(def definition.Definition, label string) bool {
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

func isStationLabel(def definition.Definition, label string) bool {
	if label == DoneLabel {
		return true
	}
	for _, f := range def.Factories {
		for _, st := range f.Stations {
			if StationLabel(st.Name) == label {
				return true
			}
		}
	}
	return false
}

func isTriggerLabel(def definition.Definition, label string) bool {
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
func startingStations(f definition.Factory) []definition.Station {
	var starting []definition.Station
	for _, st := range f.Stations {
		if st.StartsOn.Label != "" {
			starting = append(starting, st)
		}
	}
	return starting
}

func (p *Poller) admit(start func() error) (bool, error) {
	if p.Admit == nil {
		return true, start()
	}
	return p.Admit(start)
}

func (p *Poller) created(w WorkItem) {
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
