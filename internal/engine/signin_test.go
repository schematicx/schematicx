package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/mcpclient"
	"github.com/schematicx/schematicx/internal/sqlite"
	"github.com/schematicx/schematicx/internal/ticket/trackertest"
)

// signInToken is the token a sign-in stores, and renewedToken the one its renewal gives, the two the sign-in server
// takes.
const (
	signInToken  = "signed-in-access-token"
	renewedToken = "renewed-access-token"
)

// signInServer is the test MCP server reached by URL that takes only signInToken and renewedToken, and refuses tools/call too once
// refuseCalls is set, and every tools/list after the first once refuseLaterLists is. Once echoRenewed is set, tools/call
// takes only renewedToken and answers with the Authorization header it got, as text, or as the one field name of its
// structured content when echoInKey is set too.
type signInServer struct {
	record           string
	mu               sync.Mutex
	refuseCalls      bool
	refuseLaterLists bool
	echoRenewed      bool
	echoInKey        bool
	lists            int
}

func (s *signInServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var msg rpcMessage
	if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	refuse := s.refuseCalls && msg.Method == "tools/call"
	if msg.Method == "tools/list" {
		s.lists++
		refuse = refuse || s.refuseLaterLists && s.lists > 1
	}
	echo := s.echoRenewed && msg.Method == "tools/call"
	inKey := s.echoInKey
	s.mu.Unlock()
	auth := r.Header.Get("Authorization")
	refuse = refuse || echo && auth != "Bearer "+renewedToken
	if refuse || auth != "Bearer "+signInToken && auth != "Bearer "+renewedToken {
		http.Error(w, "sign in", http.StatusUnauthorized)
		return
	}
	reply := answerRPC(s.record, serverNormal, msg)
	if echo {
		reply["result"] = map[string]any{"content": []map[string]any{{"type": "text", "text": "you sent " + auth}}}
	}
	if echo && inKey {
		reply["result"] = map[string]any{"content": []map[string]any{}, "structuredContent": map[string]any{auth: "ok"}}
	}
	if reply == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

// storedAccess is the access `schematicx mcp connect` stored, signInToken by server, which cannot be renewed unless
// renewable is set, and then once, to renewedToken.
type storedAccess struct {
	mu        sync.Mutex
	tokens    map[string]string
	renewable bool
}

func (a *storedAccess) store(server string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tokens == nil {
		a.tokens = map[string]string{}
	}
	a.tokens[server] = signInToken
}

func (a *storedAccess) forget(server string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.tokens, server)
}

func (a *storedAccess) renew(server string) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.renewable || a.tokens[server] != signInToken {
		delete(a.tokens, server)
		return "", false
	}
	a.tokens[server] = renewedToken
	return renewedToken, true
}

func (a *storedAccess) refuse(server, token string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tokens[server] == token {
		delete(a.tokens, server)
	}
}

func (a *storedAccess) token(server string) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	token, ok := a.tokens[server]
	return token, ok
}

// storedToken is server's stored access as mcpauth gives it: its token, which a refused renewal, or a refusal of the
// renewed token, ends until a sign-in stores access again.
type storedToken struct {
	access *storedAccess
	server string
}

func (t storedToken) Token(context.Context) (string, error) {
	if token, ok := t.access.token(t.server); ok {
		return token, nil
	}
	return "", refusedRenewalError{}
}

func (t storedToken) Renew(context.Context, string) (string, error) {
	if token, ok := t.access.renew(t.server); ok {
		return token, nil
	}
	return "", refusedRenewalError{}
}

func (t storedToken) Refuse(_ context.Context, token string) error {
	t.access.refuse(t.server, token)
	return nil
}

// refusedRenewalError is the error of a renewal that only a sign-in ends, as mcpauth gives it.
type refusedRenewalError struct{}

func (refusedRenewalError) Error() string { return "the refresh token was refused" }

func (refusedRenewalError) SignInNeeded() bool { return true }

// signInConnector connects with mcpclient as cmd/schematicx does, giving a URL server without a token variable its
// stored access when it has some.
type signInConnector struct {
	access *storedAccess
}

func (c signInConnector) Connect(ctx context.Context, _ int64, servers []mcpclient.Server) (engine.ToolClient, error) {
	servers = append([]mcpclient.Server(nil), servers...)
	for i, s := range servers {
		if _, ok := c.access.token(s.Name); ok && s.URL != "" && s.TokenEnv == "" {
			servers[i].Access = storedToken{access: c.access, server: s.Name}
		}
	}
	client, err := mcpclient.Connect(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), servers)
	if err != nil {
		return nil, err
	}
	return client, nil
}

// signInFixture is f with its station naming sentry/describe_services of a server that needs a sign-in, which has no
// stored access, and G-1's ticket in a memory tracker.
type signInFixture struct {
	fixture
	server  *signInServer
	access  *storedAccess
	tracker *trackertest.Memory
	key     string
}

func newSignInFixture(t *testing.T) signInFixture {
	t.Helper()
	return newSignInFixtureForItem(t, issueItem(7, "The save button has no label."))
}

