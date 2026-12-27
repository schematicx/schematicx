package run_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
)

// mergeGitHub is a fake GitHub for merge_pr: acme/widgets with default branch main, PR #5 as pull (404 when nil) and
// .factory/repo.yaml at each ref of files (404 at any other), with changed as the PR's changed files and reviews as its
// reviews. It answers the nth read of the head's check runs with the nth of checkRuns, the last one again once they
// run out, none when there are none, and the head's commit statuses with statuses. It answers the
// nth merge of PR #5 with the nth of merges, the last one again once they run out, and a merge when there are none;
// a merge leaves pull merged. It records each request's method, path and query, and each merge's body. A request for a
// path in hangs gets no answer until the client gives up on it, and one for a path in hangsAfterMerge does so once a
// merge was asked. A merge answered with a 5xx still merges pull when appliedBehind5xx is set. A merge is never
// answered when mergeLost is set: mergeApplied merges pull first, mergeClosed closes
// it without merging and mergeIgnored leaves it. Each update of PR #5's branch is recorded with its body. The nth is
// answered with the nth of updateReplies while they last; otherwise it is answered 202 and gives pull the new head
// upd<n>, mergeable and clean, with no check runs on it yet, a merge of the head before it and the base.
type mergeGitHub struct {
	mu               sync.Mutex
	hangs            map[string]bool
	hangsAfterMerge  map[string]bool
	mergeLost        lostMerge
	appliedBehind5xx bool
	pull             map[string]any
	files            map[string]string
	changed          []map[string]string
	reviews          []map[string]any
	// reviewsAtMerge, when set, replace reviews once a merge is answered as merged.
	reviewsAtMerge []map[string]any
	merges         []mergeReply
	// afterRefusal are the fields of PR #5 that a refused merge sets.
	afterRefusal map[string]any
	// checkRuns and statuses are GitHub's check runs and commit statuses as its JSON has them.
	checkRuns  [][]map[string]any
	statuses   []map[string]any
	checkReads int
	// checksDown answers a check runs read with a 500.
	checksDown bool
	requests   []string
	puts       []map[string]string
	// updates are the bodies of the updates of PR #5's branch, in order.
	updates       []map[string]string
	updateReplies []updateReply
	// threads is the GraphQL answer to a review-threads read, one with no threads when "", and a 500 when threadsDown.
	threads     string
	threadsDown bool
	// threadPages, when set, answers the review-threads reads over its pages instead of threads.
	threadPages *threadPages
	// reviewsDown answers a reviews read with a 500.
	reviewsDown bool
	// comments are the bodies of the comments posted on PR #5, in order.
	comments []string
	// parents are the parents of the commits GitHub's updates and test merges made, by sha; any other commit has one
	// parent. A commit with two parents has the tree mergeTree of them unless trees names another.
	parents map[string][]string
	trees   map[string]string
	// baseTip is the base branch's tip, which test merges and updates merge; the PR's base.sha when "".
	baseTip string
}

// mergeTree is the tree the fake GitHub gives a clean merge of parents, in either order.
func mergeTree(parents []string) string {
	return "tree-of-" + strings.Join(slices.Sorted(slices.Values(parents)), "+")
}

// lostMerge is how a merge request that gets no answer ends on GitHub.
type lostMerge int

const (
	mergeAnswered lostMerge = iota
	mergeApplied
	mergeClosed
	mergeIgnored
)

// updateReply is GitHub's answer to an update of PR #5's branch, its status and message, with pushed, when set, the
// head a push moved the PR to before the update arrived, which conflicts with the base when conflicts is set. A zero
// status is the update answered 202 as usual.
type updateReply struct {
	status    int
	message   string
	pushed    string
	conflicts bool
}

// mergeReply is GitHub's answer to a merge: its status and message.
type mergeReply struct {
	status  int
	message string
}

