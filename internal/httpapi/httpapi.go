// Package httpapi answers HTTP: the embedded client at / and the JSON API under /api/. It holds no business rules.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/schematicx/schematicx/internal/access"
	"github.com/schematicx/schematicx/internal/connection"
	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/factoryedit"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/oversight"
	"github.com/schematicx/schematicx/internal/sqlite"
	"github.com/schematicx/schematicx/internal/workitem"
	"github.com/schematicx/schematicx/web"
)

// SessionCookie is the name of the cookie that carries the session id.
const SessionCookie = "schematicx_session"

const maxSignInBody = 4 << 10

type api struct {
	logger    *slog.Logger
	store     *sqlite.Store
	events    *engine.Events
	guard     *access.Guard
	throttle  *access.Throttle
	idleDays  int
	now       func() time.Time
	workItems WorkItems
	retrier   Retrier
	replier   Replier
	mcpTools  MCPTools
	// connections signs MCP clients in to POST /mcp, whose tools oversight answers.
	connections *connection.Service
	oversight   *oversight.Oversight
	// pingEvery is how long GET /api/work-items/stream stays quiet before it sends a ping.
	pingEvery time.Duration
}

// Retrier runs a failed work item again and rereads a work item's issue; *engine.Engine is one. The factory tools retry
// and refresh_issue go through it too.
type Retrier interface {
	oversight.Engine
}

// Replier hands the person's reply to an agent waiting for one; *engine.Engine is one.
type Replier interface {
	// Reply answers engine.ErrNotWaiting when the agent's latest run is not waiting for a reply, and an error wrapping
	// sqlite.ErrNotFound for an unknown work item or agent. history, when not nil, is added to the work item's history.
	Reply(ctx context.Context, letter string, number int, station string, agentNumber int, text string,
		history *factory.HistoryEntry) error
}

// WorkItems is what GET /api/work-items, GET /api/factories and GET /api/usage answer besides what is stored.
type WorkItems struct {
	// Repos are the GitHub repositories worked on, as owner/repo.
	Repos []string
	// TriggerLabels gives the label that admits an issue into a factory, and the label, factory:<key>, of that factory.
	TriggerLabels func() (factoryLabel, trigger string)
	// GitHub tells whether GitHub can be read.
	GitHub func() GitHubStatus
	// Jira tells whether Jira can be read, in the same shape; nil means no Jira is polled.
	Jira func() GitHubStatus
	// UnreadableRepos gives the repos GitHub answered 404 for, in Repos order; nil means none.
	UnreadableRepos func() []string
	// Definition holds the factories GET /api/factories, the overview map and GET /api/usage show.
	Definition *definition.Holder
	// Editor reads the definition folder's station files for the definition editor and checks its edits.
	Editor *factoryedit.Editor
	// Pulls reads pull requests and their checks for the factory tools; nil when GitHub cannot be read.
	Pulls oversight.Pulls
}

// GitHubStatus is whether GitHub can be read, and when not, why.
type GitHubStatus struct {
	OK    bool         `json:"ok"`
	Error *GitHubError `json:"error,omitempty"`
}

// GitHubError is the tool that is not signed in to GitHub, or cannot reach it, and what fixes it.
type GitHubError struct {
	Tool string `json:"tool"`
	Fix  string `json:"fix"`
}

// GitHubStatusOf is the status for the last poll's problem: ok when problem is nil.
func GitHubStatusOf(problem *workitem.GitHubProblem) GitHubStatus {
	if problem == nil {
		return GitHubStatus{OK: true}
	}
	return GitHubStatus{Error: &GitHubError{Tool: problem.Tool, Fix: problem.Fix}}
}

// New returns the router: the built client's files at / and the API under /api/, where every path but POST
// /api/session needs a session. Event streams follow what is published to events. Sessions last idleDays days unused;
// now is the clock, so tests can move it. Every request must name listen (host:port), or localhost with its port, as
// its Host; when the listen host is a wildcard or loopback, any loopback IP with its port is accepted too. Only
// /mcp/{token} takes any Host, as the gateway calls it at whatever name it knows the engine by. A
// non-GET request with an Origin must come from http:// plus one of those; anything else answers 403 before any route
// runs. Retries go to retrier and replies to replier. Each running run's MCP endpoint is at /mcp/{token}, outside
// sessions, with its tools from mcpTools. The factory's own MCP endpoint is at /mcp, signed in to with OAuth under
// /oauth/ and /.well-known/, with the factory tools of workItems.Definition and s. The browser comes back from signing
// in to another MCP server at /mcp-sign-in/callback.
func New(logger *slog.Logger, s *sqlite.Store, events *engine.Events, listen string, idleDays int, now func() time.Time,
	workItems WorkItems, retrier Retrier, replier Replier, mcpTools MCPTools,
) http.Handler {
	return newHandler(logger, s, events, listen, idleDays, now, workItems, retrier, replier, mcpTools, defaultPingEvery)
}

