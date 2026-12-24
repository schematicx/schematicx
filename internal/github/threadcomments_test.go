package github_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
)

// commentsPage is a GraphQL page of a review thread's comments, one by alice per id, saying whether a next page
// follows and its cursor.
func commentsPage(hasNext bool, cursor string, ids ...string) string {
	nodes := make([]string, 0, len(ids))
	for _, id := range ids {
		nodes = append(nodes, `{"id":"`+id+`","author":{"__typename":"User","login":"alice"},"body":"`+id+`"}`)
	}
	next := "false"
	if hasNext {
		next = "true"
	}
	return `{"data":{"node":{"comments":{"pageInfo":{"hasNextPage":` + next + `,"endCursor":"` + cursor + `"},` +
		`"nodes":[` + strings.Join(nodes, ",") + `]}}}}`
}

func TestReviewThreadComments_ReadsEveryPageOfCommentsInOrder(t *testing.T) {
	// Given a fake GitHub whose thread PRRT_1 answers its comments in two pages
	fake := &pullGitHub{pages: map[string]pullPage{
		"":   {body: commentsPage(true, "c1", "C1", "C2")},
		"c1": {body: commentsPage(false, "", "C3")},
	}}
	client := newPullClient(t, fake)

	// When reading PRRT_1's comments
	comments, err := client.ReviewThreadComments(t.Context(), "PRRT_1")
	// Then every comment of both pages is answered, in order
	if err != nil {
		t.Fatal(err)
	}
	want := []github.ReviewComment{
		{ID: "C1", Author: "alice", Body: "C1"},
		{ID: "C2", Author: "alice", Body: "C2"},
		{ID: "C3", Author: "alice", Body: "C3"},
	}
	if diff := cmp.Diff(want, comments); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

func TestReviewThreadComments_AnswersAnAppsCommentWithItsLoginAndBot(t *testing.T) {
	// Given a fake GitHub whose thread PRRT_1 has one comment by the app coderabbitai, named without [bot]
	fake := &pullGitHub{answer: `{"data":{"node":{"comments":{"pageInfo":{"hasNextPage":false},"nodes":[` +
		`{"id":"C1","author":{"__typename":"Bot","login":"coderabbitai"},"body":"Rename."}]}}}}`}
	client := newPullClient(t, fake)

	// When reading PRRT_1's comments
	comments, err := client.ReviewThreadComments(t.Context(), "PRRT_1")
	// Then the comment's author is coderabbitai[bot], as REST names it
	if err != nil {
		t.Fatal(err)
	}
	want := []github.ReviewComment{{ID: "C1", Author: "coderabbitai[bot]", AuthorIsBot: true, Body: "Rename."}}
	if diff := cmp.Diff(want, comments); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

func TestReviewThreadComments_FailsWhenALaterPageFails(t *testing.T) {
	tests := []struct {
		name   string
		second pullPage
		want   string
	}{
		{
			name:   "GraphQL errors",
			second: pullPage{body: `{"data":null,"errors":[{"message":"Something went wrong"}]}`},
			want:   "Something went wrong",
		},
		{
			name:   "HTTP 500",
			second: pullPage{status: http.StatusInternalServerError, body: `{"message":"Server Error"}`},
			want:   "500",
		},
		{
			name:   "a next page without a cursor",
			second: pullPage{body: commentsPage(true, "", "C3")},
			want:   "no cursor",
		},
		{
			name:   "no thread",
			second: pullPage{body: `{"data":{"node":null}}`},
			want:   "no such review thread",
		},
		{
			name:   "no nodes",
			second: pullPage{body: `{"data":{"node":{"comments":{"pageInfo":{"hasNextPage":false}}}}}`},
			want:   "no nodes",
		},
		{
			name:   "no hasNextPage",
			second: pullPage{body: `{"data":{"node":{"comments":{"pageInfo":{},"nodes":[]}}}}`},
			want:   "whether more comments follow",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a fake GitHub whose thread PRRT_1 answers a first page of comments and then the failing one
			client := newPullClient(t, &pullGitHub{pages: map[string]pullPage{
				"":   {body: commentsPage(true, "c1", "C1", "C2")},
				"c1": tt.second,
			}})

			// When reading PRRT_1's comments
			comments, err := client.ReviewThreadComments(t.Context(), "PRRT_1")

			// Then the read fails naming the page and the reason, and answers no comments
			if err == nil || !strings.Contains(err.Error(), "page 2") || !strings.Contains(err.Error(), tt.want) ||
				comments != nil {
				t.Errorf("ReviewThreadComments = %+v, %v, want an error naming page 2 and %q", comments, err, tt.want)
			}
		})
	}
}