func (g *mergeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.requests = append(g.requests, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
	hang := g.hangs[r.URL.Path] || (len(g.puts) > 0 && g.hangsAfterMerge[r.URL.Path])
	if r.URL.Path == "/repos/acme/widgets/pulls/5/merge" && g.mergeLost != mergeAnswered {
		// The server notices the client giving up only once the request body has been read.
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		g.puts = append(g.puts, body)
		if g.mergeLost == mergeApplied && g.pull != nil {
			g.pull["state"], g.pull["merged_at"] = "closed", "2026-12-01T10:00:00Z"
		}
		if g.mergeLost == mergeClosed && g.pull != nil {
			g.pull["state"] = "closed"
		}
		hang = true
	}
	g.mu.Unlock()
	if hang {
		// The server notices the client giving up only once the request body has been read.
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if r.URL.Path == "/repos/acme/widgets/commits/"+g.headSHA()+"/check-runs" {
		g.serveCheckRuns(w)
		return
	}
	if r.URL.Path == "/repos/acme/widgets/commits/"+g.headSHA()+"/status" {
		_ = json.NewEncoder(w).Encode(map[string]any{"state": "success", "statuses": append([]map[string]any{}, g.statuses...)})
		return
	}
	if strings.HasPrefix(r.URL.Path, "/repos/acme/widgets/compare/"+readPRBase+"...") {
		_, _ = w.Write([]byte(readPRDiff))
		return
	}
	if sha, ok := strings.CutPrefix(r.URL.Path, "/repos/acme/widgets/git/commits/"); ok {
		parents, made := g.parents[sha]
		tree := "tree-of-" + sha
		if made {
			tree = mergeTree(parents)
		} else {
			parents = []string{"parent-of-" + sha}
		}
		if t, ok := g.trees[sha]; ok {
			tree = t
		}
		wire := []map[string]string{}
		for _, p := range parents {
			wire = append(wire, map[string]string{"sha": p})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"parents": wire, "tree": map[string]string{"sha": tree}})
		return
	}
	switch r.URL.Path {
	case "/repos/acme/widgets/pulls/5/merge":
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		g.puts = append(g.puts, body)
		reply := mergeReply{http.StatusOK, "Pull Request successfully merged"}
		if len(g.merges) > 0 {
			reply = g.merges[min(len(g.puts), len(g.merges))-1]
		}
		if (reply.status == http.StatusOK || g.appliedBehind5xx && reply.status >= 500) && g.pull != nil {
			g.pull["state"], g.pull["merged_at"] = "closed", "2026-12-01T10:00:00Z"
		}
		if reply.status != http.StatusOK {
			maps.Copy(g.pull, g.afterRefusal)
		}
		if reply.status == http.StatusOK && g.reviewsAtMerge != nil {
			g.reviews = g.reviewsAtMerge
		}
		w.WriteHeader(reply.status)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"merged": reply.status == http.StatusOK, "message": reply.message, "sha": "merged1",
		})
		return
	case "/repos/acme/widgets/pulls/5/update-branch":
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		g.updates = append(g.updates, body)
		if n := len(g.updates); n <= len(g.updateReplies) && g.updateReplies[n-1].status != 0 {
			reply := g.updateReplies[n-1]
			if reply.pushed != "" && g.pull != nil {
				g.pull["head"] = map[string]any{"sha": reply.pushed, "ref": branch}
				g.checkRuns, g.checkReads = nil, 0
			}
			if reply.conflicts && g.pull != nil {
				g.pull["mergeable"], g.pull["mergeable_state"] = false, "dirty"
			}
			w.WriteHeader(reply.status)
			_ = json.NewEncoder(w).Encode(map[string]any{"message": reply.message})
			return
		}
		if g.pull != nil {
			made := fmt.Sprintf("upd%d", len(g.updates))
			if g.parents == nil {
				g.parents = map[string][]string{}
			}
			g.parents[made] = []string{g.headSHA(), g.tipSHA()}
			g.pull["head"] = map[string]any{"sha": made, "ref": branch}
			g.pull["mergeable"], g.pull["mergeable_state"] = true, "clean"
		}
		g.checkRuns, g.checkReads = nil, 0
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"message":"Updating pull request branch.","url":"https://github.com/acme/widgets/pull/5"}`))
		return
	case "/graphql":
		if g.threadsDown {
			http.Error(w, `{"message":"Server Error"}`, http.StatusInternalServerError)
			return
		}
		if g.threadPages != nil {
			g.threadPages.serve(w, r)
			return
		}
		threads := g.threads
		if threads == "" {
			threads = noThreads
		}
		_, _ = w.Write([]byte(threads))
		return
	case "/repos/acme/widgets/pulls/5/reviews":
		if g.reviewsDown {
			http.Error(w, `{"message":"Server Error"}`, http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(append([]map[string]any{}, g.reviews...))
		return
	case "/repos/acme/widgets/issues/5/comments":
		if r.Method == http.MethodPost {
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			g.comments = append(g.comments, body["body"])
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":1}`))
			return
		}
	case "/repos/acme/widgets/pulls/5/files":
		_ = json.NewEncoder(w).Encode(append([]map[string]string{}, g.changed...))
		return
	case "/repos/acme/widgets":
		_, _ = w.Write([]byte(`{"full_name":"acme/widgets","default_branch":"main"}`))
		return
	case "/repos/acme/widgets/pulls/5":
		if g.pull != nil {
			_ = json.NewEncoder(w).Encode(g.withTestMerge())
			return
		}
	case "/repos/acme/widgets/contents/.factory/repo.yaml":
		if content, ok := g.files[r.URL.Query().Get("ref")]; ok {
			_, _ = w.Write([]byte(content))
			return
		}
	}
	http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
}

