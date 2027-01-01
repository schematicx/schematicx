package engine_test

import (
	"database/sql"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/examples"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// jiraPRFixture is prFixture for a G-1 from Jira ticket ABC-12, whose title and text hold words found nowhere else.
func jiraPRFixture(t *testing.T, gh http.Handler) fixture {
	t.Helper()
	item := issueItem(7, "Move the walrus ledger to the vault.")
	item.Ticket = &factory.Ticket{Tracker: "jira", Key: "ABC-12", TrackerID: "10012", State: factory.InProgress}
	item.Title = "Rotate the zebra keys"
	f := newFixtureForItem(t, "", item, nil)
	station := &f.engine.Definition.Current().Factories[0].Stations[0]
	station.Tools = append(station.Tools, factory.Tool{Name: "open_pr"})
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.engine.Pulls = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	return f
}

func TestOpenPR_NamesTheJiraKeyAndKeepsTheTicketsTextOffGitHub(t *testing.T) {
	tests := []struct {
		name, script, wantBody string
	}{
		{name: "with claude's summary", script: "echo Moves the ledger.", wantBody: "Moves the ledger.\n\nTicket: ABC-12"},
		{name: "with the fallback body", script: "exit 1", wantBody: "This PR implements its work item.\n\nTicket: ABC-12"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 from Jira ticket ABC-12 at a station listing open_pr, and the case's PR summary claude
			gh := &pullsGitHub{}
			f := jiraPRFixture(t, gh)
			fakePRSummary(t, tt.script)

			// When the agent commits a file and calls open_pr
			openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

			// Then the PR's title is the key, its body names the key, and the pushed branch is named after the key,
			// with none of the ticket's words on GitHub
			posts := gh.posts()
			if len(posts) != 1 {
				t.Fatalf("POSTs = %+v, want one", posts)
			}
			var body map[string]string
			if err := json.Unmarshal([]byte(posts[0].Body), &body); err != nil {
				t.Fatalf("POST body %q: %v", posts[0].Body, err)
			}
			if body["title"] != "ABC-12" || body["body"] != tt.wantBody || body["head"] != "schematicx/G-1-abc-12" {
				t.Errorf("POST body = %v, want title ABC-12, body %q and head schematicx/G-1-abc-12", body, tt.wantBody)
			}
			branches := gitIn(t, f.origin, "for-each-ref", "--format=%(refname)", "refs/heads/")
			if !strings.Contains(branches, "refs/heads/schematicx/G-1-abc-12\n") {
				t.Errorf("origin's branches = %q, want schematicx/G-1-abc-12", branches)
			}
			for _, word := range []string{"zebra", "Rotate", "walrus", "ledger to the vault"} {
				if strings.Contains(posts[0].Body, word) || strings.Contains(branches, strings.ToLower(word)) {
					t.Errorf("%q reached GitHub: POST %s, branches %q", word, posts[0].Body, branches)
				}
			}
		})
	}
}

func TestOpenPR_SummaryPromptOfAJiraTicketHoldsOnlyTheDiff(t *testing.T) {
	// Given G-1 from Jira ticket ABC-12 and a claude that saves the summary prompt it gets
	gh := &pullsGitHub{}
	f := jiraPRFixture(t, gh)
	prompt := filepath.Join(t.TempDir(), "prompt")
	fakePRSummary(t, `cat > '`+prompt+`'; echo Summary.`)

	// When the agent commits made.txt and calls open_pr
	openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

	// Then the prompt holds the diff of made.txt but no issue title, issue body or words of the ticket
	got := readFileTrimmed(t, prompt)
	if !strings.Contains(got, "<diff>\ndiff --git a/made.txt b/made.txt") {
		t.Errorf("summary prompt = %q, want the diff of made.txt", got)
	}
	for _, part := range []string{"<issue_title>", "<issue_body>", "zebra", "walrus"} {
		if strings.Contains(got, part) {
			t.Errorf("summary prompt = %q, want no %q", got, part)
		}
	}
}

