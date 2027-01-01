package workitem_test

import (
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/jira"
	"github.com/schematicx/schematicx/internal/jira/jiratest"
	"github.com/schematicx/schematicx/internal/sqlite"
	"github.com/schematicx/schematicx/internal/sqlite/sqlitetest"
	"github.com/schematicx/schematicx/internal/workitem"
)

const prLink = "https://github.com/acme/widgets/pull/5"

var prComment = "Pull request: [acme/widgets#5](" + prLink + ")"

// jiraWorkItem stores a work item of factory g from Jira issue ABC-7 in s and answers it.
func jiraWorkItem(t *testing.T, s *sqlite.Store) factory.WorkItem {
	t.Helper()
	w := factory.WorkItem{
		Factory: "g", Letter: "G", Repo: "acme/widgets", Title: "Issue ABC-7", Station: "build", CreatedAt: pollTime,
		Ticket: &factory.Ticket{Tracker: jira.TrackerName, Key: "ABC-7", State: factory.ToDo, CreatedAt: pollTime},
	}
	number, err := s.InsertWorkItem(t.Context(), w)
	if err != nil {
		t.Fatal(err)
	}
	w.Number = number
	return w
}

// commentsOn answers the comments on key, each as Markdown with its author.
func commentsOn(t *testing.T, api *jiratest.API, key string) []string {
	t.Helper()
	var texts []string
	for _, c := range api.CommentsOn(key) {
		texts = append(texts, c.Author.AccountID+": "+jira.Markdown(c.Body))
	}
	return texts
}

func clockAt(at time.Time) func() time.Time { return func() time.Time { return at } }

func retryJiraWrites(t *testing.T, api *jiratest.API, s *sqlite.Store) {
	t.Helper()
	tracker := jira.NewTracker(api, "https://example.atlassian.net").WithStatuses(abcStatuses)
	if err := workitem.RetryTicketWrites(t.Context(), tracker, tracker, s, slog.New(slog.DiscardHandler),
		jira.TrackerName, clockAt(pollTime)); err != nil {
		t.Fatal(err)
	}
}

var errLostAnswer = &jira.StatusError{Method: http.MethodPost, Path: "/rest/api/3/issue/ABC-7/comment", Code: 504}

func TestCommentOnTicket_PostsTheCommentOnceAndKeepsJirasId(t *testing.T) {
	// Given G-1 from Jira issue ABC-7
	s := sqlitetest.Open(t)
	w := jiraWorkItem(t, s)
	api := &jiratest.API{}
	api.Put("ABC-7", "alice")
	log := slog.New(slog.DiscardHandler)

	// When commenting the PR's link on its ticket twice, each followed by a retry of the pending writes
	workitem.CommentOnTicket(t.Context(), s, log, w, prLink, prComment, pollTime)
	retryJiraWrites(t, api, s)
	workitem.CommentOnTicket(t.Context(), s, log, w, prLink, prComment, pollTime)
	retryJiraWrites(t, api, s)

	// Then ABC-7 has the one comment, by the access, and the write is done as Jira's comment
	if got := commentsOn(t, api, "ABC-7"); len(got) != 1 || got[0] != jiratest.Own+": "+prComment {
		t.Errorf("comments = %q, want the one PR comment by %s", got, jiratest.Own)
	}
	kept, err := s.AddTicketCommentWrite(t.Context(), "G", w.Number, prLink, prComment, pollTime)
	if err != nil {
		t.Fatal(err)
	}
	if kept.Status != factory.WriteDone || kept.TrackerCommentID != "10000" {
		t.Errorf("write = %+v, want done as comment 10000", kept)
	}
}