func (g *mergeGitHub) setPull(pull map[string]any) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pull = pull
}

func (g *mergeGitHub) setReviews(reviews ...map[string]any) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.reviews = reviews
}

func (g *mergeGitHub) setThreadPages(pages threadPages) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.threadPages = &pages
}

func (g *mergeGitHub) setThreads(threads string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.threads = threads
}

// noThreads is a GraphQL answer of a PR without review threads.
const noThreads = `{"data":{"repository":{"pullRequest":{"reviewThreads":{"pageInfo":{"hasNextPage":false},"nodes":[]}}}}}`

func (g *mergeGitHub) mergesAsked() []map[string]string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]map[string]string(nil), g.puts...)
}

func (g *mergeGitHub) updatesAsked() []map[string]string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]map[string]string(nil), g.updates...)
}

// setCheckRuns makes runs the answers to the next reads of the head's check runs, as checkRuns is.
func (g *mergeGitHub) setCheckRuns(runs ...[]map[string]any) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.checkRuns, g.checkReads = runs, 0
}

// setCommit gives commit sha the parents and tree GitHub answers for it.
func (g *mergeGitHub) setCommit(sha string, parents []string, tree string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.parents == nil {
		g.parents = map[string][]string{}
	}
	if g.trees == nil {
		g.trees = map[string]string{}
	}
	g.parents[sha], g.trees[sha] = parents, tree
}

func (g *mergeGitHub) parentsOf(sha string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.parents[sha])
}

// setPullField sets PR #5's field key to value.
func (g *mergeGitHub) setPullField(key string, value any) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pull[key] = value
}

func (g *mergeGitHub) commentsPosted() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.comments...)
}

func (g *mergeGitHub) checkRunReads() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.checkReads
}

// setBaseTip moves the base branch's tip to sha without changing the PR's base.sha.
func (g *mergeGitHub) setBaseTip(sha string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.baseTip = sha
}

// withTestMerge is pull with GitHub's test merge of its head with the base branch's tip, recorded as a commit whose parents are the
// base and the head, unless pull names its own; g.mu is held.
func (g *mergeGitHub) withTestMerge() map[string]any {
	if _, ok := g.pull["merge_commit_sha"]; ok {
		return g.pull
	}
	baseSHA := g.tipSHA()
	if baseSHA == "" {
		return g.pull
	}
	sha := "test-" + g.headSHA() + "-" + baseSHA
	if g.parents == nil {
		g.parents = map[string][]string{}
	}
	g.parents[sha] = []string{baseSHA, g.headSHA()}
	pull := maps.Clone(g.pull)
	pull["merge_commit_sha"] = sha
	return pull
}

// tipSHA is the base branch's tip: baseTip, else the PR's base.sha; g.mu is held.
func (g *mergeGitHub) tipSHA() string {
	if g.baseTip != "" {
		return g.baseTip
	}
	base, _ := g.pull["base"].(map[string]any)
	sha, _ := base["sha"].(string)
	return sha
}

// headSHA is the sha of pull's head, "" when there is none; g.mu is held.
func (g *mergeGitHub) headSHA() string {
	head, _ := g.pull["head"].(map[string]any)
	sha, _ := head["sha"].(string)
	return sha
}

// serveCheckRuns answers a read of the head's check runs; g.mu is held.
func (g *mergeGitHub) serveCheckRuns(w http.ResponseWriter) {
	if g.checksDown {
		http.Error(w, `{"message":"Server Error"}`, http.StatusInternalServerError)
		return
	}
	g.checkReads++
	runs := []map[string]any{}
	if len(g.checkRuns) > 0 {
		runs = g.checkRuns[min(g.checkReads, len(g.checkRuns))-1]
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"total_count": len(runs), "check_runs": runs})
}