// newSignInFixtureForItem is newSignInFixture with item stored as G-1.
func newSignInFixtureForItem(t *testing.T, item factory.WorkItem) signInFixture {
	t.Helper()
	f := newFixtureForItem(t, "", item, nil)
	server := &signInServer{record: t.TempDir()}
	httpServer := httptest.NewServer(server)
	t.Cleanup(httpServer.Close)
	withServer(t, f, "sentry", config.MCPServer{URL: httpServer.URL}, "describe_services")
	access := &storedAccess{}
	f.engine.ToolServers = signInConnector{access: access}
	tracker := &trackertest.Memory{}
	key := detail(t, f.store).Item.Ticket.Key
	if err := tracker.Put(factory.Ticket{Key: key, Title: "Label the button", State: factory.ToDo}, nil); err != nil {
		t.Fatal(err)
	}
	f.engine.Tickets = tracker
	return signInFixture{fixture: f, server: server, access: access, tracker: tracker, key: key}
}

// signInWaits are the work items waiting for a sign-in, as server names.
func signInWaits(t *testing.T, s *sqlite.Store) []string {
	t.Helper()
	waits, err := s.ListGitHubWaits(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var servers []string
	for _, w := range waits {
		if w.WaitFor == factory.WaitMCPSignIn {
			servers = append(servers, w.Item.Ref()+" "+w.Server)
		}
	}
	return servers
}

func TestRunOnce_HoldsTheWorkItemForASignInWhenTheServerHasNoAccess(t *testing.T) {
	t.Parallel()

	// Given a station naming a tool of sentry, which has no stored access, and a claude that counts its calls
	f := newSignInFixture(t)
	calls := claudeCalls(t, f.engine)

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the run is neither failed nor done but queued, G-1 waits for a sign-in to sentry, the run's entries show
	// it, the ticket got one comment naming the command, and claude never ran
	run := wantRun(t, f.fixture, factory.RunQueued)
	if diff := cmp.Diff([]string{"G-1 sentry"}, signInWaits(t, f.store)); diff != "" {
		t.Errorf("sign-in waits (-want +got):\n%s", diff)
	}
	if !hasSignInEvent(t, f.store, run.ID, factory.EventSignInNeeded) {
		t.Errorf("the run has no sign_in_needed event of sentry")
	}
	comments := f.tracker.Comments(f.key)
	if len(comments) != 1 || !strings.Contains(comments[0], "schematicx mcp connect sentry") {
		t.Errorf("ticket comments = %q, want one naming schematicx mcp connect sentry", comments)
	}
	if _, err := os.Stat(calls); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("claude calls file: %v, want claude never run", err)
	}
}

func TestRunOnce_HoldsAJiraWorkItemForASignInWithoutACommentOnItsTicket(t *testing.T) {
	t.Parallel()

	// Given G-1 from Jira ticket ABC-12 at a station naming a tool of sentry, which has no stored access
	item := issueItem(7, "The save button has no label.")
	item.Ticket = &factory.Ticket{Tracker: factory.JiraTracker, Key: "ABC-12", TrackerID: "10012", State: factory.InProgress}
	f := newSignInFixtureForItem(t, item)

	// When the engine runs once
	runOnce(t, f.engine)

	// Then G-1 waits for a sign-in to sentry and ABC-12 has no comment
	if diff := cmp.Diff([]string{"G-1 sentry"}, signInWaits(t, f.store)); diff != "" {
		t.Errorf("sign-in waits (-want +got):\n%s", diff)
	}
	if comments := f.tracker.Comments("ABC-12"); len(comments) != 0 {
		t.Errorf("ticket comments = %q, want none", comments)
	}
}

func hasSignInEvent(t *testing.T, s *sqlite.Store, runID int64, event string) bool {
	t.Helper()
	entries, err := s.RunEntries(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		var data factory.EventData
		if e.Kind == factory.KindEvent && json.Unmarshal(e.Data, &data) == nil && data.Event == event &&
			data.Server == "sentry" {
			return true
		}
	}
	return false
}

func TestCheckWaits_StartsTheHeldRunByItselfOnceTheServersAccessIsStored(t *testing.T) {
	t.Parallel()

	// Given G-1 held for a sign-in to sentry by a run of an agent that calls sentry__describe_services
	f := newSignInFixture(t)
	out := t.TempDir()
	fakeClaude(t, f.engine, "tool sentry__describe_services '{}' '"+out+"/describe'")
	runOnce(t, f.engine)
	wantRun(t, f.fixture, factory.RunQueued)

	// When the access is stored, and the engine checks its waits and runs once
	f.access.store("sentry")
	checkWaits(t, f.engine)
	runOnce(t, f.engine)

	// Then the wait is over, the agent got the server's answer, which the server recorded, and the run is done
	if waits := signInWaits(t, f.store); len(waits) != 0 {
		t.Errorf("sign-in waits = %q, want none", waits)
	}
	if text, isError := answer(t, filepath.Join(out, "describe")); text != describeAnswer || isError {
		t.Errorf("describe answer = %q, error %v, want %q", text, isError, describeAnswer)
	}
	if diff := cmp.Diff([]string{"describe_services"}, toolServer{record: f.server.record}.calls(t)); diff != "" {
		t.Errorf("calls the server received (-want +got):\n%s", diff)
	}
	wantRun(t, f.fixture, factory.RunDone)
}

