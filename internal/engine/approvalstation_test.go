package engine_test

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// approvalGitHub is a fake GitHub with PR #12 of acme/widgets at head abc123, or at the commit written in headFile
// when it is set, and the reviews and the GraphQL answer of review threads set on it. It conflicts with its base when
// conflicting is set. It counts the reads of the reviews and answers the next failingReviewReads of them with a 500.
type approvalGitHub struct {
	mu                 sync.Mutex
	reviewReads        int
	failingReviewReads int
	state              string
	merged             bool
	conflicting        bool
	reviews            []map[string]any
	threads            string
	headFile           string
}

func (g *approvalGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/widgets/compare/"+readPRBase+"..."+g.head() &&
		r.Header.Get("Accept") == "application/vnd.github.diff":
		_, _ = w.Write([]byte(readPRDiff))
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/widgets/pulls/12":
		pr := ghPull(12, g.state, g.merged)
		pr["head"] = map[string]any{"sha": g.head()}
		pr["base"] = map[string]any{"sha": readPRBase}
		if g.conflicting {
			pr["mergeable"], pr["mergeable_state"] = false, "dirty"
		}
		_ = json.NewEncoder(w).Encode(pr)
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/widgets/issues/12/comments":
		_, _ = w.Write([]byte(`[]`))
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/widgets/pulls/12/reviews":
		g.reviewReads++
		if g.failingReviewReads > 0 {
			g.failingReviewReads--
			http.Error(w, `{"message":"Server Error"}`, http.StatusInternalServerError)
			return
		}
		reviews := g.reviews
		if reviews == nil {
			reviews = []map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(reviews)
	case r.Method == http.MethodPost && r.URL.Path == "/graphql" && g.threads != "":
		_, _ = w.Write([]byte(g.threads))
	default:
		http.NotFound(w, r)
	}
}

func (g *approvalGitHub) head() string {
	if g.headFile == "" {
		return "abc123"
	}
	head, err := os.ReadFile(g.headFile)
	if err != nil {
		return "abc123"
	}
	return strings.TrimSpace(string(head))
}

func (g *approvalGitHub) review(login, state, commit string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.reviews = append(g.reviews, map[string]any{
		"user": map[string]any{"login": login}, "state": state, "commit_id": commit,
		"submitted_at": "2026-12-01T10:00:00Z",
	})
}

// reads is how many times the reviews were read since the last call.
func (g *approvalGitHub) reads() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := g.reviewReads
	g.reviewReads = 0
	return n
}

// failNextReviewReads answers the next n reads of the reviews with a 500.
func (g *approvalGitHub) failNextReviewReads(n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.failingReviewReads = n
}

func (g *approvalGitHub) merge() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.state, g.merged = "closed", true
}

// approvalFixture is G-1 with PR #12, after build of a factory build → approve → deploy → end ran, where approve is a
// wait station for person_approval; alice and bob are trusted and factory-bot is the token's login.
func approvalFixture(t *testing.T, gh *approvalGitHub) fixture {
	t.Helper()
	f := newFixture(t, "")
	approve := station("approve", to("deploy"))
	approve.WaitsFor = factory.WaitPersonApproval
	withStations(t, f, station("build", to("approve")), approve, station("deploy", to(factory.End)))
	f.engine.Definition.Current().Factories[0].Stations[1].Prompt = ""
	setPR(t, f, 12)
	gh.state = "open"
	f.engine.Pulls = githubClient(t, gh)
	f.engine.Trust = github.NewTrust("factory-bot", []string{"alice", "bob"})
	scriptedClaude(t, f.engine, "finish_ok", "finish_ok")
	runOnce(t, f.engine)
	return f
}

func assertAtApprove(t *testing.T, f fixture) {
	t.Helper()
	if d := detail(t, f.store); d.Item.Station != "approve" || d.WaitFor != factory.WaitPersonApproval {
		t.Errorf("G-1 at %q waiting for %q, want approve waiting for person_approval", d.Item.Station, d.WaitFor)
	}
}

func TestCheckWaits_StaysAtAPersonApprovalStationWithoutATrustedApprovalOfTheHead(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		reviews [][3]string
	}{
		{"an approval of an older commit", [][3]string{{"alice", "APPROVED", "old999"}}},
		{"a stranger's approval", [][3]string{{"mallory", "APPROVED", "abc123"}}},
		{"the token login's approval", [][3]string{{"factory-bot", "APPROVED", "abc123"}}},
		{
			"an approval while another trusted login requests changes",
			[][3]string{{"bob", "CHANGES_REQUESTED", "abc123"}, {"alice", "APPROVED", "abc123"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 waiting at approve for PR #12 at head abc123, which has the case's reviews
			gh := &approvalGitHub{}
			f := approvalFixture(t, gh)
			for _, rv := range tt.reviews {
				gh.review(rv[0], rv[1], rv[2])
			}

			// When the waits are checked
			checkWaits(t, f.engine)

			// Then G-1 still waits at approve
			assertAtApprove(t, f)
		})
	}
}