func (g *mergeGitHub) recorded() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.requests...)
}

// mergePull is PR #5 of acme/widgets on headRef in state, merged when merged is set, otherwise free to merge.
func mergePull(headRef, state string, merged bool) map[string]any {
	pr := ghPull(5, state, merged)
	pr["head"] = map[string]any{"sha": "abc", "ref": headRef}
	pr["base"] = map[string]any{"sha": readPRBase}
	pr["draft"] = false
	pr["mergeable"] = true
	pr["mergeable_state"] = "clean"
	return pr
}

// mergePRFixture is a fixture whose implement station lists merge_pr, reading gh, with mayMerge as the server's
// may_merge.
func mergePRFixture(t *testing.T, gh *mergeGitHub, mayMerge ...string) fixture {
	t.Helper()
	return withMergePR(t, newFixture(t, ""), gh, mayMerge...)
}

// mergeConditions are the conditions the examples put on a merge station's exit to end.
func mergeConditions() map[string]*definition.Requires {
	return map[string]*definition.Requires{"": {Passed: []string{"review"}, ThreadsAnswered: true, ChecksPassed: true}}
}

// withMergePR is f with its implement station listing merge_pr, its exit to end requiring mergeConditions, reading gh,
// with mayMerge as the server's may_merge.
func withMergePR(t *testing.T, f fixture, gh *mergeGitHub, mayMerge ...string) fixture {
	t.Helper()
	station := &f.runner.Definition.Current().Factories[0].Stations[0]
	station.Tools = append(station.Tools, definition.Tool{Name: "merge_pr"})
	station.Next.Requires = mergeConditions()
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.runner.Pulls = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	f.runner.MayMerge = mayMerge
	f.runner.Trust = github.NewTrust("factory-bot", nil)
	return f
}

// callMergePR starts a run of G-1 whose work item holds PR prNumber (none when 0) and answers what merge_pr answers
// to args through the run's tools.
func callMergePR(t *testing.T, f fixture, prNumber int, args string) run.ToolResult {
	t.Helper()
	issue, err := run.NewEntry(run.KindIssue, run.IssueData{Title: "Label the button"}, now)
	if err != nil {
		t.Fatal(err)
	}
	runID, _, err := f.store.StartRun(t.Context(), "G", 1, now.Add(-time.Minute), issue)
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if prNumber != 0 {
		if err := f.store.SetPullRequest(t.Context(), runID, prNumber, "https://github.com/acme/widgets/pull/5"); err != nil {
			t.Fatal(err)
		}
	}
	const token = "merge-token"
	sum := sha256.Sum256([]byte(token))
	if err := f.store.SetRunMCPTokenHash(t.Context(), runID, hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	tools, ok, err := f.runner.MCPTools(t.Context(), token)
	if err != nil || !ok {
		t.Fatalf("MCPTools = %t, %v; want the run's tools", ok, err)
	}
	answer, err := tools.Call(t.Context(), "merge_pr", json.RawMessage(args))
	if err != nil {
		t.Fatalf("Call merge_pr: %v", err)
	}
	return answer
}

const factoryMerges = "merge: factory\n"

func TestMergePR_RefusesWhatItMustNotMerge(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		pull     map[string]any
		prNumber int
		args     string
		want     string
	}{
		{
			name: "an argument", pull: mergePull(branch, "open", false), prNumber: 5, args: `{"number":7}`,
			want: "merge_pr takes no arguments: it merges this work item's own pull request and no other. " +
				"Do not work around this.",
		},
		{
			name: "no stored PR", pull: mergePull(branch, "open", false), args: "{}",
			want: "the work item has no pull request, so there is nothing to merge. Do not work around this.",
		},
		{
			name: "a PR GitHub does not have", prNumber: 5, args: "{}",
			want: "pull request #5 does not exist. Do not work around this.",
		},
		{
			name: "a PR on another work item's branch", pull: mergePull("schematicx/G-12-other", "open", false),
			prNumber: 5, args: "{}",
			want: "pull request #5 is on branch schematicx/G-12-other, not this work item's branch; the factory " +
				"merges only the work item's own pull request. Do not work around this.",
		},
		{
			name: "a PR on a spawn's branch", pull: mergePull("schematicx/G-1-spawn-implement-1", "open", false),
			prNumber: 5, args: "{}",
			want: "pull request #5 is on branch schematicx/G-1-spawn-implement-1, not this work item's branch; the " +
				"factory merges only the work item's own pull request. Do not work around this.",
		},
		{
			name: "a PR closed without merging", pull: mergePull(branch, "closed", false), prNumber: 5, args: "{}",
			want: "pull request #5 was closed without merging, so a person has to decide what happens to the work " +
				"item. Do not work around this.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given a repo the factory may merge, whose default branch says merge: factory, and the case's PR
			gh := &mergeGitHub{pull: tt.pull, files: map[string]string{"main": factoryMerges}}
			f := mergePRFixture(t, gh, "acme/widgets")

			// When the agent calls merge_pr with the case's arguments
			answer := callMergePR(t, f, tt.prNumber, tt.args)

			// Then it is refused with the case's reason
			if !answer.IsError || answer.Text != tt.want {
				t.Errorf("answer = %+v, want the error %q", answer, tt.want)
			}
		})
	}
}

