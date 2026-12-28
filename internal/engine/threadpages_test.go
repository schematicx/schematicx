package engine_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// threadPages serves GitHub's review threads over pages, as the client reads them: the request without an after cursor
// gets the first page, and the one whose after is "page-n" gets page n+1. Each page holds the threads of its entry, each
// a JSON thread node. Page down (counted from 1, none when 0) answers a 500.
type threadPages struct {
	pages [][]string
	down  int
}

func (p threadPages) serve(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Variables struct {
			After *string `json:"after"`
		} `json:"variables"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"message":"unreadable request"}`, http.StatusBadRequest)
		return
	}
	page := 1
	if after := body.Variables.After; after != nil {
		n, err := strconv.Atoi(strings.TrimPrefix(*after, "page-"))
		if err != nil || n < 1 || n >= len(p.pages) {
			http.Error(w, `{"message":"no page after `+*after+`"}`, http.StatusBadRequest)
			return
		}
		page = n + 1
	}
	if page == p.down {
		http.Error(w, `{"message":"Server Error"}`, http.StatusInternalServerError)
		return
	}
	pageInfo := `{"hasNextPage":false}`
	if page < len(p.pages) {
		pageInfo = fmt.Sprintf(`{"hasNextPage":true,"endCursor":"page-%d"}`, page)
	}
	_, _ = w.Write([]byte(`{"data":{"repository":{"pullRequest":{"reviewThreads":{"pageInfo":` + pageInfo +
		`,"nodes":[` + strings.Join(p.pages[page-1], ",") + `]}}}}}`))
}

// threadNode is a review thread node PRRT_<id> on path:line, resolved or not, holding comments, each a JSON comment.
func threadNode(id int, path string, line int, resolved bool, comments ...string) string {
	return fmt.Sprintf(`{"id":"PRRT_%d","path":%q,"line":%d,"isResolved":%t,"comments":{"nodes":[%s]}}`,
		id, path, line, resolved, strings.Join(comments, ","))
}

// openThreadOnSecondPage is a PR's review threads over two pages: a first of 100 threads alice started, each resolved or
// last answered by factory-bot, and a second with alice's one unresolved thread on later.txt:7 awaiting a reply.
func openThreadOnSecondPage() threadPages {
	first := make([]string, 0, 100)
	for i := 1; i <= 100; i++ {
		asked := ghCommentWithID("C"+strconv.Itoa(i), "alice", "Why this name?")
		if i%2 == 0 {
			first = append(first, threadNode(i, "made.txt", i, true, asked))
			continue
		}
		first = append(first, threadNode(i, "made.txt", i, false, asked, ghComment("factory-bot", "It says what it holds.")))
	}
	second := []string{threadNode(101, "later.txt", 7, false, ghCommentWithID("C101", "alice", "Rename this."))}
	return threadPages{pages: [][]string{first, second}}
}

func TestMergePR_RefusesNamingAnOpenThreadOnTheSecondPageOfReviewThreads(t *testing.T) {
	t.Parallel()

	// Given a repo that needs a person's approval, alice's approval of the head abc, a first page of 100 threads all
	// resolved or answered, and her open thread on later.txt:7 on the second page
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	gh.setReviews(ghReview("alice", "APPROVED", "abc"))
	gh.setThreadPages(openThreadOnSecondPage())

	// When the agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then it is refused naming the thread on the second page, and nothing merged
	want := "a trusted reviewer left review threads to answer on pull request #5: later.txt:7 by alice; it cannot " +
		"merge. Do not work around this."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	if asked := gh.mergesAsked(); len(asked) != 0 {
		t.Errorf("merges asked = %v, want none", asked)
	}
}

func TestMergePR_RefusesWithoutMergingWhenTheSecondPageOfReviewThreadsFails(t *testing.T) {
	t.Parallel()

	// Given a repo that needs a person's approval, alice's approval of the head abc, a first page of 100 threads all
	// resolved or answered, and GitHub failing the second page
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	gh.setReviews(ghReview("alice", "APPROVED", "abc"))
	pages := openThreadOnSecondPage()
	pages.down = 2
	gh.setThreadPages(pages)

	// When the agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then it is refused saying the review threads' second page could not be read, and nothing merged
	prefix := "merge_pr could not read the review threads of pull request #5: "
	if !answer.IsError || !strings.HasPrefix(answer.Content[0].Text, prefix) ||
		!strings.Contains(answer.Content[0].Text, "page 2") {
		t.Errorf("answer = %+v, want an error starting %q naming page 2", answer, prefix)
	}
	if asked := gh.mergesAsked(); len(asked) != 0 {
		t.Errorf("merges asked = %v, want none", asked)
	}
}

func TestCheckWaits_BringsAPRHeldForApprovalBackWhenTheOpenThreadIsOnTheSecondPage(t *testing.T) {
	t.Parallel()

	// Given G-1 held at implement for a person's approval, and alice then posting a COMMENTED review, with a first page
	// of 100 threads all resolved or answered and her open thread on the second page
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	mergeRunOnce(t, f)
	gh.setReviews(ghReview("alice", "COMMENTED", "abc"))
	gh.setThreadPages(openThreadOnSecondPage())

	// When the engine checks the waits
	checkWaits(t, f.engine)

	// Then the held run ended with the threads_open event of PR #5 and led back to implement under a second agent
	want := map[string]any{"event": "threads_open", "pr": 5.0, "at": now.UTC().Format(time.RFC3339)}
	if diff := cmp.Diff(want, heldEvent(t, f)); diff != "" {
		t.Errorf("event data (-want +got):\n%s", diff)
	}
	if implement := implementVisits(t, f); len(implement) != 2 || implement[0].Next != "implement" ||
		implement[1].Number != 2 {
		t.Errorf("implement visits = %+v, want the held one leading back to implement and a second agent", implement)
	}
}