func TestCheckWaits_MovesFromAPersonApprovalStationWithTheApprovedEventOnATrustedApprovalOfTheHead(t *testing.T) {
	t.Parallel()

	// Given G-1 waiting at approve after a pass with no reviews, then alice's approval of head abc123, and a subscriber
	gh := &approvalGitHub{}
	f := approvalFixture(t, gh)
	checkWaits(t, f.engine)
	assertAtApprove(t, f)
	gh.review("alice", "APPROVED", "abc123")
	f.engine.Events = &engine.Events{}
	events, unsubscribe := f.engine.Events.Subscribe("G-1")
	defer unsubscribe()

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then the approved event entry of PR #12 is published and G-1 moved to deploy
	entry := <-events
	if entry.Entry == nil || entry.Entry.Kind != factory.KindEvent {
		t.Fatalf("first event = %+v, want the event entry", entry)
	}
	var data map[string]any
	if err := json.Unmarshal(entry.Entry.Data, &data); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"event": "approved", "pr": 12.0, "at": now.UTC().Format(time.RFC3339)}
	if diff := cmp.Diff(want, data); diff != "" {
		t.Errorf("event data (-want +got):\n%s", diff)
	}
	if d := detail(t, f.store); d.Item.Station != "deploy" || d.WaitFor != "" {
		t.Errorf("G-1 at %q waiting for %q, want deploy, not waiting", d.Item.Station, d.WaitFor)
	}
}

func TestCheckWaits_MovesFromAPersonApprovalStationWhenThePRIsMergedByHand(t *testing.T) {
	t.Parallel()

	// Given G-1 waiting at approve, with PR #12 merged without any review
	gh := &approvalGitHub{}
	f := approvalFixture(t, gh)
	gh.merge()

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then G-1 moved to deploy
	if d := detail(t, f.store); d.Item.Station != "deploy" || d.WaitFor != "" {
		t.Errorf("G-1 at %q waiting for %q, want deploy, not waiting", d.Item.Station, d.WaitFor)
	}
}

func TestCheckWaits_KeepsAnAgentStationsApprovalWaitWithAForwardExitWhenATrustedPersonRequestsChanges(t *testing.T) {
	t.Parallel()

	// Given G-1 with PR #12 held at approve, an agent station that waits for person_approval and leads to deploy, and
	// alice then requesting changes at head abc123
	gh := &approvalGitHub{state: "open"}
	f := newFixture(t, "")
	approve := station("approve", to("deploy"))
	approve.WaitsFor = factory.WaitPersonApproval
	withStations(t, f, approve, station("deploy", to(factory.End)))
	setPR(t, f, 12)
	f.engine.Pulls = githubClient(t, gh)
	f.engine.Trust = github.NewTrust("factory-bot", []string{"alice"})
	scriptedClaude(t, f.engine, "finish_ok")
	runOnce(t, f.engine)
	gh.review("alice", "CHANGES_REQUESTED", "abc123")

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then G-1 still waits at approve rather than moving on to deploy without an approval
	assertAtApprove(t, f)
}

// approvalHolds are the holds for person_approval that move G-1 on from approve to deploy: a wait station's, and an
// agent station's with a forward exit.
var approvalHolds = map[string]func(t *testing.T, gh *approvalGitHub) fixture{
	"a wait station": approvalFixture,
	"an agent station with a forward exit": func(t *testing.T, gh *approvalGitHub) fixture {
		f := newFixture(t, "")
		approve := station("approve", to("deploy"))
		approve.WaitsFor = factory.WaitPersonApproval
		withStations(t, f, approve, station("deploy", to(factory.End)))
		setPR(t, f, 12)
		f.engine.Pulls = githubClient(t, gh)
		f.engine.Trust = github.NewTrust("factory-bot", []string{"alice"})
		scriptedClaude(t, f.engine, "finish_ok")
		runOnce(t, f.engine)
		return f
	},
}

