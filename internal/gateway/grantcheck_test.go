package gateway_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
)

const (
	grantedRun    = 7
	grantedPR     = 5
	grantedBranch = "schematicx/G-1-add-login"
	widgets       = "acme/widgets"
)

// granted is a gateway in front of a stand-in GitHub that counts the requests reaching it, holding identities altair
// and vega, and the engine's client of it.
type granted struct {
	server *gateway.Server
	engine *gateway.Client
	calls  *atomic.Int64
}

// grantedGateway is a gateway logging to logs whose stand-in GitHub answers a new PR as #12 from grantedBranch, and
// anything else with an empty object.
func grantedGateway(t *testing.T, logs io.Writer) granted {
	t.Helper()
	var calls atomic.Int64
	standIn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/pulls") {
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"number":12,"state":"open","head":{"ref":"`+grantedBranch+`","sha":"abc"},`+
				`"base":{"ref":"main","sha":"def"}}`)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(standIn.Close)
	identities := map[string]config.Identity{
		"altair": {TokenCommand: tokenCommand(t, "ghp_altair_secret")},
		"vega":   {TokenCommand: tokenCommand(t, "ghp_vega_secret")},
	}
	server, err := gateway.New(gateway.Tokens{GitHubURL: standIn.URL, Main: staticTokenSource("ghp_main_secret")},
		identities, gateway.CopiesConfig{
			Dir: t.TempDir(), URL: func(r string) string { return standIn.URL + "/" + r + ".git" },
		}, slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	served := httptest.NewServer(server)
	t.Cleanup(served.Close)
	return granted{server: server, engine: server.Client(served.URL, served.Client()), calls: &calls}
}

// grant grants grantedRun widgets with grantedBranch, grantedPR, tools and identity, and answers its client.
func (g granted) grant(t *testing.T, identity string, tools ...string) *gateway.Client {
	t.Helper()
	err := g.engine.GrantRun(t.Context(), factory.RunGrant{
		RunID: grantedRun, Repo: widgets, Branch: grantedBranch, PR: grantedPR, Tools: tools, Identity: identity,
	})
	if err != nil {
		t.Fatal(err)
	}
	return g.engine.ForRun(grantedRun, g.server.Copies().RunAuthorization(grantedRun))
}

// wantRefused fails t unless err is the gateway's refusal of grantedRun naming missing and GitHub got nothing.
func (g granted) wantRefused(t *testing.T, err error, missing string) {
	t.Helper()
	var refused *gateway.NotGrantedError
	if !errors.As(err, &refused) || refused.Run != grantedRun || !strings.Contains(refused.Missing, missing) {
		t.Errorf("err = %v, want the gateway's refusal of run %d naming %q", err, grantedRun, missing)
	}
	if n := g.calls.Load(); n != 0 {
		t.Errorf("the stand-in GitHub got %d requests, want none", n)
	}
}

func TestGateway_RefusesARunsActionOnAnotherPRThanItsGrants(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		act  func(ctx context.Context, run *gateway.Client) error
	}{
		{"a comment", func(ctx context.Context, run *gateway.Client) error {
			return run.CreateComment(ctx, widgets, 9, "Looks good")
		}},
		{"a review", func(ctx context.Context, run *gateway.Client) error {
			_, err := run.CreateReview(ctx, widgets, 9, "abc", "COMMENT", "Two notes", nil)
			return err
		}},
		{"a merge", func(ctx context.Context, run *gateway.Client) error {
			_, err := run.MergePullRequest(ctx, widgets, 9, "abc")
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Given a run granted PR #5 with the comment, review and merge tools
			g := grantedGateway(t, io.Discard)
			run := g.grant(t, "", "comment_pr", "review_pr", "merge_pr")

			// When the run acts on PR #9
			err := tc.act(t.Context(), run)

			// Then the gateway refuses it, naming PR #9, and GitHub got nothing
			g.wantRefused(t, err, "PR #9")
		})
	}
}

func TestGateway_RefusesAMergeByARunWhoseToolsLackMergePR(t *testing.T) {
	t.Parallel()

	// Given a run granted PR #5 with the comment tool alone
	g := grantedGateway(t, io.Discard)
	run := g.grant(t, "", "comment_pr")

	// When the run merges PR #5 with its own valid key
	_, err := run.MergePullRequest(t.Context(), widgets, grantedPR, "abc")

	// Then the gateway refuses it, naming merge_pr, and GitHub got nothing
	g.wantRefused(t, err, "merge_pr")
}

func TestGateway_RefusesARunsPostAsAnIdentityOtherThanItsGrants(t *testing.T) {
	t.Parallel()

	// Given a run granted PR #5 with the comment tool, posting as altair
	g := grantedGateway(t, io.Discard)
	run := g.grant(t, "altair", "comment_pr")

	// When the run comments on PR #5 as vega
	err := run.As("vega").CreateComment(t.Context(), widgets, grantedPR, "Looks good")

	// Then the gateway refuses it, naming vega, and GitHub got nothing
	g.wantRefused(t, err, "identity vega")
}

func TestGateway_RefusesARunsActionOnAnotherRepo(t *testing.T) {
	t.Parallel()

	// Given a run granted PR #5 of acme/widgets with the comment tool
	g := grantedGateway(t, io.Discard)
	run := g.grant(t, "", "comment_pr")

	// When the run comments on #5 of acme/other
	err := run.CreateComment(t.Context(), otherRepo, grantedPR, "Looks good")

	// Then the gateway refuses it, naming acme/other, and GitHub got nothing
	g.wantRefused(t, err, "repo "+otherRepo)
}

func TestGateway_RefusesAnyActionOfARunAfterItsGrantEnded(t *testing.T) {
	t.Parallel()

	// Given a run granted PR #5 with the comment tool, whose grant has ended
	g := grantedGateway(t, io.Discard)
	run := g.grant(t, "", "comment_pr")
	if err := g.engine.EndRun(t.Context(), grantedRun); err != nil {
		t.Fatal(err)
	}

	// When the run comments on PR #5
	err := run.CreateComment(t.Context(), widgets, grantedPR, "Looks good")

	// Then the gateway refuses it for want of a live grant, and GitHub got nothing
	g.wantRefused(t, err, "live grant")
}

func TestGateway_RefusesARunsReplyToAThreadItDidNotReadAmongItsPRs(t *testing.T) {
	t.Parallel()

	// Given a run granted PR #5 with the answer_thread tool, which read none of its threads
	g := grantedGateway(t, io.Discard)
	run := g.grant(t, "", "answer_thread")

	// When the run replies to thread PRRT_9
	err := run.ReplyToReviewThread(t.Context(), "PRRT_9", "Fixed")

	// Then the gateway refuses it, naming the thread, and GitHub got nothing
	g.wantRefused(t, err, "PRRT_9")
}

func TestGateway_CarriesOutARunsCommentOnItsGrantsPRWithTheCommentTool(t *testing.T) {
	t.Parallel()

	// Given a run granted PR #5 with the comment tool
	g := grantedGateway(t, io.Discard)
	run := g.grant(t, "", "comment_pr")

	// When the run comments on PR #5
	err := run.CreateComment(t.Context(), widgets, grantedPR, "Looks good")

	// Then the comment reached GitHub
	if err != nil || g.calls.Load() != 1 {
		t.Errorf("CreateComment = %v with %d requests to GitHub, want nil and 1", err, g.calls.Load())
	}
}

func TestGateway_LetsARunCommentOnThePRItOpenedFromItsBranch(t *testing.T) {
	t.Parallel()

	// Given a run granted no PR, with the open_pr and comment tools, that opened PR #12 from its branch
	g := grantedGateway(t, io.Discard)
	if err := g.engine.GrantRun(t.Context(), factory.RunGrant{
		RunID: grantedRun, Repo: widgets, Branch: grantedBranch, Tools: []string{"open_pr", "comment_pr"},
	}); err != nil {
		t.Fatal(err)
	}
	run := g.engine.ForRun(grantedRun, g.server.Copies().RunAuthorization(grantedRun))
	if _, err := run.OpenPullRequest(t.Context(), widgets, "Add login", grantedBranch, "main", "Body"); err != nil {
		t.Fatal(err)
	}

	// When the run comments on PR #12
	err := run.CreateComment(t.Context(), widgets, 12, "Ready")

	// Then the comment reached GitHub after the PR was opened
	if err != nil || g.calls.Load() != 2 {
		t.Errorf("CreateComment = %v with %d requests to GitHub, want nil and 2", err, g.calls.Load())
	}
}

func TestGateway_RefusesARunsPROfAnotherBranchThanItsGrants(t *testing.T) {
	t.Parallel()

	// Given a run granted grantedBranch with the open_pr tool
	g := grantedGateway(t, io.Discard)
	run := g.grant(t, "", "open_pr")

	// When the run opens a PR from another branch
	_, err := run.OpenPullRequest(t.Context(), widgets, "Other", "schematicx/G-2-other", "main", "Body")

	// Then the gateway refuses it, naming that branch, and GitHub got nothing
	g.wantRefused(t, err, "branch schematicx/G-2-other")
}

func TestGateway_LogsARefusalWithTheRunTheActionAndWhatWasMissing(t *testing.T) {
	t.Parallel()

	// Given a gateway logging to logs and a run granted PR #5 with the comment tool alone
	var logs safeBuffer
	g := grantedGateway(t, &logs)
	run := g.grant(t, "", "comment_pr")

	// When the run merges PR #5
	_, err := run.MergePullRequest(t.Context(), widgets, grantedPR, "abc")

	// Then the refusal names merge_pr, and the log names the run, the action and merge_pr
	g.wantRefused(t, err, "merge_pr")
	logged := logs.String()
	for _, want := range []string{
		`msg="gateway refused an action"`, "run=7", "method=PUT", "path=/gateway/v1/repos/acme/widgets/pulls/5/merge",
		"merge_pr",
	} {
		if !strings.Contains(logged, want) {
			t.Errorf("log %q does not hold %q", logged, want)
		}
	}
}
