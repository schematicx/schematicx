package workitem_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/jira"
	"github.com/schematicx/schematicx/internal/jira/jiratest"
	"github.com/schematicx/schematicx/internal/sqlite"
	"github.com/schematicx/schematicx/internal/sqlite/sqlitetest"
	"github.com/schematicx/schematicx/internal/workitem"
)

const prLink = "https://github.com/acme/widgets/pull/5"

var prComment = "Pull request: [acme/widgets#5](" + prLink + ")"

// jiraWorkItem stores a work item of factory g from Jira issue key in s and answers it.
func jiraWorkItem(t *testing.T, s *sqlite.Store, key string) factory.WorkItem {
	t.Helper()
	w := factory.WorkItem{
		Factory: "g", Letter: "G", Repo: "acme/widgets", Title: "Issue " + key, Station: "build", CreatedAt: pollTime,
		Ticket: &factory.Ticket{Tracker: jira.TrackerName, Key: key, State: factory.InProgress, CreatedAt: pollTime},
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
	comments, err := api.Comments(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, c := range comments {
		texts = append(texts, c.Author.AccountID+": "+jira.Markdown(c.Body))
	}
	return texts
}

func retryJiraWrites(t *testing.T, api *jiratest.API, s *sqlite.Store) {
	t.Helper()
	tracker := jira.NewTracker(api, "https://example.atlassian.net")
	if err := workitem.RetryTicketWrites(t.Context(), tracker, tracker, s, slog.New(slog.DiscardHandler),
		jira.TrackerName); err != nil {
		t.Fatal(err)
	}
}

var errLostAnswer = &jira.StatusError{Method: http.MethodPost, Path: "/rest/api/3/issue/ABC-7/comment", Code: 504}

func TestCommentOnTicket_PostsTheCommentOnceAndKeepsJirasId(t *testing.T) {
	// Given G-1 from Jira issue ABC-7
	s := sqlitetest.Open(t)
	w := jiraWorkItem(t, s, "ABC-7")
	api := &jiratest.API{}
	api.Put("ABC-7", "alice")
	tracker := jira.NewTracker(api, "https://example.atlassian.net")
	log := slog.New(slog.DiscardHandler)

	// When commenting the PR's link on its ticket twice
	workitem.CommentOnTicket(t.Context(), tracker, s, log, w, prLink, prComment, pollTime)
	workitem.CommentOnTicket(t.Context(), tracker, s, log, w, prLink, prComment, pollTime)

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
	w := jiraWorkItem(t, s, "ABC-7")
	api := &jiratest.API{}
	api.Put("ABC-7", "alice")
	api.AnswerNextComments(jiratest.Answer{Apply: true, Err: errLostAnswer})
	var logs bytes.Buffer
	tracker := jira.NewTracker(api, "https://example.atlassian.net")
	workitem.CommentOnTicket(t.Context(), tracker, s, slog.New(slog.NewTextHandler(&logs, nil)), w, prLink, prComment,
		pollTime)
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
	w := jiraWorkItem(t, before, "ABC-7")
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

// heldJira is a Jira whose PostComment of the comment about held waits until release is closed, telling posting once
// it began; it keeps how often each link's comment was posted.
type heldJira struct {
	held    string
	posting chan struct{}
	release chan struct{}
	mu      sync.Mutex
	posts   map[string]int
}

func (j *heldJira) PostComment(_ context.Context, _, markdown string) (string, error) {
	link := markdown[strings.Index(markdown, "(")+1 : len(markdown)-1]
	if link == j.held {
		close(j.posting)
		<-j.release
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.posts[link]++
	return "id-" + link, nil
}

func (j *heldJira) OwnComment(context.Context, string, string) (string, error) { return "", nil }

func (j *heldJira) posted(link string) int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.posts[link]
}

func TestCommentOnTicket_LeavesTheCommentToTheRetryWhileARetrySends(t *testing.T) {
	// Given G-1 from ABC-7 with a pending comment about PR 5, whose post a retry has begun and waits on, and G-2
	// from ABC-8
	s := sqlitetest.Open(t)
	g1, g2 := jiraWorkItem(t, s, "ABC-7"), jiraWorkItem(t, s, "ABC-8")
	if _, err := s.AddTicketCommentWrite(t.Context(), "G", g1.Number, prLink, prComment, pollTime); err != nil {
		t.Fatal(err)
	}
	other := "https://github.com/acme/widgets/pull/6"
	api := &heldJira{held: prLink, posting: make(chan struct{}), release: make(chan struct{}), posts: map[string]int{}}
	log := slog.New(slog.DiscardHandler)
	retried := make(chan error)
	go func() { retried <- workitem.RetryTicketWrites(t.Context(), nil, api, s, log, jira.TrackerName) }()
	<-api.posting

	// When G-2 comments PR 6 on its ticket, and then the retry goes on and a later retry runs
	workitem.CommentOnTicket(t.Context(), api, s, log, g2, other, "Pull request: [#6]("+other+")", pollTime)
	postedMeanwhile := api.posted(other)
	close(api.release)
	if err := <-retried; err != nil {
		t.Fatal(err)
	}
	if err := workitem.RetryTicketWrites(t.Context(), nil, api, s, log, jira.TrackerName); err != nil {
		t.Fatal(err)
	}

	// Then PR 6's comment was not posted while the retry sent, and each comment was posted once in the end
	if postedMeanwhile != 0 {
		t.Errorf("PR 6's comment was posted %d times during the retry, want none", postedMeanwhile)
	}
	if a, b := api.posted(prLink), api.posted(other); a != 1 || b != 1 {
		t.Errorf("posts of PR 5's and PR 6's comments = %d and %d, want 1 each", a, b)
	}
}