func TestMergePR_AnswersAnAlreadyMergedPRWithFinish(t *testing.T) {
	t.Parallel()

	// Given the work item's PR #5, already merged
	f := mergePRFixture(t, &mergeGitHub{pull: mergePull(branch, "closed", true)}, "acme/widgets")

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then the answer tells it to finish, not as an error
	if answer.IsError || answer.Text != "Pull request #5 is already merged. Now call finish." {
		t.Errorf("answer = %+v, want the already-merged answer", answer)
	}
}

func TestMergePR_LeavesTheMergeToAPersonWhenTheServerOrTheRepoSaysSo(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		mayMerge []string
		files    map[string]string
		why      string
	}{
		{
			name: "repo missing from may_merge", files: map[string]string{"main": factoryMerges},
			why: "the server's may_merge does not list acme/widgets",
		},
		{
			name: "default branch says merge: person", mayMerge: []string{"Acme/Widgets"},
			files: map[string]string{"main": "merge: person\n"},
			why:   "the .factory/repo.yaml of acme/widgets on main says merge: person",
		},
		{
			name: "default branch has no repo.yaml", mayMerge: []string{"acme/widgets"},
			why: "acme/widgets has no .factory/repo.yaml on main to say merge: factory",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given the work item's open PR #5 and the case's may_merge and repo.yaml
			gh := &mergeGitHub{pull: mergePull(branch, "open", false), files: tt.files}
			f := mergePRFixture(t, gh, tt.mayMerge...)

			// When the agent calls merge_pr
			answer := callMergePR(t, f, 5, "{}")

			// Then the answer, not an error, says a person merges and why
			want := "Not merged: " + tt.why + ", so a person merges pull request #5 on GitHub. Do not call merge_pr " +
				"again. Call finish with a summary that asks the person to merge PR #5."
			if answer.IsError || answer.Text != want {
				t.Errorf("answer = %+v, want %q", answer, want)
			}
		})
	}
}

func TestMergePR_ReadsTheRepoSettingsFromTheDefaultBranchNotThePRsBranch(t *testing.T) {
	t.Parallel()

	for name, mainFile := range map[string]*string{"says merge: person": new("merge: person\n"), "has none": nil} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given a repo in may_merge whose PR branch carries merge: factory while the default branch's repo.yaml
			// says merge: person or is missing
			files := map[string]string{branch: factoryMerges}
			if mainFile != nil {
				files["main"] = *mainFile
			}
			gh := &mergeGitHub{pull: mergePull(branch, "open", false), files: files}
			f := mergePRFixture(t, gh, "acme/widgets")

			// When the agent calls merge_pr
			answer := callMergePR(t, f, 5, "{}")

			// Then a person merges, and GitHub was never asked for the file at the PR's branch
			if answer.IsError || !strings.HasPrefix(answer.Text, "Not merged: ") {
				t.Errorf("answer = %+v, want that a person merges", answer)
			}
			for _, request := range gh.recorded() {
				if strings.Contains(request, "/contents/") && !strings.HasSuffix(request, "?ref=main") {
					t.Errorf("request %s reads contents at a ref other than main", request)
				}
			}
		})
	}
}