func newHandler(logger *slog.Logger, s *sqlite.Store, events *engine.Events, listen string, idleDays int, now func() time.Time,
	workItems WorkItems, retrier Retrier, replier Replier, mcpTools MCPTools, pingEvery time.Duration,
) http.Handler {
	client, err := fs.Sub(web.FS, "dist")
	if err != nil {
		panic(fmt.Sprintf("the embedded client has no dist folder: %v", err))
	}
	a := &api{
		logger:      logger,
		store:       s,
		events:      events,
		guard:       access.NewGuard(s, idleDays, now),
		throttle:    access.NewThrottle(now),
		idleDays:    idleDays,
		now:         now,
		workItems:   workItems,
		retrier:     retrier,
		replier:     replier,
		mcpTools:    mcpTools,
		pingEvery:   pingEvery,
		connections: connection.New(s, now, oversight.Grantable),
		oversight:   oversight.New(s, workItems.Definition, workItems.Pulls, retrier, now),
	}
	guarded := http.NewServeMux()
	guarded.HandleFunc("GET /api/session", a.session)
	guarded.HandleFunc("GET /api/factories", a.listFactories)
	guarded.HandleFunc("GET /api/factories/{key}/map", a.factoryMap)
	guarded.HandleFunc("GET /api/factories/{key}/stations", a.factoryStations)
	guarded.HandleFunc("POST /api/factories/{key}/edits", a.editFactory)
	guarded.HandleFunc("GET /api/factories/{key}/layout", a.getLayout)
	guarded.HandleFunc("PUT /api/factories/{key}/layout", a.putLayout)
	guarded.HandleFunc("DELETE /api/factories/{key}/layout", a.deleteLayout)
	guarded.HandleFunc("DELETE /api/factories/{key}/layout/lines/{edge}", a.deleteLayoutLine)
	guarded.HandleFunc("PUT /api/factories/{key}/layout/pos/{station}", a.putLayoutPosition)
	guarded.HandleFunc("PUT /api/factories/{key}/layout/lines/{edge}", a.putLayoutLine)
	guarded.HandleFunc("GET /api/work-items", a.listWorkItems)
	guarded.HandleFunc("GET /api/work-items/stream", a.workItemsStream)
	guarded.HandleFunc("GET /api/work-items/{id}", a.getWorkItem)
	guarded.HandleFunc("GET /api/work-items/{id}/agents/{station}/{number}", a.getAgent)
	guarded.HandleFunc("GET /api/work-items/{id}/events", a.workItemEvents)
	guarded.HandleFunc("POST /api/work-items/{id}/retry", a.retryWorkItem)
	guarded.HandleFunc("POST /api/work-items/{id}/agents/{station}/{number}/reply", a.replyToAgent)
	guarded.HandleFunc("GET /api/usage", a.getUsage)
	guarded.HandleFunc("GET /api/activity", a.getActivity)
	guarded.HandleFunc("GET /api/oauth/requests/{id}", a.getOAuthRequest)
	guarded.HandleFunc("POST /api/oauth/requests/{id}", a.answerOAuthRequest)
	guarded.HandleFunc("/api/", a.notFound)

	mux := http.NewServeMux()
	mux.Handle("/", http.FileServerFS(client))
	mux.HandleFunc("POST /api/session", a.signIn)
	mux.Handle("/api/", a.requireSession(guarded))
	mux.HandleFunc("POST /mcp/{token}", a.mcp)
	mux.HandleFunc("/mcp/{token}", a.mcpMethodNotAllowed)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", a.protectedResource)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", a.protectedResource)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", a.authorizationServer)
	mux.HandleFunc("POST /oauth/register", a.register)
	mux.HandleFunc("GET /oauth/authorize", a.authorize)
	mux.HandleFunc("POST /oauth/token", a.token)
	mux.HandleFunc("GET /mcp-sign-in/callback", a.mcpSignInCallback)
	mux.HandleFunc("POST /mcp", a.factoryMCP)
	mux.HandleFunc("/mcp", a.mcpMethodNotAllowed)
	return a.requireLocalHost(listen, mux)
}

