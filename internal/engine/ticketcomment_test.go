package engine_test

import (
	"path/filepath"
	"testing"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/jira"
	"github.com/schematicx/schematicx/internal/jira/jiratest"
)

func TestOpenPR_CalledTwiceForOnePRKeepsOneCommentOnTheJiraTicket(t *testing.T) {
	// Given G-1 from Jira ticket ABC-12 at a station listing open_pr, its engine commenting on Jira's tickets
	gh := &pullsGitHub{}
	f := jiraPRFixture(t, gh)
	api := &jiratest.API{}
	api.Put("ABC-12", "alice")
	f.engine.TicketComments = true
	fakePRSummary(t, "echo Summary.")

	// When the agent commits a file and calls open_pr twice, the second finding the PR the first opened, and the
	// pending writes are sent
	out := filepath.Join(t.TempDir(), "answer")
	fakeClaudeStream(t, f.engine, "success.jsonl", commitScript(filepath.Join(t.TempDir(), "head"))+
		"\ntool open_pr '{}' '"+out+"'\ntool open_pr '{}' '"+out+"'")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	sendJiraWrites(t, f, jira.NewTracker(api, jiraSite))

	// Then one PR was opened, ABC-12 has one comment linking to it, and its write is done as that comment
	if posts := gh.posts(); len(posts) != 1 {
		t.Fatalf("PR POSTs = %+v, want one", posts)
	}
	comments := api.CommentsOn("ABC-12")
	link := "https://github.com/acme/widgets/pull/12"
	want := "Pull request: [acme/widgets#12](" + link + ")"
	if len(comments) != 1 || jira.Markdown(comments[0].Body) != want {
		t.Fatalf("comments = %+v, want one saying %q", comments, want)
	}
	kept, err := f.store.AddTicketCommentWrite(t.Context(), "G", 1, link, "", f.engine.Now())
	if err != nil {
		t.Fatal(err)
	}
	if kept.Text != want || kept.Status != factory.WriteDone || kept.TrackerCommentID != comments[0].ID {
		t.Errorf("comment write = %+v, want done as comment %s", kept, comments[0].ID)
	}
}