func TestMergePR_GetsPastThePolicyCheckWhenTheServerAndTheRepoLetTheFactoryMerge(t *testing.T) {
	t.Parallel()

	// Given a repo in may_merge whose default branch says merge: factory with no review, and the work item's open PR
	// #5, never reviewed, at a station whose exit to end requires that review passed
	gh := &mergeGitHub{pull: mergePull(branch, "open", false), files: map[string]string{"main": mergesWithoutReview}}
	f := mergePRFixture(t, gh, "acme/widgets")

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then it is refused by the exit's condition that review passed, past the policy check
	if !answer.IsError || !strings.HasPrefix(answer.Text, "review has not finished a review") {
		t.Errorf("answer = %+v, want the refusal for the review condition", answer)
	}
}

func TestMergePR_RefusesWhenTheRepoSettingsAreInvalid(t *testing.T) {
	t.Parallel()

	// Given a repo in may_merge whose default branch's repo.yaml has an unknown setting
	gh := &mergeGitHub{pull: mergePull(branch, "open", false), files: map[string]string{"main": "automerge: true\n"}}
	f := mergePRFixture(t, gh, "acme/widgets")

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then it is refused saying the settings cannot be read, naming the repo, the file and the problem
	want := "the repository settings cannot be read, so nothing is merged: acme/widgets .factory/repo.yaml: " +
		"unknown setting automerge (known: check, merge, review, review_request). Do not work around this."
	if !answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
}

// repoYAMLHold is the answer merge_pr gives when PR #5 changes .factory/repo.yaml.
const repoYAMLHold = "pull request #5 changes .factory/repo.yaml, so a PR cannot widen its own powers; a person merges " +
	"it on GitHub. The run is over and the work item waits for the merge: end your turn without another tool call. " +
	"Do not work around this."

// mergeRunOnce runs G-1's agent with PR #5 at implement, which lists merge_pr and leads to end, in a repo the factory
// may merge, and answers what merge_pr answered it.
func mergeRunOnce(t *testing.T, f fixture) toolAnswer {
	t.Helper()
	setPR(t, f, 5)
	out := filepath.Join(t.TempDir(), "answer.json")
	scriptedClaude(t, f.runner, "tool merge_pr '{}' '"+out+"'")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	return readToolAnswer(t, out)
}

func TestMergePR_HoldsAPRThatChangesRepoYAMLUntilAPersonMergesIt(t *testing.T) {
	t.Parallel()

	tests := map[string]map[string]string{
		"edited":             {"filename": ".factory/repo.yaml", "status": "modified"},
		"renamed away from":  {"filename": ".factory/old.yaml", "previous_filename": ".factory/repo.yaml"},
		"renamed into place": {"filename": ".factory/repo.yaml", "previous_filename": ".factory/old.yaml"},
	}
	for name, file := range tests {
		t.Run(name, func(t *testing.T) {
			// Given a repo the factory may merge and the work item's open PR #5, whose files include repo.yaml
			gh := &mergeGitHub{
				pull: mergePull(branch, "open", false), files: map[string]string{"main": factoryMerges},
				changed: []map[string]string{{"filename": "main.go"}, file},
			}
			f := mergePRFixture(t, gh, "acme/widgets")

			// When the agent calls merge_pr and ends its turn
			answer := mergeRunOnce(t, f)

			// Then the answer says a person merges, the run ended done toward end and G-1 is held for pr_merged, with
			// no merge asked of GitHub
			if !answer.IsError || answer.Content[0].Text != repoYAMLHold {
				t.Errorf("answer = %+v, want the error %q", answer, repoYAMLHold)
			}
			want := []visit{{Station: "implement", Number: 1, Status: run.Done, Next: run.End}}
			if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
				t.Errorf("runs (-want +got):\n%s", diff)
			}
			if d := detail(t, f.store); d.WaitFor != run.WaitPRMerged {
				t.Errorf("G-1 waits for %q, want pr_merged", d.WaitFor)
			}
			for _, request := range gh.recorded() {
				if !strings.HasPrefix(request, http.MethodGet+" ") {
					t.Errorf("request %s, want only reads", request)
				}
			}
		})
	}
}