func TestCheckWaits_KeepsAnApprovalWaitPastTheMergeStationWhenThePRConflictsWithItsBase(t *testing.T) {
	t.Parallel()

	for name, setUp := range approvalHolds {
		t.Run(name, func(t *testing.T) {
			// Given G-1 with PR #12 held at approve for person_approval by the case's station, which leads to deploy,
			// and the PR then conflicting with its base
			gh := &approvalGitHub{state: "open"}
			f := setUp(t, gh)
			before := visitsOf(t, f, 1)
			gh.mu.Lock()
			gh.conflicting = true
			gh.mu.Unlock()

			// When the waits are checked
			checkWaits(t, f.engine)

			// Then G-1 still waits at approve, with no run settled or started
			assertAtApprove(t, f)
			if diff := cmp.Diff(before, visitsOf(t, f, 1)); diff != "" {
				t.Errorf("visits (-before +after):\n%s", diff)
			}
		})
	}
}

func TestCheckWaits_KeepsAnApprovalWaitPastTheMergeStationWhenATrustedReviewerOpensAThread(t *testing.T) {
	t.Parallel()

	for name, setUp := range approvalHolds {
		t.Run(name, func(t *testing.T) {
			// Given G-1 with PR #12 held at approve for person_approval by the case's station, which leads to deploy,
			// and alice then posting a COMMENTED review with an open thread
			gh := &approvalGitHub{state: "open"}
			f := setUp(t, gh)
			gh.review("alice", "COMMENTED", "abc123")
			gh.mu.Lock()
			gh.threads = threadsAnswer(false, ghComment("alice", "Why this name?"))
			gh.mu.Unlock()

			// When the waits are checked
			checkWaits(t, f.engine)

			// Then G-1 still waits at approve rather than moving on to deploy without an approval
			assertAtApprove(t, f)
		})
	}
}

func TestCheckWaits_KeepsAnApprovalWaitStationWaitingOnTheTokensOwnApprovalWhileItsLoginIsUnknown(t *testing.T) {
	t.Parallel()

	// Given G-1 with PR #12 held at the wait station approve, which leads to deploy, a trust listing factory-bot whose
	// token's login cannot be read, and factory-bot then approving head abc123
	gh := &approvalGitHub{state: "open"}
	f := approvalFixture(t, gh)
	f.engine.Trust = listedLoginTrust{}
	gh.review("factory-bot", "APPROVED", "abc123")

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then G-1 still waits at approve
	assertAtApprove(t, f)
}

// approvedFromApprove checks that events got PR #12's approved event and that G-1 moved from approve to deploy.
func approvedFromApprove(t *testing.T, f fixture, events <-chan engine.Event) {
	t.Helper()
	var entry engine.Event
	select {
	case entry = <-events:
	default:
		t.Fatalf("no event published; G-1 is %+v", detail(t, f.store).Item)
	}
	if entry.Entry == nil || entry.Entry.Kind != factory.KindEvent {
		t.Fatalf("first event = %+v, want the event entry", entry)
	}
	var data map[string]any
	if err := json.Unmarshal(entry.Entry.Data, &data); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"event": "approved", "pr": 12.0, "at": now.UTC().Format(time.RFC3339)}
	if diff := cmp.Diff(want, data); diff != "" {
		t.Errorf("event data (-want +got):\n%s", diff)
	}
	if d := detail(t, f.store); d.Item.Station != "deploy" || d.WaitFor != "" {
		t.Errorf("G-1 at %q waiting for %q, want deploy, not waiting", d.Item.Station, d.WaitFor)
	}
}

func TestCheckWaits_ReadsAPersonApprovalWaitsReviewsOncePerPass(t *testing.T) {
	t.Parallel()

	// Given G-1 waiting at approve after a pass, with alice's approval of an older commit than head abc123
	gh := &approvalGitHub{}
	f := approvalFixture(t, gh)
	checkWaits(t, f.engine)
	gh.review("alice", "APPROVED", "old999")
	gh.reads()

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then PR #12's reviews were read once and G-1 still waits at approve
	if got := gh.reads(); got != 1 {
		t.Errorf("reviews reads = %d, want 1", got)
	}
	assertAtApprove(t, f)
}

func TestCheckWaits_EndsAPersonApprovalWaitOnTheApprovalWhenThePagesReadOfTheReviewsFails(t *testing.T) {
	t.Parallel()

	// Given G-1 waiting at approve, alice's approval of head abc123, a subscriber, and the next read of PR #12's
	// reviews failing
	gh := &approvalGitHub{}
	f := approvalFixture(t, gh)
	checkWaits(t, f.engine)
	gh.review("alice", "APPROVED", "abc123")
	f.engine.Events = &engine.Events{}
	events, unsubscribe := f.engine.Events.Subscribe("G-1")
	defer unsubscribe()
	gh.failNextReviewReads(1)

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then the approved event is published and G-1 moved to deploy
	approvedFromApprove(t, f, events)
}
