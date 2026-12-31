package gateway_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/github"
)

const (
	grantedRun    = 7
	grantedPR     = 5
	grantedBranch = "schematicx/G-1-add-login"
	widgets       = "acme/widgets"
	grantedIssue  = 3
	listedSub     = 21
	listedSubID   = 2100
	createdSub    = 30
	createdSubID  = 3000
	unrelatedID   = 9900
	// strangersID is an issue marked as a sub-task of grantedIssue by another login, otherTicketsID one of issue #4.
	strangersID    = 3100
	otherTicketsID = 3200
)

// granted is a gateway in front of a stand-in GitHub that counts the requests reaching it, holding identities altair
// and vega, and the engine's client of it.
type granted struct {
	server *gateway.Server
	engine *gateway.Client
	calls  *atomic.Int64
}

// grantedGateway is a gateway logging to logs whose stand-in GitHub answers a new PR as #12 from grantedBranch, a new
// issue as createdSub, any issue's sub-issues as listedSub alone, and anything else with an empty object.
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
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/sub_issues"):
			_, _ = io.WriteString(w, `[{"number":`+strconv.Itoa(listedSub)+`,"id":`+strconv.Itoa(listedSubID)+`}]`)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/issues/"+strconv.Itoa(grantedPR)+"/comments"):
			_, _ = io.WriteString(w, `[{"id":9,"user":{"login":"octo"},"body":"Rename it",`+
				`"html_url":"https://github.com/acme/widgets/pull/5#issuecomment-9","created_at":"2026-12-01T11:00:00Z"}]`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/issues"):
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"number":`+strconv.Itoa(createdSub)+`,"id":`+strconv.Itoa(createdSubID)+`}`)
		case r.Method == http.MethodPost && r.URL.Path == "/graphql":
			_, _ = io.WriteString(w, `{"data":{"viewer":{"login":"factory-bot"}}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/"+widgets+"/issues":
			const marker = "<!-- schematicx kind=subtask ref=acme/widgets#"
			_ = json.NewEncoder(w).Encode([]map[string]any{
				markedIssue(createdSubID, "factory-bot", marker+"3/a1 -->"),
				markedIssue(strangersID, "stranger", marker+"3/a1 -->"),
				markedIssue(otherTicketsID, "factory-bot", marker+"4/a1 -->"),
			})
		default:
			_, _ = io.WriteString(w, `{}`)
		}
	}))
	t.Cleanup(standIn.Close)
	identities := map[string]config.Identity{
		"altair": {TokenCommand: tokenCommand(t, "ghp_altair_secret")},
		"vega":   {TokenCommand: tokenCommand(t, "ghp_vega_secret")},
	}
	server, err := gateway.New(gateway.Tokens{GitHubURL: standIn.URL, Main: staticTokenSource("ghp_main_secret")},
		gateway.Settings{Identities: identities, MayMerge: []string{widgets}}, gateway.CopiesConfig{
			Dir: t.TempDir(), URL: func(r string) string { return standIn.URL + "/" + r + ".git" },
		}, slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return granted{server: server, engine: engineClient(t, server), calls: &calls}
}

// markedIssue is an open issue with id, whose number is a hundredth of it, by login, ending with marker.
func markedIssue(id int, login, marker string) map[string]any {
	return map[string]any{
		"number": id / 100, "id": id, "title": "Task", "state": "open", "body": "Text\n\n" + marker,
		"user": map[string]any{"login": login},
	}
}