// requireLocalHost guards against DNS rebinding (a foreign Host) and cross-site writes (a foreign Origin). A run's MCP
// endpoint is left out of the Host check: its path holds the run's secret token, which a rebound page does not know.
func (a *api) requireLocalHost(listen string, next http.Handler) http.Handler {
	allowed := []string{listen}
	listenPort, loopbackAllowed := "", false
	if host, port, err := net.SplitHostPort(listen); err == nil {
		allowed = append(allowed, net.JoinHostPort("localhost", port))
		listenPort, loopbackAllowed = port, isWildcardOrLoopback(host)
	}
	isAllowed := func(host string) bool {
		for _, h := range allowed {
			if strings.EqualFold(host, h) {
				return true
			}
		}
		if !loopbackAllowed {
			return false
		}
		ip, port, err := net.SplitHostPort(host)
		return err == nil && port == listenPort && net.ParseIP(ip).IsLoopback()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/mcp/") && !isAllowed(r.Host) {
			a.writeError(w, r, http.StatusForbidden, "forbidden host")
			return
		}
		if r.Method != http.MethodGet {
			if origin, ok := r.Header["Origin"]; ok {
				host, isHTTP := strings.CutPrefix(origin[0], "http://")
				if !isHTTP || !isAllowed(host) {
					a.writeError(w, r, http.StatusForbidden, "forbidden origin")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isWildcardOrLoopback(host string) bool {
	if host == "" || strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsUnspecified() || ip.IsLoopback())
}

// signIn handles POST /api/session with the body {"token": "…"}. On a match with the access token it sets the session
// cookie and answers 204; a wrong token or a malformed body answers 401. After 5 wrong tokens from one address within 15
// minutes, that address gets 429 with {"retryAfterMinutes": n} until the window passes, even for the right token.
func (a *api) signIn(w http.ResponseWriter, r *http.Request) {
	addr := remoteIP(r)
	if minutes, locked := a.throttle.Locked(addr); locked {
		a.writeJSON(w, r, http.StatusTooManyRequests, map[string]int{"retryAfterMinutes": minutes})
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSignInBody)).Decode(&body); err != nil {
		a.writeError(w, r, http.StatusUnauthorized, "wrong access token")
		return
	}
	id, err := a.guard.SignIn(r.Context(), body.Token)
	if errors.Is(err, access.ErrWrongToken) {
		a.throttle.RecordFailure(addr)
		a.writeError(w, r, http.StatusUnauthorized, "wrong access token")
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	a.setSessionCookie(w, id)
	w.WriteHeader(http.StatusNoContent)
}

// session handles GET /api/session: 204 when the caller has a live session, which requireSession has checked.
func (a *api) session(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

type ticketWire struct {
	Tracker string `json:"tracker"`
	Key     string `json:"key"`
	URL     string `json:"url"`
}

type workItemWire struct {
	ID          string `json:"id"`
	Issue       int    `json:"issue"`
	ScheduledBy string `json:"scheduledBy,omitempty"`
	// OpenedBy is the login of who opened the work item's issue, and OpenedAt when, UTC RFC 3339; both are absent for a
	// work item without an issue.
	OpenedBy string `json:"openedBy,omitempty"`
	OpenedAt string `json:"openedAt,omitempty"`
	// Ticket is the ticket the work item started from in a tracker other than GitHub; absent for any other work item.
	Ticket         *ticketWire `json:"ticket,omitempty"`
	Title          string      `json:"title"`
	Repo           string      `json:"repo"`
	Factory        string      `json:"factory"`
	Station        string      `json:"station"`
	Status         string      `json:"status"`
	StartedAt      string      `json:"startedAt"`
	ElapsedSeconds *int64      `json:"elapsedSeconds,omitempty"`
	// WaitingOn, WaitingFor and WaitingPR say what a work item held at its station after its agent finished waits for;
	// WaitingServer is the MCP server a work item held for a sign-in waits on.
	WaitingOn     string `json:"waitingOn,omitempty"`
	WaitingFor    string `json:"waitingFor,omitempty"`
	WaitingPR     int    `json:"waitingPr,omitempty"`
	WaitingServer string `json:"waitingServer,omitempty"`
	// ReviewerSilent is the reviewer's login while the work item waits for a person because the factory asked the
	// reviewer its tries without a verdict on the PR's head; absent otherwise.
	ReviewerSilent string  `json:"reviewerSilent,omitempty"`
	PR             *prWire `json:"pr,omitempty"`
	// PullRequests is the work item's pull requests, sent in the work items list and a work item's detail, not in a
	// factory map; absent when it has none.
	PullRequests []pullRequestWire `json:"pullRequests,omitempty"`
	// AskingStation is the station of a spawned agent waiting for the person's reply while the work item runs on.
	AskingStation string `json:"askingStation,omitempty"`
	// Replied is set while the latest run waits with a reply of the person the engine has not resumed it on yet.
	Replied bool `json:"replied,omitempty"`
	// FailReason is why the latest run failed, absent unless the work item failed.
	FailReason string `json:"failReason,omitempty"`
	// AgentNumber counts the current station's agents from 1: 2 while the station runs its second agent. It is absent
	// when no agent has run at the current station yet, such as at a wait station.
	AgentNumber int `json:"agentNumber,omitempty"`
	// SpawnStations holds the station of each spawn of the current agent that has not ended, in start order; absent
	// when there are none.
	SpawnStations []string `json:"spawnStations,omitempty"`
}

// heldWait is what a work item held at its station waits for, For empty when it is not held, its PR, 0 for none, and
// how its reviewer was asked again, nil when it was not.
type heldWait struct {
	For    string
	PR     int
	Asking *factory.ReviewAsking
	// Server is the MCP server an mcp_sign_in hold waits for a sign-in to.
	Server string
}

type workItemsResponse struct {
	Items        []workItemWire `json:"items"`
	Repos        []string       `json:"repos"`
	FactoryLabel string         `json:"factoryLabel"`
	TriggerLabel string         `json:"triggerLabel"`
	GitHub       GitHubStatus   `json:"github"`
	// Jira is ok when no Jira is polled.
	Jira GitHubStatus `json:"jira"`
	// UnreadableRepos is never null: [] when GitHub reads every repo.
	UnreadableRepos []string `json:"unreadableRepos"`
}

// shownRun is r as the client sees it: a work item without a run is running since it was admitted, and a queued run
// is running since it was queued. Any other status, waiting included, is shown as it is.
func shownRun(item factory.WorkItem, r *factory.Run) *factory.Run {
	if r == nil {
		return &factory.Run{Status: factory.RunRunning, StartedAt: item.CreatedAt}
	}
	if r.Status == factory.RunQueued {
		shown := *r
		shown.Status = factory.RunRunning
		return &shown
	}
	return r
}

// storedStatus is r's status, queued for a work item without a run.
func storedStatus(r *factory.Run) factory.Status {
	if r == nil {
		return factory.RunQueued
	}
	return r.Status
}

// needsInput is the status of a work item whose latest run waits for the person's reply.
const needsInput = "needs-input"

// toTicketWire shows t when it is in a tracker other than GitHub, whose issues are shown by their number, else nil.
func toTicketWire(t *factory.Ticket) *ticketWire {
	if t == nil || t.Tracker == github.Tracker {
		return nil
	}
	return &ticketWire{Tracker: t.Tracker, Key: t.Key, URL: t.URL}
}

// toWorkItemWire shows item at the state of r, its latest run: running, also while r waits on its spawns, needs-input
// while r waits for the person or item is held by wait, done or failed, with its pull request pr, nil for none.
func toWorkItemWire(item factory.WorkItem, r *factory.Run, wait heldWait, pr *sqlite.PullRequest, now time.Time) workItemWire {
	r = shownRun(item, r)
	status := string(r.Status)
	switch {
	case r.Status == factory.RunWaiting && r.WaitsOnSpawns && wait.For == "":
		status = string(factory.RunRunning)
	case r.Status == factory.RunWaiting || wait.For != "":
		status = needsInput
	}
	wire := workItemWire{
		ID:          item.Ref(),
		Issue:       github.IssueNumber(item.Ticket),
		ScheduledBy: item.ScheduledBy,
		Title:       item.Title,
		Repo:        item.Repo,
		Factory:     item.Factory,
		Station:     item.Station,
		Status:      status,
		StartedAt:   formatTime(r.StartedAt),
		PR:          toPRWire(pr),
	}
	if t := item.Ticket; wire.Issue != 0 && t.Author != "" {
		wire.OpenedBy, wire.OpenedAt = t.Author, formatTime(t.CreatedAt)
	}
	wire.Ticket = toTicketWire(item.Ticket)
	if r.Status == factory.RunFailed {
		wire.FailReason = r.FailureReason
	}
	if r.Station == item.Station {
		wire.AgentNumber = r.Number
	}
	if status == string(factory.RunRunning) {
		elapsed := seconds(r.Elapsed(now))
		wire.ElapsedSeconds = &elapsed
	}
	if wait.For != "" {
		wire.WaitingOn, wire.WaitingFor = factory.WaitingOn(wait.For), wait.For
		if wait.For == factory.WaitMCPSignIn {
			wire.WaitingServer = wait.Server
		} else {
			wire.WaitingPR = wait.PR
		}
		if wait.Asking != nil && (wait.For == factory.WaitPersonApproval || wait.For == factory.WaitGitHubApprovals) {
			wire.ReviewerSilent = wait.Asking.SilentReviewer(now)
		}
	}
	return wire
}

// listWorkItems handles GET /api/work-items: every work item newest first, at the state of its latest run (status
// running, also while its agent waits on the agents it spawned, needs-input while its agent waits for the person or it
// is held at its station after its agent finished, with waitingOn, waitingFor and waitingPr then, and reviewerSilent
// while the hold's reviewer was asked its tries without a verdict on the PR's head, done or failed;
// elapsedSeconds only when running; askingStation while a spawned agent waits for the person; replied while its run's
// reply is pending), its factory key and its pull request as pr {number, url, merged} when it has one, merged true only
// when the PR's merge is recorded, and again as pullRequests [{number, url, title, merged, spec, additions, deletions,
// reviews}], with spec false, additions and deletions absent until GitHub gave them, reviews [{login, name, kind,
// state, avatar, at}] absent until read or without reviewers, and the list absent without a PR; failReason when it failed, agentNumber of its current station's agent (2 for the
// second agent there) and spawnStations with the station of each spawn of that agent that has not ended; with the
// repositories, the factory and trigger labels and whether GitHub can be read.
func (a *api) listWorkItems(w http.ResponseWriter, r *http.Request) {
	snapshot, err := a.workItemsSnapshot(r.Context(), r.URL.Query().Get("factory"))
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	a.writeJSON(w, r, http.StatusOK, snapshot)
}

// workItemsSnapshot is GET /api/work-items's body, with only the items of factory when factory is not empty.
func (a *api) workItemsSnapshot(ctx context.Context, factoryKey string) (workItemsResponse, error) {
	stored, err := a.store.ListWorkItemsWithRuns(ctx)
	if err != nil {
		return workItemsResponse{}, fmt.Errorf("list work items: %w", err)
	}
	now := a.now()
	items := make([]workItemWire, 0, len(stored))
	for _, item := range stored {
		if factoryKey != "" && item.Item.Factory != factoryKey {
			continue
		}
		wire := toWorkItemWire(item.Item, item.Run, heldWait{
			For: item.WaitFor, PR: item.WaitPR, Asking: item.ReviewAsking, Server: item.WaitServer,
		}, item.PR, now)
		wire.AskingStation, wire.Replied, wire.SpawnStations = item.AskingStation, item.Replied, item.SpawnStations
		wire.PullRequests = toPullRequestsWire(item.PR)
		items = append(items, wire)
	}
	repos := a.workItems.Repos
	if repos == nil {
		repos = []string{}
	}
	factoryLabel, trigger := a.workItems.TriggerLabels()
	return workItemsResponse{
		Items:           items,
		Repos:           repos,
		FactoryLabel:    factoryLabel,
		TriggerLabel:    trigger,
		GitHub:          a.workItems.GitHub(),
		Jira:            a.jiraStatus(),
		UnreadableRepos: a.unreadableRepos(),
	}, nil
}

func (a *api) jiraStatus() GitHubStatus {
	if a.workItems.Jira == nil {
		return GitHubStatus{OK: true}
	}
	return a.workItems.Jira()
}

func (a *api) unreadableRepos() []string {
	var repos []string
	if a.workItems.UnreadableRepos != nil {
		repos = a.workItems.UnreadableRepos()
	}
	if repos == nil {
		repos = []string{}
	}
	return repos
}

type runWire struct {
	StartedAt      string            `json:"startedAt"`
	EndedAt        string            `json:"endedAt,omitempty"`
	ElapsedSeconds int64             `json:"elapsedSeconds"`
	FailureReason  string            `json:"failureReason,omitempty"`
	Provider       string            `json:"provider"`
	Model          string            `json:"model,omitempty"`
	Entries        []json.RawMessage `json:"entries"`
}

type agentWire struct {
	Station   string      `json:"station"`
	Number    int         `json:"number"`
	Status    string      `json:"status"`
	StartedAt string      `json:"startedAt"`
	EndedAt   string      `json:"endedAt,omitempty"`
	Outcome   string      `json:"outcome,omitempty"`
	Short     string      `json:"short,omitempty"`
	Parent    *parentWire `json:"parent,omitempty"`
	Title     string      `json:"title,omitempty"`
	Provider  string      `json:"provider"`
}

type parentWire struct {
	Station string `json:"station"`
	Number  int    `json:"number"`
}

type workItemDetailResponse struct {
	workItemWire
	Seq             int64       `json:"seq"`
	Run             runWire     `json:"run"`
	Agents          []agentWire `json:"agents"`
	WaitingOnSpawns int         `json:"waitingOnSpawns"`
	// AskingAgent is the number of the spawned agent at askingStation waiting for the person, absent when none is.
	AskingAgent int `json:"askingAgent,omitempty"`
}

type prWire struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	Merged bool   `json:"merged,omitempty"`
}

func toPRWire(pr *sqlite.PullRequest) *prWire {
	if pr == nil {
		return nil
	}
	return &prWire{Number: pr.Number, URL: pr.URL, Merged: pr.Merged}
}

type pullRequestWire struct {
	Number    int    `json:"number"`
	URL       string `json:"url"`
	Title     string `json:"title"`
	Merged    bool   `json:"merged"`
	Spec      bool   `json:"spec"`
	Additions *int   `json:"additions,omitempty"`
	Deletions *int   `json:"deletions,omitempty"`
	// Reviews are the PR's reviewers as GitHub last gave them, absent until read and when there are none.
	Reviews []pullRequestReviewWire `json:"reviews,omitempty"`
}

// pullRequestReviewWire is one reviewer of a PR; at is ms since the epoch of the deciding review, absent for a request.
type pullRequestReviewWire struct {
	Login  string `json:"login"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	State  string `json:"state"`
	Avatar string `json:"avatar,omitempty"`
	At     *int64 `json:"at,omitempty"`
}

func toPullRequestsWire(pr *sqlite.PullRequest) []pullRequestWire {
	if pr == nil {
		return nil
	}
	return []pullRequestWire{{
		Number: pr.Number, URL: pr.URL, Title: pr.Title, Merged: pr.Merged, Additions: pr.Additions,
		Deletions: pr.Deletions, Reviews: toPullRequestReviewsWire(pr.Reviews),
	}}
}

func toPullRequestReviewsWire(reviews []factory.PullRequestReview) []pullRequestReviewWire {
	if len(reviews) == 0 {
		return nil
	}
	out := make([]pullRequestReviewWire, 0, len(reviews))
	for _, rv := range reviews {
		entry := pullRequestReviewWire{Login: rv.Login, Name: rv.Name, Kind: rv.Kind, State: rv.State, Avatar: rv.Avatar}
		if !rv.At.IsZero() {
			at := rv.At.UnixMilli()
			entry.At = &at
		}
		out = append(out, entry)
	}
	return out
}

// getWorkItem handles GET /api/work-items/{id}, where id is a reference such as G-12 in either letter case: the work
// item at the state of its latest run, its change count, that run with its entries, its agents, one per visit to a
// station, oldest first, each at the state of its latest run (running, waiting for the person, done or failed), and its
// PR when one is stored, as pr and as pullRequests [{number, url, title, merged, spec, additions, deletions,
// reviews}], reviews being [{login, name, kind, state, avatar, at}] as the last wait check or merge read them. A
// spawned agent carries its parent, the agent that spawned it, and its title, and shows queued until it starts.
// askingStation and askingAgent name a spawned agent waiting for the person. reviewerSilent is the reviewer's login
// while the hold's reviewer was asked its tries without a verdict on the head. waitingOnSpawns counts the spawns the
// latest run has not collected while it waits on them. The run's entries include a question entry {kind: "question",
// text, at} for each question its agent asked the person. A work item without a run yet shows a running run without
// entries, started when it was admitted, and one running agent at its station, number 1. An unknown id answers 404.
func (a *api) getWorkItem(w http.ResponseWriter, r *http.Request) {
	letter, number, ok := parseRef(r.PathValue("id"))
	if !ok {
		a.writeError(w, r, http.StatusNotFound, "no such work item")
		return
	}
	d, err := a.store.WorkItemDetail(r.Context(), letter, number)
	if errors.Is(err, sqlite.ErrNotFound) {
		a.writeError(w, r, http.StatusNotFound, "no such work item")
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	now := a.now()
	runBody, err := toRunWire(shownRun(d.Item, d.Run), storedStatus(d.Run), d.Entries, now)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	wait := heldWait{For: d.WaitFor, Asking: d.ReviewAsking, Server: d.WaitServer}
	if d.PR != nil {
		wait.PR = d.PR.Number
	}
	item := toWorkItemWire(d.Item, d.Run, wait, d.PR, now)
	item.AskingStation = d.AskingStation
	item.PullRequests = toPullRequestsWire(d.PR)
	a.writeJSON(w, r, http.StatusOK, workItemDetailResponse{
		workItemWire:    item,
		Seq:             d.Seq,
		Run:             runBody,
		Agents:          toAgentWires(d.Item, d.Agents),
		WaitingOnSpawns: d.WaitingOnSpawns,
		AskingAgent:     d.AskingNumber,
	})
}

// toAgentWires shows each agent at the state of its latest run, a waiting run as waiting and a queued spawned run as
// queued, a spawned one with its parent and title; a work item without a run has one running agent.
func toAgentWires(item factory.WorkItem, agents []factory.Run) []agentWire {
	if len(agents) == 0 {
		return []agentWire{{
			Station: item.Station, Number: 1, Status: string(factory.RunRunning), StartedAt: formatTime(item.CreatedAt),
			Provider: factory.ProviderClaude,
		}}
	}
	wires := make([]agentWire, 0, len(agents))
	for _, agent := range agents {
		shown := &agent
		if agent.SpawnedBy == nil {
			shown = shownRun(item, &agent)
		}
		wire := agentWire{
			Station:   shown.Station,
			Number:    shown.Number,
			Status:    string(shown.Status),
			StartedAt: formatTime(shown.StartedAt),
			Title:     shown.SpawnTitle,
			Provider:  providerOf(shown),
		}
		if p := shown.SpawnedBy; p != nil {
			wire.Parent = &parentWire{Station: p.Station, Number: p.Number}
		}
		if !shown.EndedAt.IsZero() {
			wire.EndedAt = formatTime(shown.EndedAt)
		}
		if shown.Status == factory.RunDone {
			wire.Outcome, wire.Short = shown.Finish.Outcome, shown.Finish.Short
		}
		wires = append(wires, wire)
	}
	return wires
}

// toRunWire is shown, a run as the client sees it, with its entries, as its stored status shows them, in the shape of
// RunEntryWire.
func toRunWire(shown *factory.Run, status factory.Status, entries []factory.Entry, now time.Time) (runWire, error) {
	wires := make([]json.RawMessage, 0, len(entries))
	for _, e := range entries {
		wire, err := entryWire(e, status)
		if err != nil {
			return runWire{}, err
		}
		wires = append(wires, wire)
	}
	body := runWire{
		StartedAt:      formatTime(shown.StartedAt),
		ElapsedSeconds: seconds(shown.Elapsed(now)),
		Provider:       providerOf(shown),
		Model:          shown.Model,
		Entries:        wires,
	}
	if !shown.EndedAt.IsZero() {
		body.EndedAt = formatTime(shown.EndedAt)
	}
	if shown.Status == factory.RunFailed {
		body.FailureReason = shown.FailureReason
	}
	return body, nil
}

// providerOf is the CLI r's agent ran on; a run stored without one, or not stored yet, ran on claude.
func providerOf(r *factory.Run) string {
	if r.Provider == "" {
		return factory.ProviderClaude
	}
	return r.Provider
}

// getAgent handles GET /api/work-items/{id}/agents/{station}/{number}: the latest run of agent number at station of
// the work item id, with its entries, in the shape of run in GET /api/work-items/{id}. An unknown work item, station
// or number, or a number that is not a positive integer, answers 404. A run waiting for the person holds its question
// entry and has no endedAt.
func (a *api) getAgent(w http.ResponseWriter, r *http.Request) {
	letter, number, ok := parseRef(r.PathValue("id"))
	agentNumber, err := strconv.Atoi(r.PathValue("number"))
	if !ok || err != nil || agentNumber <= 0 {
		a.writeError(w, r, http.StatusNotFound, "no such agent")
		return
	}
	agent, err := a.store.AgentRun(r.Context(), letter, number, r.PathValue("station"), agentNumber)
	if errors.Is(err, sqlite.ErrNotFound) {
		a.writeError(w, r, http.StatusNotFound, "no such agent")
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	shown := agent.Run
	if shown.Status == factory.RunQueued {
		shown.Status = factory.RunRunning
	}
	body, err := toRunWire(&shown, agent.Run.Status, agent.Entries, a.now())
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	a.writeJSON(w, r, http.StatusOK, body)
}

// retryWorkItem handles POST /api/work-items/{id}/retry: it runs a work item whose latest run failed again as a new
// run, which GET /api/work-items/{id} and the event stream then show, and answers 204. A work item whose latest run
// has not failed answers 409; an unknown id answers 404.
func (a *api) retryWorkItem(w http.ResponseWriter, r *http.Request) {
	letter, number, ok := parseRef(r.PathValue("id"))
	if !ok {
		a.writeError(w, r, http.StatusNotFound, "no such work item")
		return
	}
	err := a.retrier.Retry(r.Context(), letter, number, "", nil)
	switch {
	case errors.Is(err, sqlite.ErrNotFound):
		a.writeError(w, r, http.StatusNotFound, "no such work item")
	case errors.Is(err, engine.ErrNotRetryable):
		a.writeError(w, r, http.StatusConflict, "only a failed work item can be retried")
	case err != nil:
		a.internalError(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// maxReplyRunes is the longest reply the person may send an agent, in characters.
const maxReplyRunes = 20_000

// maxReplyBody bounds a reply's request body: 20,000 characters of up to 4 bytes, each escaped at most as \uXXXX.
const maxReplyBody = maxReplyRunes*12 + 1<<10

// replyToAgent handles POST /api/work-items/{id}/agents/{station}/{number}/reply with the body {"text": "…"}: it
// stores the person's reply to the agent waiting for one, which the run's reply entry and the event stream then show,
// and answers 202; the engine resumes the agent with it once a working slot is free. A text that is missing, blank or
// over 20,000 characters, or a malformed body, answers 400; an agent not waiting for a reply answers 409; an unknown
// work item or agent answers 404.
func (a *api) replyToAgent(w http.ResponseWriter, r *http.Request) {
	letter, number, ok := parseRef(r.PathValue("id"))
	agentNumber, err := strconv.Atoi(r.PathValue("number"))
	if !ok || err != nil || agentNumber <= 0 {
		a.writeError(w, r, http.StatusNotFound, "no such agent")
		return
	}
	var body struct {
		Text *string `json:"text"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxReplyBody))
	if err := dec.Decode(&body); err != nil || body.Text == nil || !errors.Is(dec.Decode(&struct{}{}), io.EOF) {
		a.writeError(w, r, http.StatusBadRequest, "the body must be {\"text\": \"…\"}")
		return
	}
	text := *body.Text
	if strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > maxReplyRunes {
		a.writeError(w, r, http.StatusBadRequest, "the reply must hold 1 to 20,000 characters")
		return
	}
	err = a.replier.Reply(r.Context(), letter, number, r.PathValue("station"), agentNumber, text, nil)
	switch {
	case errors.Is(err, sqlite.ErrNotFound):
		a.writeError(w, r, http.StatusNotFound, "no such agent")
	case errors.Is(err, engine.ErrNotWaiting):
		a.writeError(w, r, http.StatusConflict, "not waiting for a reply")
	case err != nil:
		a.internalError(w, r, err)
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

// entryWire is e of a run of status in the shape of RunEntryWire in web/src/types.ts: its data's fields with its kind,
// a tools entry's calls without their full input and answer, which only read_run shows.
func entryWire(e factory.Entry, status factory.Status) (json.RawMessage, error) {
	e, err := e.ShownIn(status)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(e.Data, &fields); err != nil {
		return nil, fmt.Errorf("entry %d data: %w", e.Seq, err)
	}
	if e.Kind == factory.KindTools {
		tools, err := shownTools(e.Data)
		if err != nil {
			return nil, fmt.Errorf("entry %d tools: %w", e.Seq, err)
		}
		fields["tools"] = tools
		// The seq names the entry, so a page can put the entry in its place again once a call of it is answered.
		seq, err := json.Marshal(e.Seq)
		if err != nil {
			return nil, fmt.Errorf("entry %d seq: %w", e.Seq, err)
		}
		fields["seq"] = seq
	}
	kind, err := json.Marshal(e.Kind)
	if err != nil {
		return nil, fmt.Errorf("entry %d kind: %w", e.Seq, err)
	}
	fields["kind"] = kind
	wire, err := json.Marshal(fields)
	if err != nil {
		return nil, fmt.Errorf("entry %d: %w", e.Seq, err)
	}
	return wire, nil
}

// shownTools is the tools of a tools entry's data with only the fields the page shows.
func shownTools(data json.RawMessage) (json.RawMessage, error) {
	var d factory.ToolsData
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, err
	}
	shown := make([]factory.ToolCall, 0, len(d.Tools))
	for _, c := range d.Tools {
		shown = append(shown, factory.ToolCall{Name: c.Name, Arg: c.Arg, Detail: c.Detail, State: c.State})
	}
	return json.Marshal(shown)
}

// parseRef splits a reference such as G-12 into its letter and number.
func parseRef(ref string) (letter string, number int, ok bool) {
	letter, digits, ok := strings.Cut(ref, "-")
	if !ok || letter == "" {
		return "", 0, false
	}
	number, err := strconv.Atoi(digits)
	if err != nil || number <= 0 {
		return "", 0, false
	}
	return letter, number, true
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

func seconds(d time.Duration) int64 {
	return int64(d / time.Second)
}

func (a *api) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(SessionCookie)
		if err != nil {
			a.writeError(w, r, http.StatusUnauthorized, "sign in first")
			return
		}
		ok, err := a.guard.Check(r.Context(), cookie.Value)
		if err != nil {
			a.internalError(w, r, err)
			return
		}
		if !ok {
			a.writeError(w, r, http.StatusUnauthorized, "sign in first")
			return
		}
		// Renewing the cookie's lifetime with the session keeps the browser from dropping a session still in use.
		a.setSessionCookie(w, cookie.Value)
		next.ServeHTTP(w, r)
	})
}

func (a *api) setSessionCookie(w http.ResponseWriter, id string) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // the server serves plain HTTP only, so Secure would stop sign-in
		Name:     SessionCookie,
		Value:    id,
		Path:     "/",
		MaxAge:   a.idleDays * 24 * 60 * 60,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

func (a *api) notFound(w http.ResponseWriter, r *http.Request) {
	a.writeError(w, r, http.StatusNotFound, "no such API path")
}

func (a *api) internalError(w http.ResponseWriter, r *http.Request, err error) {
	a.logger.Error("api request", "method", r.Method, "path", r.URL.Path, "err", err)
	a.writeError(w, r, http.StatusInternalServerError, "internal error")
}

func (a *api) writeError(w http.ResponseWriter, r *http.Request, status int, message string) {
	a.writeJSON(w, r, status, map[string]string{"error": message})
}

func (a *api) writeJSON(w http.ResponseWriter, r *http.Request, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		a.logger.Debug("write response", "path", r.URL.Path, "err", err)
	}
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