func TestCheckWaits_MovesAPRHeldForRepoYAMLToEndOnceAPersonMergesIt(t *testing.T) {
	t.Parallel()

	// Given G-1 held at implement because its PR #5 changes repo.yaml, and the PR then merged by a person
	gh := &mergeGitHub{
		pull: mergePull(branch, "open", false), files: map[string]string{"main": factoryMerges},
		changed: []map[string]string{{"filename": ".factory/repo.yaml"}},
	}
	f := mergePRFixture(t, gh, "acme/widgets")
	mergeRunOnce(t, f)
	gh.setPull(mergePull(branch, "closed", true))

	// When the runner checks the waits
	checkWaits(t, f.runner)

	// Then G-1 waits no longer, its run is done and its last entry is the merged event
	d := detail(t, f.store)
	if d.WaitFor != "" || d.Run == nil || d.Run.Status != run.Done {
		t.Errorf("G-1 waits for %q with run %+v, want no wait and a done run", d.WaitFor, d.Run)
	}
	if last := d.Entries[len(d.Entries)-1]; last.Kind != run.KindEvent ||
		!strings.Contains(string(last.Data), `"`+run.EventMerged+`"`) {
		t.Errorf("last entry = %s %s, want the merged event", last.Kind, last.Data)
	}
}

func TestMergePR_HoldsAPRWhoseFilesGitHubListsOnlyInPart(t *testing.T) {
	t.Parallel()

	// Given a repo the factory may merge and the work item's open PR #5, which changes 3,001 files of which GitHub
	// lists one that leaves repo.yaml alone
	pull := mergePull(branch, "open", false)
	pull["changed_files"] = 3001
	gh := &mergeGitHub{
		pull: pull, files: map[string]string{"main": factoryMerges},
		changed: []map[string]string{{"filename": "main.go"}},
	}
	f := mergePRFixture(t, gh, "acme/widgets")

	// When the agent calls merge_pr and ends its turn
	answer := mergeRunOnce(t, f)

	// Then the answer says a person merges, G-1 is held for pr_merged and no merge was asked of GitHub
	const want = "pull request #5 changes 3001 files but GitHub lists only 1, so it cannot be known whether it " +
		"changes .factory/repo.yaml; a person merges it on GitHub. The run is over and the work item waits for the " +
		"merge: end your turn without another tool call. Do not work around this."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	if d := detail(t, f.store); d.WaitFor != run.WaitPRMerged {
		t.Errorf("G-1 waits for %q, want pr_merged", d.WaitFor)
	}
	if puts := gh.mergesAsked(); len(puts) != 0 {
		t.Errorf("merges asked = %v, want none", puts)
	}
}

func TestMergePR_HoldsAPRThatChangesRepoYAMLAtAStationWhoseOneOutcomeLeadsElsewhereAndReleasesIt(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		outcomes  map[string]string
		wantNext  string
		wantAfter string
	}{
		"its sole outcome":            {map[string]string{"merged": "verify"}, "verify", "verify"},
		"itself, with no exit to end": {map[string]string{"merged": "verify", "fixed": "docs"}, "implement", "implement"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			// Given a repo the factory may merge, the work item's open PR #5 changing repo.yaml, and implement leading
			// by outcome to stations other than end
			gh := &mergeGitHub{
				pull: mergePull(branch, "open", false), files: map[string]string{"main": factoryMerges},
				changed: []map[string]string{{"filename": ".factory/repo.yaml"}},
			}
			f := mergePRFixture(t, gh, "acme/widgets")
			factory := &f.runner.Definition.Current().Factories[0]
			factory.Stations[0].Next = definition.Next{Outcomes: tt.outcomes}
			factory.Stations = append(factory.Stations,
				definition.Station{Name: "verify", Prompt: "Verify.", Next: to(run.End)},
				definition.Station{Name: "docs", Prompt: "Docs.", Next: to(run.End)})

			// When the agent calls merge_pr and ends its turn, and a person then merges the PR before the waits are
			// checked
			answer := mergeRunOnce(t, f)
			d := detail(t, f.store)
			gh.setPull(mergePull(branch, "closed", true))
			checkWaits(t, f.runner)

			// Then the run was held for pr_merged toward the expected station, and the merge moved G-1 there
			if !answer.IsError || answer.Content[0].Text != repoYAMLHold {
				t.Errorf("answer = %+v, want the error %q", answer, repoYAMLHold)
			}
			visits := visitsOf(t, f, 1)
			if d.WaitFor != run.WaitPRMerged || visits[0].Next != tt.wantNext {
				t.Errorf("G-1 waited for %q with first run %+v, want pr_merged toward %s", d.WaitFor, visits[0], tt.wantNext)
			}
			if after := detail(t, f.store); after.WaitFor != "" || after.Item.Station != tt.wantAfter {
				t.Errorf("after the merge G-1 at %q waiting for %q, want at %s with no wait", after.Item.Station,
					after.WaitFor, tt.wantAfter)
			}
		})
	}
}