// grant grants grantedRun widgets with grantedBranch, grantedPR, grantedIssue, tools and identity, and answers its
// client.
func (g granted) grant(t *testing.T, identity string, tools ...string) *gateway.Client {
	t.Helper()
	_, err := g.engine.GrantRun(t.Context(), factory.RunGrant{
		RunID: grantedRun, Repo: widgets, Branch: grantedBranch, PR: grantedPR, Issue: grantedIssue, Tools: tools,
		Identity: identity,
	})
	if err != nil {
		t.Fatal(err)
	}
	return g.engine.ForRun(grantedRun)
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
	if _, err := g.engine.GrantRun(t.Context(), factory.RunGrant{
		RunID: grantedRun, Repo: widgets, Branch: grantedBranch, Tools: []string{"open_pr", "comment_pr"},
	}); err != nil {
		t.Fatal(err)
	}
	run := g.engine.ForRun(grantedRun)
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

func TestGateway_RefusesARunsPostThatLeavesOutTheIdentityItsGrantPostsAs(t *testing.T) {
	t.Parallel()

	// Given a run granted PR #5 with the comment tool, posting as altair
	g := grantedGateway(t, io.Discard)
	run := g.grant(t, "altair", "comment_pr")

	// When the run comments on PR #5 naming no identity, which would post with the main token
	err := run.CreateComment(t.Context(), widgets, grantedPR, "Looks good")

	// Then the gateway refuses it, naming altair, and GitHub got nothing
	g.wantRefused(t, err, "identity altair")
}

func TestGateway_RefusesARunsMergeThatNamesTheIdentityItsGrantPostsAs(t *testing.T) {
	t.Parallel()

	// Given a run granted PR #5 with the review and merge tools, posting as altair
	g := grantedGateway(t, io.Discard)
	run := g.grant(t, "altair", "review_pr", "merge_pr")

	// When the run merges PR #5 naming altair, whose token is only for its posts
	_, err := run.As("altair").MergePullRequest(t.Context(), widgets, grantedPR, "abc")

	// Then the gateway refuses it, naming altair, and GitHub got nothing
	g.wantRefused(t, err, "identity altair")
}

func TestGateway_RefusesARunsLookupOfItsBranchInAnotherOwnersFork(t *testing.T) {
	t.Parallel()

	// Given a run granted grantedBranch of acme/widgets with the open_pr tool
	g := grantedGateway(t, io.Discard)
	run := g.grant(t, "", "open_pr")

	// When the run looks up the PR of a branch of that name owned by a fork's owner
	_, err := run.FindPullRequest(t.Context(), widgets, "forker", grantedBranch)

	// Then the gateway refuses it, naming the owner, and GitHub got nothing
	g.wantRefused(t, err, "owner forker")
}

func TestGateway_RefusesACommentOnThePRByARunWhoseOnlyCommentToolIsSkipSubissue(t *testing.T) {
	t.Parallel()

	// Given a run granted PR #5 with skip_subissue alone
	g := grantedGateway(t, io.Discard)
	run := g.grant(t, "", "skip_subissue")

	// When the run comments on PR #5
	err := run.CreateComment(t.Context(), widgets, grantedPR, "Looks good")

	// Then the gateway refuses it, naming #5 as none of the sub-issues it listed, and GitHub got nothing
	g.wantRefused(t, err, "issue #5")
}

func TestGateway_RefusesACommentOnASubIssueByARunWithCommentPRAndListSubissues(t *testing.T) {
	t.Parallel()

	// Given a run granted comment_pr and list_subissues that listed its ticket's sub-issue
	g := grantedGateway(t, io.Discard)
	run := g.grant(t, "", "comment_pr", "list_subissues")
	if _, err := run.ListSubIssues(t.Context(), widgets, grantedIssue); err != nil {
		t.Fatal(err)
	}
	g.calls.Store(0)

	// When the run comments on that sub-issue
	err := run.CreateComment(t.Context(), widgets, listedSub, "Skipped")

	// Then the gateway refuses it, naming the sub-issue as no PR of the run's, and GitHub got nothing
	g.wantRefused(t, err, "PR #21")
}

func TestGateway_RefusesAttachingAnIssueTheRunDidNotCreateAsASubIssue(t *testing.T) {
	t.Parallel()

	// Given a run granted create_subissue that created an issue
	g := grantedGateway(t, io.Discard)
	run := g.grant(t, "", "create_subissue")
	if _, err := run.CreateIssue(t.Context(), widgets, "Task", "Text"); err != nil {
		t.Fatal(err)
	}
	g.calls.Store(0)

	// When the run attaches an unrelated existing issue to its ticket by GitHub's id
	err := run.AddSubIssue(t.Context(), widgets, grantedIssue, unrelatedID)

	// Then the gateway refuses it, naming that id, and GitHub got nothing
	g.wantRefused(t, err, "id 9900")
}

func TestGateway_LetsARunAttachOnlyTheListedIssuesTheFactoryCreatedForItsTicket(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		id      int64
		refused string
	}{
		"created for its ticket":       {id: createdSubID},
		"marked by a stranger":         {id: strangersID, refused: "id 3100"},
		"created for another ticket's": {id: otherTicketsID, refused: "id 3200"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			// Given a run granted create_subissue alone that listed the repo's newest issues, as after a lost answer
			g := grantedGateway(t, io.Discard)
			run := g.grant(t, "", "create_subissue")
			if _, err := run.NewestEntries(t.Context(), widgets, 1); err != nil {
				t.Fatal(err)
			}
			g.calls.Store(0)

			// When the run attaches the case's issue to its ticket
			err := run.AddSubIssue(t.Context(), widgets, grantedIssue, tt.id)

			// Then only the one the factory created for its ticket reaches GitHub
			if tt.refused != "" {
				g.wantRefused(t, err, tt.refused)
			} else if err != nil {
				t.Errorf("err = %v, want nil", err)
			}
		})
	}
}

func TestGateway_RefusesBlockingAListedSubIssueTheRunDidNotCreate(t *testing.T) {
	t.Parallel()

	// Given a run granted create_subissue that listed its ticket's sub-issue and created an issue
	g := grantedGateway(t, io.Discard)
	run := g.grant(t, "", "create_subissue")
	if _, err := run.ListSubIssues(t.Context(), widgets, grantedIssue); err != nil {
		t.Fatal(err)
	}
	if _, err := run.CreateIssue(t.Context(), widgets, "Task", "Text"); err != nil {
		t.Fatal(err)
	}
	g.calls.Store(0)

	// When the run marks the listed sub-issue, which it did not create, blocked by the issue it created
	err := run.AddBlockedBy(t.Context(), widgets, listedSub, createdSubID)

	// Then the gateway refuses it, naming the sub-issue, and GitHub got nothing
	g.wantRefused(t, err, "issue #21")
}

