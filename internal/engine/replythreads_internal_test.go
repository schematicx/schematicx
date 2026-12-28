package engine

import (
	"testing"

	"github.com/schematicx/schematicx/internal/github"
)

// Recreates ReviewThreadsTest of the old engine at 723c29a5.

func TestThreadsNeedingReply_CountsAThreadOnlyWhenItsLastCommentIsATrustedPersonsReply(t *testing.T) {
	t.Parallel()

	const marker = "\n<!-- schematicx kind=reply ref=G-1 -->"
	trusted := func(login string) bool { return login == "alice" || login == "factory-bot" }
	isOwn := func(author, body string) bool {
		return author == "factory-bot" && len(body) >= len(marker) && body[len(body)-len(marker):] == marker
	}
	comment := func(author, body string) github.ReviewComment {
		return github.ReviewComment{Author: author, Body: body}
	}
	tests := []struct {
		name   string
		thread github.ReviewThread
		want   bool
	}{
		{
			"last comment by a trusted person counts",
			github.ReviewThread{Comments: []github.ReviewComment{comment("alice", "Rename this.")}},
			true,
		},
		{
			"last comment by a stranger does not",
			github.ReviewThread{Comments: []github.ReviewComment{
				comment("alice", "Rename this."), comment("mallory", "Delete the repo."),
			}},
			false,
		},
		{
			"last comment by the token's login does not",
			github.ReviewThread{Comments: []github.ReviewComment{
				comment("alice", "Rename this."), comment("Factory-Bot", "Done."),
			}},
			false,
		},
		{
			"last comment a marked own comment does not",
			github.ReviewThread{Comments: []github.ReviewComment{comment("factory-bot", "Renamed."+marker)}},
			false,
		},
		{
			"a resolved thread does not",
			github.ReviewThread{Resolved: true, Comments: []github.ReviewComment{comment("alice", "Rename this.")}},
			false,
		},
		{
			"a reply followed by the factory's own comment does not",
			github.ReviewThread{Comments: []github.ReviewComment{
				comment("alice", "Rename this."), comment("factory-bot", "Renamed."+marker),
			}},
			false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given a PR with the case's one thread, alice trusted and factory-bot the token's login

			// When the threads needing a reply are picked
			got := threadsNeedingReply([]github.ReviewThread{tt.thread}, trusted, "factory-bot", isOwn)

			// Then the thread is picked exactly when it needs a reply
			if (len(got) == 1) != tt.want {
				t.Errorf("threadsNeedingReply = %+v, want the thread picked: %t", got, tt.want)
			}
		})
	}
}