func TestOpenPR_FullExamplesSummaryOfAJiraTicketNamesItsKeyOnlyThroughTheEngine(t *testing.T) {
	// Given G-1 from Jira ticket ABC-12 under the full example's pr-summary.md, and a claude that saves the summary
	// prompt it gets and writes a summary without the key
	gh := &pullsGitHub{}
	f := jiraPRFixture(t, gh)
	text, err := fs.ReadFile(examples.FS, "full/factories/full/pr-summary.md")
	if err != nil {
		t.Fatal(err)
	}
	f.engine.Definition.Current().Factories[0].PRSummary = string(text)
	prompt := filepath.Join(t.TempDir(), "prompt")
	fakePRSummary(t, `cat > '`+prompt+`'; echo Summary.`)

	// When the agent commits made.txt and calls open_pr
	openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

	// Then the prompt names ABC-12 and neither asks for a ticket line nor names #7, and the body names ABC-12 once
	got := readFileTrimmed(t, prompt)
	if !strings.Contains(got, "ABC-12") {
		t.Errorf("summary prompt = %q, want ABC-12", got)
	}
	for _, part := range []string{"#<number>", "**Ticket:**", "#7"} {
		if strings.Contains(got, part) {
			t.Errorf("summary prompt = %q, want no %q", got, part)
		}
	}
	if body := postedPRBody(t, gh); strings.Count(body, "ABC-12") != 1 {
		t.Errorf("PR body = %q, want ABC-12 exactly once", body)
	}
}

func TestOpenPR_RefusesAnUnpublishedBranchNamedAfterAJiraTicketsTitleUntilItIsRenamedAndRetried(t *testing.T) {
	// Given G-1 from Jira ticket ABC-12, whose earlier run on an older version left a local branch named after the title
	gh := &pullsGitHub{}
	f := jiraPRFixture(t, gh)
	fakePRSummary(t, "echo Summary.")
	const old, renamed = "schematicx/G-1-rotate-the-zebra-keys", "schematicx/G-1-abc-12"
	gitIn(t, f.clone, "branch", old, "origin/main")
	db, err := sql.Open("sqlite", rawDSN(f.dbPath))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(t.Context(), "UPDATE work_items SET branch_made = 1"); err != nil {
		t.Fatal(err)
	}

	// When the agent commits a file, calls open_pr and renames the branch as told, and a retry calls open_pr again
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first"), filepath.Join(dir, "second")
	scriptedClaude(t, f.engine,
		commitScript(filepath.Join(dir, "head"))+"\ntool open_pr '{}' '"+first+"'\ngit branch -m "+old+" "+renamed,
		"true", "tool open_pr '{}' '"+second+"'")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the first call is refused naming the rename, also for a person when the agent cannot write, the second opens the PR, and only the new name is on GitHub
	if a := readToolAnswer(t, first); !a.IsError || !strings.Contains(a.Content[0].Text, "git branch -m "+old+" "+renamed) ||
		!strings.Contains(a.Content[0].Text, "I stopped: run `git branch -m "+old+" "+renamed+"` in the clone of") {
		t.Errorf("first open_pr = %+v, want a refusal naming the rename", a)
	}
	if a := readToolAnswer(t, second); a.IsError {
		t.Errorf("second open_pr = %+v, want the PR opened", a)
	}
	branches := gitIn(t, f.origin, "for-each-ref", "--format=%(refname)", "refs/heads/")
	if strings.Contains(branches, "zebra") || !strings.Contains(branches, "refs/heads/"+renamed+"\n") {
		t.Errorf("origin's branches = %q, want %s and none named after the title", branches, renamed)
	}
}

func TestOpenPR_DoesNotCountAMergedPRItNeverStoredAsItsJiraTicketsWork(t *testing.T) {
	// Given G-1 from Jira ticket ABC-12 with no PR stored, and PR #5, merged since, of a branch with the same name, as
	// another home's work item left it
	gh := &pullsGitHub{}
	f := jiraPRFixture(t, gh)
	merged := ghPull(5, "closed", true)
	merged["merged_at"] = time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	gh.pulls = []map[string]any{merged}

	// When the agent calls open_pr
	answer := openPRRun(t, f, commitScript(filepath.Join(t.TempDir(), "head")), "{}")

	// Then it is refused naming PR #5, and no PR waits for its writes to ABC-12
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "PR #5") {
		t.Errorf("open_pr = %+v, want a refusal naming PR #5", answer)
	}
	missing, err := f.store.PullRequestsMissingTicketWrites(t.Context(), factory.JiraTracker, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 0 {
		t.Errorf("PRs missing writes = %+v, want none", missing)
	}
}