func TestGateway_LetsARunCreateASubIssueBlockedByAListedOne(t *testing.T) {
	t.Parallel()

	// Given a run granted create_subissue that listed its ticket's sub-issue and created an issue
	g := grantedGateway(t, io.Discard)
	run := g.grant(t, "", "create_subissue")
	if _, err := run.ListSubIssues(t.Context(), widgets, grantedIssue); err != nil {
		t.Fatal(err)
	}
	if _, err := run.CreateIssue(t.Context(), widgets, "Task", "Text"); err != nil {
		t.Fatal(err)
	}
	g.calls.Store(0)

	// When the run marks the created issue blocked by the listed one and attaches it to its ticket
	blockErr := run.AddBlockedBy(t.Context(), widgets, createdSub, listedSubID)
	addErr := run.AddSubIssue(t.Context(), widgets, grantedIssue, createdSubID)

	// Then both reach GitHub
	if blockErr != nil || addErr != nil || g.calls.Load() != 2 {
		t.Errorf("AddBlockedBy = %v, AddSubIssue = %v with %d requests to GitHub, want nil, nil and 2", blockErr,
			addErr, g.calls.Load())
	}
}

func TestGateway_LetsARunWithReadPRReadTheFailedChecks(t *testing.T) {
	t.Parallel()

	// Given a run granted the read_pr tool
	g := grantedGateway(t, io.Discard)
	run := g.grant(t, "", "read_pr")

	// When the run reads the failed checks of abc
	_, err := run.FailedChecks(t.Context(), widgets, "abc")
	// Then the gateway carries it out with GitHub
	if err != nil {
		t.Fatalf("FailedChecks: %v", err)
	}
	if n := g.calls.Load(); n == 0 {
		t.Error("the stand-in GitHub got no request, want the failed checks read")
	}
}

func TestGateway_RefusesTheFailedChecksToARunWithoutReadPR(t *testing.T) {
	t.Parallel()

	// Given a run granted PR #5 with the comment tool alone
	g := grantedGateway(t, io.Discard)
	run := g.grant(t, "", "comment_pr")

	// When the run reads the failed checks of abc
	_, err := run.FailedChecks(t.Context(), widgets, "abc")

	// Then the gateway refuses it, naming read_pr, and GitHub got nothing
	g.wantRefused(t, err, "read_pr")
}

func TestGateway_RefusesAGitHubCallOnARepoOfARunWithNoRepo(t *testing.T) {
	t.Parallel()

	// Given a run of a work item with no repo, granted to read widgets, with the comment tool
	g := grantedGateway(t, io.Discard)
	if _, err := g.engine.GrantRun(t.Context(), factory.RunGrant{
		RunID: grantedRun, ReadRepos: []string{widgets}, Tools: []string{"comment_pr"},
	}); err != nil {
		t.Fatal(err)
	}

	// When the run comments on a PR of widgets
	err := g.engine.ForRun(grantedRun).CreateComment(t.Context(), widgets, grantedPR, "Looks good")

	// Then the gateway refuses it, saying the work item has no repo yet, and GitHub got nothing
	g.wantRefused(t, err, "no repo yet")
}

func TestGateway_LetsARunWithReadPRReadTheConversationComments(t *testing.T) {
	t.Parallel()

	// Given a run granted the read_pr tool
	g := grantedGateway(t, io.Discard)
	run := g.grant(t, "", "read_pr")

	// When the run reads the conversation comments of its PR
	comments, err := run.PullRequestComments(t.Context(), widgets, grantedPR)
	// Then the gateway answers GitHub's comment
	if err != nil {
		t.Fatalf("PullRequestComments: %v", err)
	}
	want := []github.IssueComment{{
		ID: 9, Author: "octo", Body: "Rename it", URL: "https://github.com/acme/widgets/pull/5#issuecomment-9",
		CreatedAt: "2026-12-01T11:00:00Z",
	}}
	if diff := cmp.Diff(want, comments); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

func TestGateway_RefusesTheConversationCommentsToARunWithoutReadPROrCommentPR(t *testing.T) {
	t.Parallel()

	// Given a run granted PR #5 with the review tool alone
	g := grantedGateway(t, io.Discard)
	run := g.grant(t, "", "review_pr")

	// When the run reads the conversation comments of its PR
	_, err := run.PullRequestComments(t.Context(), widgets, grantedPR)

	// Then the gateway refuses it, naming read_pr, and GitHub got nothing
	g.wantRefused(t, err, "read_pr")
}