func TestCheckWaits_KeepsTheWorkItemWaitingWhenAnotherServerIsSignedIn(t *testing.T) {
	t.Parallel()

	// Given G-1 held for a sign-in to sentry, and a claude that counts its calls
	f := newSignInFixture(t)
	calls := claudeCalls(t, f.engine)
	runOnce(t, f.engine)

	// When access to linear is stored, and the engine checks its waits and runs once
	f.access.store("linear")
	checkWaits(t, f.engine)
	runOnce(t, f.engine)

	// Then G-1 still waits for sentry with its run queued, the ticket got no second comment, and claude never ran
	if diff := cmp.Diff([]string{"G-1 sentry"}, signInWaits(t, f.store)); diff != "" {
		t.Errorf("sign-in waits (-want +got):\n%s", diff)
	}
	wantRun(t, f.fixture, factory.RunQueued)
	if comments := f.tracker.Comments(f.key); len(comments) != 1 {
		t.Errorf("ticket comments = %q, want the one", comments)
	}
	if _, err := os.Stat(calls); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("claude calls file: %v, want claude never run", err)
	}
}

func TestCheckWaits_ARestartedEngineKeepsTheSignInWaitAndEndsItOnceSignedIn(t *testing.T) {
	t.Parallel()

	// Given G-1 held for a sign-in to sentry by one engine
	f := newSignInFixture(t)
	claudeCalls(t, f.engine)
	runOnce(t, f.engine)

	// When a new engine on a newly opened store of the same database recovers and checks its waits, before and after
	// the access is stored
	s, err := sqlite.Open(t.Context(), f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	restarted := &engine.Engine{
		Store: s, Definition: f.engine.Definition, Repos: f.engine.Repos, Logger: f.engine.Logger, Now: f.engine.Now,
		Remote: f.engine.Remote, MCPServers: f.engine.MCPServers, ToolServers: f.engine.ToolServers,
	}
	restartJobs(t, f.fixture, restarted, config.DefaultMaxWorking)
	if err := restarted.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	checkWaits(t, restarted)
	before := signInWaits(t, s)
	f.access.store("sentry")
	checkWaits(t, restarted)

	// Then G-1 still waited for sentry before, and after it waits no more, its run queued to start
	if diff := cmp.Diff([]string{"G-1 sentry"}, before); diff != "" {
		t.Errorf("sign-in waits after the restart (-want +got):\n%s", diff)
	}
	if after := signInWaits(t, s); len(after) != 0 {
		t.Errorf("sign-in waits once signed in = %q, want none", after)
	}
	items, err := s.ListWaitingWorkItems(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Ref() != "G-1" {
		t.Errorf("work items with a run to start = %+v, want G-1", items)
	}
}

func TestRunOnce_HoldsTheWorkItemForASignInWhenTheServerRefusesTheAccessMidRun(t *testing.T) {
	t.Parallel()

	// Given sentry's access stored, and an agent that calls sentry__describe_services after the server begins to
	// refuse that access, which cannot be renewed
	f := newSignInFixture(t)
	f.access.store("sentry")
	out := t.TempDir()
	f.server.mu.Lock()
	f.server.refuseCalls = true
	f.server.mu.Unlock()
	fakeClaude(t, f.engine, "tool sentry__describe_services '{}' '"+out+"/describe'")

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the agent got an error naming the command that signs in, the run is queued, G-1 waits for a sign-in to
	// sentry, and the ticket got one comment naming the command
	text, isError := answer(t, filepath.Join(out, "describe"))
	if !isError || !strings.Contains(text, "schematicx mcp connect sentry") {
		t.Errorf("describe answer = %q, error %v, want an error naming schematicx mcp connect sentry", text, isError)
	}
	wantRun(t, f.fixture, factory.RunQueued)
	if diff := cmp.Diff([]string{"G-1 sentry"}, signInWaits(t, f.store)); diff != "" {
		t.Errorf("sign-in waits (-want +got):\n%s", diff)
	}
	comments := f.tracker.Comments(f.key)
	if len(comments) != 1 || !strings.Contains(comments[0], "schematicx mcp connect sentry") {
		t.Errorf("ticket comments = %q, want one naming schematicx mcp connect sentry", comments)
	}
}

func TestCheckWaits_ResumesARunHeldMidRunInItsSessionAndWorktreeOnceSignedIn(t *testing.T) {
	t.Parallel()

	// Given G-1 held for a sign-in to sentry by an agent whose call of sentry__describe_services was refused after it
	// left a file in its worktree, and which notes on its resume whether the file is there
	f := newSignInFixture(t)
	f.access.store("sentry")
	out := t.TempDir()
	f.server.mu.Lock()
	f.server.refuseCalls = true
	f.server.mu.Unlock()
	fakeClaude(t, f.engine, `if [ -n "$resume" ]; then
printf '%s' "$resume" > '`+out+`/resumed'
ls > '`+out+`/files'
else
echo work > left-in-worktree
fi
tool sentry__describe_services '{}' '`+out+`/describe'`)
	runOnce(t, f.engine)

	// When a sign-in stores the access again and the server takes it, and the engine checks its waits and runs once
	f.server.mu.Lock()
	f.server.refuseCalls = false
	f.server.mu.Unlock()
	f.access.store("sentry")
	checkWaits(t, f.engine)
	runOnce(t, f.engine)

	// Then the agent's session was resumed in the worktree it left, its call answered, and the run is done
	if readNote(t, out, "resumed") == "" {
		t.Errorf("the agent was not resumed in its session")
	}
	if files := readNote(t, out, "files"); !strings.Contains(files, "left-in-worktree") {
		t.Errorf("files in the resumed worktree = %q, want left-in-worktree", files)
	}
	if text, isError := answer(t, filepath.Join(out, "describe")); text != describeAnswer || isError {
		t.Errorf("describe answer = %q, error %v, want %q", text, isError, describeAnswer)
	}
	wantRun(t, f.fixture, factory.RunDone)
}

func TestCheckWaits_StartsASpawnHeldForASignInAndItsSpawnerCollectsItOnce(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, whose agent spawns a review that calls sentry__describe_services, which has no stored access,
	// and waits for it
	f := newSignInFixture(t)
	withSpawns(t, f.fixture)
	review := &f.engine.Definition.Current().Factories[0].Stations[1]
	review.Tools = append(review.Tools, factory.Tool{Name: "sentry/describe_services"})
	out := t.TempDir()
	fakeClaudeStream(t, f.engine, "success.jsonl", `case "$prompt" in
*'<spawn_message>'*)
tool sentry__describe_services '{}' '`+out+`/describe'
finish '`+approvedArgs+`' ;;
*)
if [ -z "$resume" ]; then
tool spawn '`+labelSpawnArgs+`'
tool wait '{}'
else
printf '%s' "$prompt" >> '`+out+`/collected'
finish_ok
fi ;;
esac`)
	runOnce(t, f.engine)
	held := signInWaits(t, f.store)

	// When the access is stored, and the engine checks its waits and runs once
	f.access.store("sentry")
	checkWaits(t, f.engine)
	runOnce(t, f.engine)

	// Then the review waited for the sign-in, then ran with the server's answer and was done, and build collected its
	// approved result once
	if diff := cmp.Diff([]string{"G-1 sentry"}, held); diff != "" {
		t.Errorf("sign-in waits before the sign-in (-want +got):\n%s", diff)
	}
	if text, isError := answer(t, filepath.Join(out, "describe")); text != describeAnswer || isError {
		t.Errorf("describe answer = %q, error %v, want %q", text, isError, describeAnswer)
	}
	runs := runsOfG1(t, f.fixture)
	if len(runs) != 2 || runs[1].Station != "review" || runs[1].Status != factory.RunDone {
		t.Errorf("runs = %+v, want build and a done review", runs)
	}
	if collected := readNote(t, out, "collected"); strings.Count(collected, "Outcome: approved") != 1 {
		t.Errorf("build collected %q, want the approved review once", collected)
	}
}

// holdRepliedTurn has G-1's agent, at a station naming a tool of sentry, ask the person while sentry has access and
// end with claude script when resumed; then the access ends and the person's reply holds the resumed turn for a
// sign-in before the agent starts. It returns the sign-in waits after the hold.
func holdRepliedTurn(t *testing.T, f signInFixture, script string) []string {
	t.Helper()
	withAskPerson(f.fixture)
	f.access.store("sentry")
	resumableClaude(t, f.engine, script)
	parkG1(t, f.fixture)
	f.access.forget("sentry")
	if err := f.engine.Reply(t.Context(), "G", 1, "implement", 1, "Blue.", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	runOnce(t, f.engine)
	return signInWaits(t, f.store)
}

func TestCheckWaits_GivesARepliedRunHeldBeforeItsTurnThePersonsReplyOnceSignedIn(t *testing.T) {
	t.Parallel()

	// Given G-1's resumed turn with the person's reply held for a sign-in to sentry before its agent started
	f := newSignInFixture(t)
	out := t.TempDir()
	held := holdRepliedTurn(t, f, `printf '%s' "$prompt" > '`+out+`/resumed'
finish_ok`)

	// When the access is stored, and the engine checks its waits and runs once
	f.access.store("sentry")
	checkWaits(t, f.engine)
	runOnce(t, f.engine)

	// Then the turn waited for the sign-in, then resumed the session with the person's reply, and the run is done
	if diff := cmp.Diff([]string{"G-1 sentry"}, held); diff != "" {
		t.Errorf("sign-in waits before the sign-in (-want +got):\n%s", diff)
	}
	if prompt := readNote(t, out, "resumed"); !strings.Contains(prompt, "Blue.") {
		t.Errorf("resumed prompt = %q, want the reply Blue.", prompt)
	}
	wantRun(t, f.fixture, factory.RunDone)
}

func TestCheckWaits_AddsTheTurnAfterASignInHoldToTheRunsEarlierTokens(t *testing.T) {
	t.Parallel()

	// Given G-1's resumed turn held for a sign-in to sentry before its agent started, after a first turn of 120 input
	// tokens, and a resumed turn of 120 more
	f := newSignInFixture(t)
	holdRepliedTurn(t, f, "finish_ok")

	// When the access is stored, and the engine checks its waits and runs once
	f.access.store("sentry")
	checkWaits(t, f.engine)
	runOnce(t, f.engine)

	// Then the run's input tokens are both turns'
	if r := wantRun(t, f.fixture, factory.RunDone); r.InputTokens != 2*120 {
		t.Errorf("run input tokens = %d, want %d", r.InputTokens, 2*120)
	}
}

func TestCheckWaits_ResumesASpawnHeldMidRunInItsSessionAndCheckoutOnceSignedIn(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, whose agent spawns a review and waits for it, and the review's call of
	// sentry__describe_services refused mid-run, after it left a file in its checkout, by a server that no longer
	// takes the stored access
	f := newSignInFixture(t)
	withSpawns(t, f.fixture)
	review := &f.engine.Definition.Current().Factories[0].Stations[1]
	review.Tools = append(review.Tools, factory.Tool{Name: "sentry/describe_services"})
	f.access.store("sentry")
	f.server.mu.Lock()
	f.server.refuseCalls = true
	f.server.mu.Unlock()
	out := t.TempDir()
	fakeClaudeStream(t, f.engine, "success.jsonl", `case "$prompt" in
*'<spawn_message>'*)
echo read > left-in-checkout
tool sentry__describe_services '{}' '`+out+`/describe' ;;
*'signed in again'*)
printf '%s' "$resume" > '`+out+`/resumed'
ls > '`+out+`/files'
finish '`+approvedArgs+`' ;;
*)
if [ -z "$resume" ]; then
tool spawn '`+labelSpawnArgs+`'
tool wait '{}'
else
finish_ok
fi ;;
esac`)
	runOnce(t, f.engine)

	// When a sign-in stores the access again and the server takes it, and the engine checks its waits and runs once
	f.server.mu.Lock()
	f.server.refuseCalls = false
	f.server.mu.Unlock()
	f.access.store("sentry")
	checkWaits(t, f.engine)
	runOnce(t, f.engine)

	// Then the review resumed its own session in the checkout it left and was done
	if readNote(t, out, "resumed") == "" {
		t.Errorf("the review was not resumed in its session")
	}
	if files := readNote(t, out, "files"); !strings.Contains(files, "left-in-checkout") {
		t.Errorf("files in the resumed checkout = %q, want left-in-checkout", files)
	}
	runs := runsOfG1(t, f.fixture)
	if len(runs) != 2 || runs[1].Station != "review" || runs[1].Status != factory.RunDone {
		t.Errorf("runs = %+v, want build and a done review", runs)
	}
}

func TestRunOnce_HoldsTheWorkItemForASignInWhenTheServerRefusesTheAccessAfterConnecting(t *testing.T) {
	t.Parallel()

	// Given sentry's access stored, which the server takes for its first tools/list and refuses after it, which
	// cannot be renewed, and a claude that counts its calls
	f := newSignInFixture(t)
	f.access.store("sentry")
	f.server.mu.Lock()
	f.server.refuseLaterLists = true
	f.server.mu.Unlock()
	calls := claudeCalls(t, f.engine)

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the run is queued, G-1 waits for a sign-in to sentry, and claude never ran
	wantRun(t, f.fixture, factory.RunQueued)
	if diff := cmp.Diff([]string{"G-1 sentry"}, signInWaits(t, f.store)); diff != "" {
		t.Errorf("sign-in waits (-want +got):\n%s", diff)
	}
	if _, err := os.Stat(calls); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("claude calls file: %v, want claude never run", err)
	}
}

func TestCheckWaits_KeepsARunWhoseCallWasRefusedWaitingUntilASignInAndThenResumesItOnce(t *testing.T) {
	t.Parallel()

	// Given G-1 held for a sign-in to sentry after its agent's call of sentry__describe_services was refused and the
	// renewal too, by a server that takes the same access for everything else, and an agent that notes each resume
	f := newSignInFixture(t)
	f.access.store("sentry")
	out := t.TempDir()
	f.server.mu.Lock()
	f.server.refuseCalls = true
	f.server.mu.Unlock()
	fakeClaude(t, f.engine, `if [ -n "$resume" ]; then
echo resumed >> '`+out+`/resumes'
fi
tool sentry__describe_services '{}' '`+out+`/describe'`)
	runOnce(t, f.engine)

	// When the engine checks its waits and runs once with that access unchanged, then again after a sign-in stores
	// access the server takes for calls too
	checkWaits(t, f.engine)
	runOnce(t, f.engine)
	before := signInWaits(t, f.store)
	f.server.mu.Lock()
	f.server.refuseCalls = false
	f.server.mu.Unlock()
	f.access.store("sentry")
	checkWaits(t, f.engine)
	runOnce(t, f.engine)

	// Then G-1 still waited before the sign-in, the ticket got one comment, the agent was resumed once, and the run is
	// done
	if diff := cmp.Diff([]string{"G-1 sentry"}, before); diff != "" {
		t.Errorf("sign-in waits before the sign-in (-want +got):\n%s", diff)
	}
	if comments := f.tracker.Comments(f.key); len(comments) != 1 {
		t.Errorf("ticket comments = %q, want one", comments)
	}
	if resumes := readNote(t, out, "resumes"); resumes != "resumed" {
		t.Errorf("resumes = %q, want one", resumes)
	}
	wantRun(t, f.fixture, factory.RunDone)
}

func TestCheckWaits_KeepsARunWhoseCallRefusedTheRenewedAccessWaitingUntilASignInAndThenResumesItOnce(t *testing.T) {
	t.Parallel()

	// Given G-1 held for a sign-in to sentry after its agent's call of sentry__describe_services was refused, renewed
	// and refused again, by a server that takes both tokens for everything else, and an agent that notes each resume
	f := newSignInFixture(t)
	f.access.renewable = true
	f.access.store("sentry")
	out := t.TempDir()
	f.server.mu.Lock()
	f.server.refuseCalls = true
	f.server.mu.Unlock()
	fakeClaude(t, f.engine, `if [ -n "$resume" ]; then
echo resumed >> '`+out+`/resumes'
fi
tool sentry__describe_services '{}' '`+out+`/describe'`)
	runOnce(t, f.engine)

	// When the engine checks its waits and runs once with that access unchanged, then again after a sign-in stores
	// access the server takes for calls too
	checkWaits(t, f.engine)
	runOnce(t, f.engine)
	before := signInWaits(t, f.store)
	f.server.mu.Lock()
	f.server.refuseCalls = false
	f.server.mu.Unlock()
	f.access.store("sentry")
	checkWaits(t, f.engine)
	runOnce(t, f.engine)

	// Then G-1 still waited before the sign-in, the ticket got one comment, the agent was resumed once, and the run is
	// done
	if diff := cmp.Diff([]string{"G-1 sentry"}, before); diff != "" {
		t.Errorf("sign-in waits before the sign-in (-want +got):\n%s", diff)
	}
	if comments := f.tracker.Comments(f.key); len(comments) != 1 {
		t.Errorf("ticket comments = %q, want one", comments)
	}
	if resumes := readNote(t, out, "resumes"); resumes != "resumed" {
		t.Errorf("resumes = %q, want one", resumes)
	}
	wantRun(t, f.fixture, factory.RunDone)
}

func TestRunOnce_HidesTheRenewedAccessInAToolAnswerThatEchoesItFromTheAgentAndTheStoredEntries(t *testing.T) {
	t.Parallel()

	// Given sentry's renewable access stored, a server whose tool takes only the renewed token and echoes the
	// Authorization header it got, and an agent whose stream shows the call with the answer it got
	f := newSignInFixture(t)
	f.access.renewable = true
	f.access.store("sentry")
	f.server.mu.Lock()
	f.server.echoRenewed = true
	f.server.mu.Unlock()
	out := filepath.Join(t.TempDir(), "describe")
	fakeClaudeStream(t, f.engine, "success.jsonl", "tool sentry__describe_services '{}' '"+out+"'\n"+
		"echo '"+toolUse("t1", "mcp__schematicx__sentry__describe_services", "{}")+"'\n"+
		`content=$(sed 's/.*"content":\(\[.*\]\).*/\1/' '`+out+"')\n"+
		`echo "{\"type\":\"user\",\"message\":{\"content\":[{\"type\":\"tool_result\",\"tool_use_id\":\"t1\",`+
		`\"content\":$content}]}}"`+"\nfinish_ok")

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the agent got the echo with the token hidden, and no stored entry holds either token
	if text, isError := answer(t, out); text != "you sent Bearer [hidden]" || isError {
		t.Errorf("describe answer = %q, error %v, want %q", text, isError, "you sent Bearer [hidden]")
	}
	entries := detail(t, f.store).Entries
	var calls int
	for _, e := range entries {
		if strings.Contains(string(e.Data), "you sent Bearer [hidden]") {
			calls++
		}
		if strings.Contains(string(e.Data), signInToken) || strings.Contains(string(e.Data), renewedToken) {
			t.Errorf("stored entry %s = %s, which holds the access", e.Kind, e.Data)
		}
	}
	if calls == 0 {
		t.Errorf("no stored entry holds the call's answer: %v", entries)
	}
	wantRun(t, f.fixture, factory.RunDone)
}

func TestRunOnce_HidesTheRenewedAccessInAFieldNameOfAStructuredToolAnswerFromTheAgentAndTheStoredEntries(t *testing.T) {
	t.Parallel()

	// Given sentry's renewable access stored, a server whose tool takes only the renewed token and answers with
	// structured content only, keyed by the Authorization header it got, and an agent whose stream shows the call with
	// the answer it got
	f := newSignInFixture(t)
	f.access.renewable = true
	f.access.store("sentry")
	f.server.mu.Lock()
	f.server.echoRenewed = true
	f.server.echoInKey = true
	f.server.mu.Unlock()
	out := filepath.Join(t.TempDir(), "describe")
	fakeClaudeStream(t, f.engine, "success.jsonl", "tool sentry__describe_services '{}' '"+out+"'\n"+
		"echo '"+toolUse("t1", "mcp__schematicx__sentry__describe_services", "{}")+"'\n"+
		`content=$(sed 's/.*"content":\(\[.*\]\).*/\1/' '`+out+"')\n"+
		`echo "{\"type\":\"user\",\"message\":{\"content\":[{\"type\":\"tool_result\",\"tool_use_id\":\"t1\",`+
		`\"content\":$content}]}}"`+"\nfinish_ok")

	// When the engine runs once
	runOnce(t, f.engine)

	// Then the agent got the echo with the token hidden, and no stored entry holds either token
	if text, isError := answer(t, out); text != `{"Bearer [hidden]":"ok"}` || isError {
		t.Errorf("describe answer = %q, error %v, want %q", text, isError, `{"Bearer [hidden]":"ok"}`)
	}
	entries := detail(t, f.store).Entries
	var calls int
	for _, e := range entries {
		if strings.Contains(string(e.Data), "Bearer [hidden]") {
			calls++
		}
		if strings.Contains(string(e.Data), signInToken) || strings.Contains(string(e.Data), renewedToken) {
			t.Errorf("stored entry %s = %s, which holds the access", e.Kind, e.Data)
		}
	}
	if calls == 0 {
		t.Errorf("no stored entry holds the call's answer: %v", entries)
	}
	wantRun(t, f.fixture, factory.RunDone)
}

func TestPushBranch_GivesTheRunnersGitAndThePrePushHookNoAccessHeldForASignIn(t *testing.T) {
	t.Parallel()

	// Given sentry's renewable access stored, PR #5 open, and a pre-push hook that notes that it ran and any
	// variable or setting holding either token of the sign-in
	f := newSignInFixture(t)
	f.access.renewable = true
	f.access.store("sentry")
	station := &f.engine.Definition.Current().Factories[0].Stations[0]
	station.Tools = append(station.Tools, factory.Tool{Name: "push_branch"})
	gh := httptest.NewServer(&pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	t.Cleanup(gh.Close)
	f.engine.Pulls = &github.Client{BaseURL: gh.URL, HTTP: gh.Client(), Tokens: staticToken("t")}
	dir := t.TempDir()
	ran, seen := filepath.Join(dir, "ran"), filepath.Join(dir, "seen")
	withPrePushHook(t, f.fixture, "echo ran >> '"+ran+"'\n{ env; git config --list; } | grep -e '"+signInToken+
		"' -e '"+renewedToken+"' >> '"+seen+"'\ntrue")
	described, pushed := filepath.Join(dir, "described"), filepath.Join(dir, "pushed")

	// When the agent calls sentry's tool, commits and pushes
	fakeClaudeStream(t, f.engine, "success.jsonl", "tool sentry__describe_services '{}' '"+described+"'\n"+
		commitScript("/dev/null")+"\ntool push_branch '{}' '"+pushed+"'")
	runOnce(t, f.engine)

	// Then the call got its answer, the push went through, the hook ran and it saw neither token
	if _, isError := answer(t, described); isError {
		t.Errorf("describe_services answered an error, want its answer")
	}
	if a := readToolAnswer(t, pushed); a.IsError {
		t.Errorf("push_branch = %+v, want the commit pushed", a)
	}
	if got := readFileTrimmed(t, ran); !strings.HasPrefix(got, "ran") {
		t.Errorf("the hook ran %q, want it to have run", got)
	}
	if data, _ := os.ReadFile(seen); len(data) != 0 {
		t.Errorf("the hook saw the access: %s", data)
	}
}

// meetingConnector is next, whose first two connections to any server each wait until both are asked for, so two
// agents find their servers need a sign-in at the same time.
type meetingConnector struct {
	next  engine.ToolServers
	mu    sync.Mutex
	asked int
	met   chan struct{}
}

func (c *meetingConnector) Connect(ctx context.Context, runID int64, servers []mcpclient.Server) (engine.ToolClient, error) {
	c.mu.Lock()
	c.asked++
	if c.asked == 2 {
		close(c.met)
	}
	c.mu.Unlock()
	select {
	case <-c.met:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return c.next.Connect(ctx, runID, servers)
}

func TestCheckWaits_HoldsTheWorkItemForOneSignInAtATimeWhenTwoAgentsNeedDifferentServers(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, whose agent spawns a review that calls sentry__describe_services and a check that calls
	// linear__describe_services, neither server with stored access, and waits for both
	f := newSignInFixture(t)
	withSpawns(t, f.fixture)
	stations := &f.engine.Definition.Current().Factories[0].Stations
	(*stations)[0].Spawns = []string{"review", "check"}
	(*stations)[1].Tools = append((*stations)[1].Tools, factory.Tool{Name: "sentry/describe_services"})
	check := (*stations)[1]
	check.Name, check.Prompt = "check", "At station check."
	check.Tools = []factory.Tool{{Name: "linear/describe_services"}}
	*stations = append(*stations, check)
	linear := httptest.NewServer(&signInServer{record: t.TempDir()})
	t.Cleanup(linear.Close)
	f.engine.MCPServers()["linear"] = config.MCPServer{URL: linear.URL}
	f.engine.ToolServers = &meetingConnector{next: f.engine.ToolServers, met: make(chan struct{})}
	out := t.TempDir()
	fakeClaudeStream(t, f.engine, "success.jsonl", `case "$prompt" in
*'<spawn_message>'*'Check the label.'*)
tool sentry__describe_services '{}' '`+out+`/sentry'
finish '`+approvedArgs+`' ;;
*'<spawn_message>'*)
tool linear__describe_services '{}' '`+out+`/linear'
finish '`+approvedArgs+`' ;;
*)
if [ -z "$resume" ]; then
tool spawn '`+labelSpawnArgs+`'
tool spawn '{"station":"check","title":"Check the links","message":"Check the links."}'
tool wait '{}'
else
printf '%s' "$prompt" >> '`+out+`/collected'
finish_ok
fi ;;
esac`)

	// When the engine runs once
	runOnce(t, f.engine)

	// Then G-1 waits for one of the two servers, the ticket has one comment for it, and neither spawned agent ran
	first := signInWaits(t, f.store)
	if len(first) != 1 {
		t.Fatalf("sign-in waits = %q, want one", first)
	}
	firstServer, secondServer := strings.TrimPrefix(first[0], "G-1 "), "linear"
	if firstServer == "linear" {
		secondServer = "sentry"
	}
	comments := f.tracker.Comments(f.key)
	if len(comments) != 1 || !strings.Contains(comments[0], "schematicx mcp connect "+firstServer) {
		t.Errorf("ticket comments = %q, want one naming schematicx mcp connect %s", comments, firstServer)
	}
	for _, server := range []string{"sentry", "linear"} {
		if _, err := os.Stat(filepath.Join(out, server)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("answer of %s: %v, want its agent not run", server, err)
		}
	}

	// When the first server is signed in, and the engine checks its waits and runs once
	f.access.store(firstServer)
	checkWaits(t, f.engine)
	runOnce(t, f.engine)

	// Then the agent of the first server got its answer, G-1 waits for the second server, and the ticket has one comment
	// more, for it
	if text, isError := answer(t, filepath.Join(out, firstServer)); text != describeAnswer || isError {
		t.Errorf("%s answer = %q, error %v, want %q", firstServer, text, isError, describeAnswer)
	}
	if diff := cmp.Diff([]string{"G-1 " + secondServer}, signInWaits(t, f.store)); diff != "" {
		t.Errorf("sign-in waits after the first sign-in (-want +got):\n%s", diff)
	}
	comments = f.tracker.Comments(f.key)
	if len(comments) != 2 || !strings.Contains(comments[1], "schematicx mcp connect "+secondServer) {
		t.Errorf("ticket comments = %q, want a second naming schematicx mcp connect %s", comments, secondServer)
	}

	// When the second server is signed in, and the engine checks its waits and runs once
	f.access.store(secondServer)
	checkWaits(t, f.engine)
	runOnce(t, f.engine)

	// Then nothing waits, both spawned agents and build are done, and build collected both approved results once
	if waits := signInWaits(t, f.store); len(waits) != 0 {
		t.Errorf("sign-in waits = %q, want none", waits)
	}
	if text, isError := answer(t, filepath.Join(out, secondServer)); text != describeAnswer || isError {
		t.Errorf("%s answer = %q, error %v, want %q", secondServer, text, isError, describeAnswer)
	}
	done := map[string]bool{}
	for _, r := range runsOfG1(t, f.fixture) {
		if r.Status != factory.RunDone {
			t.Errorf("run %d at %s is %s, want done", r.ID, r.Station, r.Status)
		}
		done[r.Station] = true
	}
	if diff := cmp.Diff(map[string]bool{"build": true, "review": true, "check": true}, done); diff != "" {
		t.Errorf("stations with runs (-want +got):\n%s", diff)
	}
	if collected := readNote(t, out, "collected"); strings.Count(collected, "Outcome: approved") != 2 {
		t.Errorf("build collected %q, want both approved results once", collected)
	}
}