func TestRetryTicketWrites_FindsACommentWhoseAnswerWasLostAndDoesNotPostItAgain(t *testing.T) {
	// Given G-1 from Jira issue ABC-7, and a Jira that keeps the first comment but answers 504
	s := sqlitetest.Open(t)
	w := jiraWorkItem(t, s)
	api := &jiratest.API{}
	api.Put("ABC-7", "alice")
	api.AnswerNextComments(jiratest.Answer{Apply: true, Err: errLostAnswer})
	workitem.CommentOnTicket(t.Context(), s, slog.New(slog.DiscardHandler), w, prLink, prComment, pollTime)
	retryJiraWrites(t, api, s)
	pending := pendingJiraWrites(t, s)

	// When retrying the pending Jira writes
	retryJiraWrites(t, api, s)

	// Then the comment was pending after the lost answer, and after the retry it is done with one comment on ABC-7
	if len(pending) != 1 {
		t.Errorf("pending writes after the lost answer = %v, want the comment", pending)
	}
	if got := pendingJiraWrites(t, s); len(got) != 0 {
		t.Errorf("pending writes = %v, want none", got)
	}
	if got := commentsOn(t, api, "ABC-7"); len(got) != 1 {
		t.Errorf("comments = %q, want one", got)
	}
	if n := api.CommentsPosted(); n != 1 {
		t.Errorf("comment POSTs = %d, want 1", n)
	}
}

// sentBeforeRestart is a database file holding G-1 from Jira issue ABC-7 and its comment about PR 5, pending and
// marked sent, closed as at a restart, and a store that opened it again.
func sentBeforeRestart(t *testing.T) *sqlite.Store {
	t.Helper()
	path := sqlitetest.Path(t)
	before, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	w := jiraWorkItem(t, before)
	kept, err := before.AddTicketCommentWrite(t.Context(), "G", w.Number, prLink, prComment, pollTime)
	if err != nil {
		t.Fatal(err)
	}
	if err := before.MarkTicketWriteSent(t.Context(), kept.ID); err != nil {
		t.Fatal(err)
	}
	if err := before.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = after.Close() })
	return after
}

func TestRetryTicketWrites_AfterARestartTakesACommentMarkedSentThatJiraHasWithoutPostingIt(t *testing.T) {
	// Given a comment about PR 5 marked sent before a restart, which Jira holds by the access after alice's linking
	// to PR 5 too
	s := sentBeforeRestart(t)
	api := &jiratest.API{}
	api.Put("ABC-7", "alice")
	api.PutComment("ABC-7", "alice", jira.ADF("Is "+prLink+" ready?"))
	api.PutComment("ABC-7", jiratest.Own, jira.ADF(prComment))

	// When retrying the pending Jira writes twice
	retryJiraWrites(t, api, s)
	retryJiraWrites(t, api, s)

	// Then nothing was posted, and the write is done as the access's comment
	if n := api.CommentsPosted(); n != 0 {
		t.Errorf("comment POSTs = %d, want none", n)
	}
	if got := pendingJiraWrites(t, s); len(got) != 0 {
		t.Errorf("pending writes = %v, want none", got)
	}
	kept, err := s.AddTicketCommentWrite(t.Context(), "G", 1, prLink, prComment, pollTime)
	if err != nil {
		t.Fatal(err)
	}
	if kept.TrackerCommentID != "10001" {
		t.Errorf("write's comment = %q, want the access's 10001", kept.TrackerCommentID)
	}
}

func TestRetryTicketWrites_AfterARestartPostsACommentMarkedSentThatJiraNeverGotOnce(t *testing.T) {
	// Given a comment about PR 5 marked sent before a restart, which Jira never got
	s := sentBeforeRestart(t)
	api := &jiratest.API{}
	api.Put("ABC-7", "alice")

	// When retrying the pending Jira writes twice
	retryJiraWrites(t, api, s)
	retryJiraWrites(t, api, s)

	// Then the comment was posted once, and no write is pending
	if n := api.CommentsPosted(); n != 1 {
		t.Errorf("comment POSTs = %d, want 1", n)
	}
	if got := commentsOn(t, api, "ABC-7"); len(got) != 1 || got[0] != jiratest.Own+": "+prComment {
		t.Errorf("comments = %q, want the one PR comment", got)
	}
	if got := pendingJiraWrites(t, s); len(got) != 0 {
		t.Errorf("pending writes = %v, want none", got)
	}
}