func TestMergePR_DoesNotHoldAPRWhoseFilesLeaveRepoYAMLAlone(t *testing.T) {
	t.Parallel()

	// Given a repo the factory may merge and the work item's open PR #5, which changes other files only
	gh := &mergeGitHub{
		pull: mergePull(branch, "open", false), files: map[string]string{"main": factoryMerges},
		changed: []map[string]string{{"filename": "main.go"}, {"filename": ".factory/other.yaml"}},
	}
	f := mergePRFixture(t, gh, "acme/widgets")

	// When the agent calls merge_pr and ends its turn
	answer := mergeRunOnce(t, f)

	// Then the answer is not the hold, and G-1 is not held for a person to merge it
	if answer.Content[0].Text == repoYAMLHold {
		t.Errorf("answer = %+v, want no hold", answer)
	}
	if d := detail(t, f.store); d.WaitFor == run.WaitPRMerged {
		t.Errorf("G-1 waits for %q, want no wait for a hand merge", d.WaitFor)
	}
}

// Recreates MergeReadinessTest of the old engine at 723c29a5.
func TestMergePR_RefusesAPRGitHubCannotMergeNowWithTheReason(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(pr map[string]any)
		reason string
	}{
		{"still a draft", func(pr map[string]any) { pr["draft"] = true }, "it is still a draft"},
		{
			"not mergeable", func(pr map[string]any) { pr["mergeable"], pr["mergeable_state"] = false, "unknown" },
			"it has conflicts with its base",
		},
		{
			"dirty", func(pr map[string]any) { pr["mergeable"], pr["mergeable_state"] = nil, "dirty" },
			"it has conflicts with its base",
		},
		{
			"no head commit", func(pr map[string]any) { pr["head"] = map[string]any{"sha": "", "ref": branch} },
			"GitHub gave no head commit to pin the merge to",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given a repo the factory may merge and the work item's open PR #5 in the case's state
			pull := mergePull(branch, "open", false)
			tt.change(pull)
			gh := &mergeGitHub{pull: pull, files: map[string]string{"main": factoryMerges}}
			f := mergePRFixture(t, gh, "acme/widgets")

			// When the agent calls merge_pr
			answer := callMergePR(t, f, 5, "{}")

			// Then it is refused with the case's reason
			want := "pull request #5 cannot be merged now: " + tt.reason + ". Do not work around this."
			if !answer.IsError || answer.Text != want {
				t.Errorf("answer = %+v, want the error %q", answer, want)
			}
		})
	}
}

func TestMergePR_TellsTheSubscribersOfEveryWorkItemThatTheWorkItemChanged(t *testing.T) {
	t.Parallel()

	// Given the work item's PR #5, already merged, and a watch on every work item
	f := mergePRFixture(t, &mergeGitHub{pull: mergePull(branch, "closed", true)}, "acme/widgets")
	changes := watchChanges(f.runner)

	// When the agent calls merge_pr, which records the PR's title and size
	callMergePR(t, f, 5, "{}")

	// Then G-1 was told as changed once
	if diff := cmp.Diff([]string{"G-1"}, changes()); diff != "" {
		t.Errorf("changed work items (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_TellsTheSubscribersOfEveryWorkItemThatAHeldWorkItemsPRChanged(t *testing.T) {
	t.Parallel()

	// Given G-1 held at implement because its PR #5 changes repo.yaml, and a watch on every work item
	gh := &mergeGitHub{
		pull: mergePull(branch, "open", false), files: map[string]string{"main": factoryMerges},
		changed: []map[string]string{{"filename": ".factory/repo.yaml"}},
	}
	f := mergePRFixture(t, gh, "acme/widgets")
	mergeRunOnce(t, f)
	changes := watchChanges(f.runner)

	// When the runner checks the waits, reading PR #5 still open
	checkWaits(t, f.runner)

	// Then G-1 was told as changed once, for its PR's title and size
	if diff := cmp.Diff([]string{"G-1"}, changes()); diff != "" {
		t.Errorf("changed work items (-want +got):\n%s", diff)
	}
}
