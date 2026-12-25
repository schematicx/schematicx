package run_test

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
)

func review(login, state, at string) github.Review {
	return github.Review{
		Author: login, AuthorAvatarURL: "https://avatars.example.com/" + login, State: state, SubmittedAt: at,
	}
}

func bobAs(state string, at time.Time) run.PullRequestReview {
	return run.PullRequestReview{
		Login: "bob", Name: "bob", Kind: run.ReviewerPerson, State: state, Avatar: "https://avatars.example.com/bob", At: at,
	}
}

// instant is the RFC 3339 time at.
func instant(at string) time.Time {
	parsed, err := time.Parse(time.RFC3339, at)
	if err != nil {
		panic(err)
	}
	return parsed
}

func TestPullRequestReviews_GivesEachReviewerTheStateGitHubsReviewsAndRequestsDecide(t *testing.T) {
	const t1, t2, t3 = "2026-12-01T10:00:00Z", "2026-12-02T10:00:00Z", "2026-12-03T10:00:00Z"
	bob := github.User{Login: "bob", AvatarURL: "https://avatars.example.com/bob"}
	cases := []struct {
		name      string
		requested []github.User
		reviews   []github.Review
		want      []run.PullRequestReview
	}{
		{
			name:      "a request without a review is requested, with no time",
			requested: []github.User{bob},
			want:      []run.PullRequestReview{bobAs(run.ReviewRequested, time.Time{})},
		},
		{
			name:    "a comment alone is commented",
			reviews: []github.Review{review("bob", "COMMENTED", t1)},
			want:    []run.PullRequestReview{bobAs(run.ReviewCommented, instant(t1))},
		},
		{
			name:    "requested changes are changes_requested",
			reviews: []github.Review{review("bob", "CHANGES_REQUESTED", t1)},
			want:    []run.PullRequestReview{bobAs(run.ReviewChangesRequested, instant(t1))},
		},
		{
			name:    "an approval after requested changes is approved",
			reviews: []github.Review{review("bob", "CHANGES_REQUESTED", t1), review("bob", "APPROVED", t2)},
			want:    []run.PullRequestReview{bobAs(run.ReviewApproved, instant(t2))},
		},
		{
			name:    "a dismissed approval is dismissed",
			reviews: []github.Review{review("bob", "DISMISSED", t1)},
			want:    []run.PullRequestReview{bobAs(run.ReviewDismissed, instant(t1))},
		},
		{
			name:    "a comment after an approval stays approved",
			reviews: []github.Review{review("bob", "APPROVED", t1), review("bob", "COMMENTED", t2)},
			want:    []run.PullRequestReview{bobAs(run.ReviewApproved, instant(t1))},
		},
		{
			name:      "a new request after a review is requested",
			requested: []github.User{bob},
			reviews:   []github.Review{review("bob", "APPROVED", t1)},
			want:      []run.PullRequestReview{bobAs(run.ReviewRequested, time.Time{})},
		},
		{
			name:    "the author and a pending review are left out",
			reviews: []github.Review{review("alice", "COMMENTED", t1), review("carol", "PENDING", t2)},
			want:    nil,
		},
		{
			name: "an app is named by its login without [bot], and reviewers come requested first, then by first review",
			requested: []github.User{
				{Login: "coderabbitai[bot]", AvatarURL: "https://avatars.example.com/c", IsBot: true},
			},
			reviews: []github.Review{
				review("dave", "APPROVED", t1), review("bob", "COMMENTED", t2), review("dave", "COMMENTED", t3),
			},
			want: []run.PullRequestReview{
				{
					Login: "coderabbitai[bot]", Name: "coderabbitai", Kind: run.ReviewerApp, State: run.ReviewRequested,
					Avatar: "https://avatars.example.com/c",
				},
				{
					Login: "dave", Name: "dave", Kind: run.ReviewerPerson, State: run.ReviewApproved,
					Avatar: "https://avatars.example.com/dave", At: instant(t1),
				},
				bobAs(run.ReviewCommented, instant(t2)),
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Given a PR opened by alice with the case's requested reviewers and reviews
			pr := github.PullRequest{Number: 12, Author: github.User{Login: "alice"}, RequestedReviewers: c.requested}

			// When its reviewers are worked out
			got := run.PullRequestReviews(pr, c.reviews)

			// Then each reviewer has the case's state
			if diff := cmp.Diff(c.want, got); diff != "" {
				t.Errorf("reviews (-want +got):\n%s", diff)
			}
		})
	}
}
