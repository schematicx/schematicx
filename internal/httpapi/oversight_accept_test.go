package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
)

// acceptGitHub is a fake GitHub for acme/widgets with PR #12 open at head, where commit abc123 has tree t1, def456
// tree t1 and fff999 tree t2.
type acceptGitHub struct {
	head string
}

func (g acceptGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	trees := map[string]string{"abc123": "t1", "def456": "t1", "fff999": "t2"}
	path := r.URL.Path
	if path == "/repos/acme/widgets/pulls/12" {
		_ = json.NewEncoder(w).Encode(map[string]any{"number": 12, "state": "open", "head": map[string]any{"sha": g.head}})
		return
	}
	if tree, ok := trees[strings.TrimPrefix(path, "/repos/acme/widgets/git/commits/")]; ok {
		_ = json.NewEncoder(w).Encode(map[string]any{"tree": map[string]any{"sha": tree}})
		return
	}
	http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
}

// newAcceptServer serves G-1 at review, a review station, whose run passed approving head abc123 of PR #12, through a
// runner reading gh as GitHub.
func newAcceptServer(t *testing.T, gh acceptGitHub) oauthClient {
	t.Helper()
	c := newOAuthServer(t)
	c.f.runner.Definition = definition.Fixed(factory.Definition{Factories: []factory.Factory{{
		Key: "gizmo", Name: "Gizmo", Letter: "G",
		Stations: []factory.Station{{
			Name: "implement", Tools: []factory.Tool{{Name: "read_pr"}}, Next: factory.Next{Station: run.End},
		}},
	}}})
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	c.f.runner.Pulls = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: factoryToken("t1")}
	runID := startActivityRun(t, c.f, "G", start)
	if err := c.f.store.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatal(err)
	}
	last := entry(t, factory.KindDone, factory.EndData{At: start.Format("2006-01-02T15:04:05Z"), Text: "Passed."}, start)
	finish := factory.Finish{Summary: "Passed.", Short: "review passed", Next: run.End, ReviewedHead: "abc123"}
	if _, _, err := c.f.store.EndRunWithEntry(t.Context(), runID, last, factory.RunDone, "", finish, start); err != nil {
		t.Fatalf("end run: %v", err)
	}
	return c
}

func TestAcceptHeadTool_MovesTheReviewToAHeadWithTheSameTreeAndRecordsIt(t *testing.T) {
	t.Parallel()

	// Given G-1 whose review passed at abc123 (tree t1), PR #12 now at def456 with tree t1, and a connection named
	// "My laptop" given accept_head
	c := newAcceptServer(t, acceptGitHub{head: "def456"})
	token := c.connectWith([]string{"accept_head"})

	// When it accepts G-1's head
	result := c.callWith(token, "accept_head", `{"ref":"G-1","reason":"Rebased onto main"}`)

	// Then the answer names both heads, the review's reviewed head is def456, and G-1's history holds one entry with
	// the connection's name and reason whose detail holds both heads
	var answer struct {
		OldHead string `json:"oldHead"`
		NewHead string `json:"newHead"`
	}
	answerOf(t, "accept_head", result, &answer)
	if answer.OldHead != "abc123" || answer.NewHead != "def456" {
		t.Errorf("answer = %+v, want abc123 to def456", answer)
	}
	if head := latestRun(t, c.f).Finish.ReviewedHead; head != "def456" {
		t.Errorf("reviewed head = %q, want def456", head)
	}
	history := historyOfG1(t, c.f)
	want := []string{"via My laptop: accepted head — Rebased onto main"}
	if diff := cmp.Diff(want, historyTexts(t, c.f)); diff != "" {
		t.Fatalf("history (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(`{"oldHead":"abc123","newHead":"def456"}`, string(history[0].Detail)); diff != "" {
		t.Errorf("detail (-want +got):\n%s", diff)
	}
}

func TestAcceptHeadTool_RefusesAHeadWithAnotherTreeAndRecordsNothing(t *testing.T) {
	t.Parallel()

	// Given G-1 whose review passed at abc123 (tree t1), PR #12 now at fff999 with tree t2, and a connection given
	// accept_head
	c := newAcceptServer(t, acceptGitHub{head: "fff999"})
	token := c.connectWith([]string{"accept_head"})

	// When it accepts G-1's head
	result := c.callWith(token, "accept_head", `{"ref":"G-1","reason":"Rebased onto main"}`)

	// Then the call answers a tool error naming both trees, the reviewed head stays abc123, and G-1 has no history
	if !result.IsError || !strings.Contains(result.Content[0].Text, "has tree t2, not the tree t1") {
		t.Errorf("accept_head = %+v, want a tool error naming trees t2 and t1", result)
	}
	if head := latestRun(t, c.f).Finish.ReviewedHead; head != "abc123" {
		t.Errorf("reviewed head = %q, want abc123", head)
	}
	if history := historyOfG1(t, c.f); len(history) != 0 {
		t.Errorf("history = %+v, want none", history)
	}
}
