package engine_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/gitremote"
)

func review(login, state, at string) github.Review {
	return github.Review{
		Author: login, AuthorAvatarURL: "https://avatars.example.com/" + login, State: state, SubmittedAt: at,
	}
}

func bobAs(state string, at time.Time) factory.PullRequestReview {
	return factory.PullRequestReview{
		Login: "bob", Name: "bob", Kind: factory.ReviewerPerson, State: state, Avatar: "https://avatars.example.com/bob", At: at,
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
	t.Parallel()

	const t1, t2, t3 = "2026-12-01T10:00:00Z", "2026-12-02T10:00:00Z", "2026-12-03T10:00:00Z"
	bob := github.User{Login: "bob", AvatarURL: "https://avatars.example.com/bob"}
	cases := []struct {
		name      string
		requested []github.User
		reviews   []github.Review
		want      []factory.PullRequestReview
	}{
		{
			name:      "a request without a review is requested, with no time",
			requested: []github.User{bob},
			want:      []factory.PullRequestReview{bobAs(factory.ReviewRequested, time.Time{})},
		},
		{
			name:    "a comment alone is commented",
			reviews: []github.Review{review("bob", "COMMENTED", t1)},
			want:    []factory.PullRequestReview{bobAs(factory.ReviewCommented, instant(t1))},
		},
		{
			name:    "requested changes are changes_requested",
			reviews: []github.Review{review("bob", "CHANGES_REQUESTED", t1)},
			want:    []factory.PullRequestReview{bobAs(factory.ReviewChangesRequested, instant(t1))},
		},
		{
			name:    "an approval after requested changes is approved",
			reviews: []github.Review{review("bob", "CHANGES_REQUESTED", t1), review("bob", "APPROVED", t2)},
			want:    []factory.PullRequestReview{bobAs(factory.ReviewApproved, instant(t2))},
		},
		{
			name:    "a dismissed approval is dismissed",
			reviews: []github.Review{review("bob", "DISMISSED", t1)},
			want:    []factory.PullRequestReview{bobAs(factory.ReviewDismissed, instant(t1))},
		},
		{
			name:    "a comment after an approval stays approved",
			reviews: []github.Review{review("bob", "APPROVED", t1), review("bob", "COMMENTED", t2)},
			want:    []factory.PullRequestReview{bobAs(factory.ReviewApproved, instant(t1))},
		},
		{
			name:      "a new request after a review is requested",
			requested: []github.User{bob},
			reviews:   []github.Review{review("bob", "APPROVED", t1)},
			want:      []factory.PullRequestReview{bobAs(factory.ReviewRequested, time.Time{})},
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
			want: []factory.PullRequestReview{
				{
					Login: "coderabbitai[bot]", Name: "coderabbitai", Kind: factory.ReviewerApp, State: factory.ReviewRequested,
					Avatar: "https://avatars.example.com/c",
				},
				{
					Login: "dave", Name: "dave", Kind: factory.ReviewerPerson, State: factory.ReviewApproved,
					Avatar: "https://avatars.example.com/dave", At: instant(t1),
				},
				bobAs(factory.ReviewCommented, instant(t2)),
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			// Given a PR opened by alice with the case's requested reviewers and reviews
			pr := github.PullRequest{Number: 12, Author: github.User{Login: "alice"}, RequestedReviewers: c.requested}

			// When its reviewers are worked out
			got := engine.PullRequestReviews(pr, c.reviews, engine.ConfiguredReviewers{})

			// Then each reviewer has the case's state
			if diff := cmp.Diff(c.want, got); diff != "" {
				t.Errorf("reviews (-want +got):\n%s", diff)
			}
		})
	}
}

func TestPullRequestReviews_LeavesOutReviewsSubmittedAfterTheMerge(t *testing.T) {
	t.Parallel()

	// Given a PR merged at 10:01 after bob's approval at 10:00, then carol's comment at 10:02
	pr := github.PullRequest{Number: 12, Merged: true, MergedAt: instant("2026-12-01T10:01:00Z")}
	reviews := []github.Review{
		review("bob", "APPROVED", "2026-12-01T10:00:00Z"), review("carol", "COMMENTED", "2026-12-01T10:02:00Z"),
	}

	// When its reviewers are worked out
	got := engine.PullRequestReviews(pr, reviews, engine.ConfiguredReviewers{})

	// Then bob's approval is the only reviewer
	want := []factory.PullRequestReview{bobAs(factory.ReviewApproved, instant("2026-12-01T10:00:00Z"))}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
}

var configured = engine.ConfiguredReviewers{
	Agents: []engine.KnownReviewer{
		{Name: "vega", Login: "schematicx-vega[bot]"}, {Name: "altair", Login: "schematicx-altair[bot]"},
	},
	Apps: []engine.KnownReviewer{
		{Name: "greptile", Login: "greptile-apps[bot]"},
		{Name: "coderabbit", Login: "coderabbitai[bot]"},
		{Name: "lead", Login: "carol"},
	},
}

func TestPullRequestReviews_NamesEachReviewerByKind(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		user     github.User
		wantName string
		wantKind string
	}{
		{"an identity's login is an agent by its config.yaml name", github.User{Login: "Schematicx-Vega[bot]", IsBot: true}, "vega", factory.ReviewerAgent},
		{"an outside reviewer's login is an app by its outside_reviewers name", github.User{Login: "coderabbitai[bot]", IsBot: true}, "coderabbit", factory.ReviewerApp},
		{"another bot is an app by its login without [bot]", github.User{Login: "dependabot[bot]", IsBot: true}, "dependabot", factory.ReviewerApp},
		{"a [bot] login GitHub does not call a bot is an app", github.User{Login: "renovate[bot]"}, "renovate", factory.ReviewerApp},
		{"an outside reviewer who is a user is a person by login", github.User{Login: "Carol"}, "Carol", factory.ReviewerPerson},
		{"anyone else is a person by login", github.User{Login: "bob"}, "bob", factory.ReviewerPerson},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			// Given a PR whose requested reviewer is the case's user
			pr := github.PullRequest{Number: 12, Author: github.User{Login: "alice"}, RequestedReviewers: []github.User{c.user}}

			// When its reviewers are worked out with two identities and three outside reviewers configured
			got := engine.PullRequestReviews(pr, nil, configured)

			// Then the reviewer has the case's name and kind
			want := []factory.PullRequestReview{
				{Login: c.user.Login, Name: c.wantName, Kind: c.wantKind, State: factory.ReviewRequested},
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("reviews (-want +got):\n%s", diff)
			}
		})
	}
}

func TestPullRequestReviews_OrdersAgentsThenAppsThenPeopleEachInTheConfigurationsOrder(t *testing.T) {
	t.Parallel()

	// Given a PR whose reviewers come from GitHub mixed, each kind against the configuration's order
	const at = "2026-12-01T10:00:00Z"
	pr := github.PullRequest{Number: 12, Author: github.User{Login: "alice"}, RequestedReviewers: []github.User{
		{Login: "dave"}, {Login: "coderabbitai[bot]", IsBot: true}, {Login: "schematicx-altair[bot]", IsBot: true},
	}}
	reviews := []github.Review{
		{Author: "bob", State: "COMMENTED", SubmittedAt: at},
		{Author: "dependabot[bot]", AuthorIsBot: true, State: "COMMENTED", SubmittedAt: at},
		{Author: "greptile-apps[bot]", AuthorIsBot: true, State: "COMMENTED", SubmittedAt: at},
		{Author: "schematicx-vega[bot]", AuthorIsBot: true, State: "APPROVED", SubmittedAt: at},
	}

	// When its reviewers are worked out
	got := engine.PullRequestReviews(pr, reviews, configured)

	// Then agents come first, then apps, then people, each in config.yaml's order and then GitHub's
	var names []string
	for _, r := range got {
		names = append(names, r.Kind+":"+r.Name)
	}
	want := []string{
		"agent:vega", "agent:altair", "app:greptile", "app:coderabbit", "app:dependabot", "person:dave", "person:bob",
	}
	if diff := cmp.Diff(want, names); diff != "" {
		t.Errorf("reviewers (-want +got):\n%s", diff)
	}
}

type loginOnly struct {
	engine.Poster
	login string
}

func (l loginOnly) IdentityLogin(context.Context) string { return l.login }

func TestRunnerReviewers_LeavesAnIdentityWhoseLoginIsUnknownToTheOtherRules(t *testing.T) {
	t.Parallel()

	// Given a runner whose identity vega's login cannot be found yet, and altair's can, written vega first
	runner := &engine.Runner{
		Remote: gitremote.Git{},
		Posters: map[string]engine.Identity{
			"vega": loginOnly{}, "altair": loginOnly{login: "schematicx-altair[bot]"},
		},
		IdentityOrder: []string{"vega", "altair"},
	}
	pr := github.PullRequest{Number: 12, Author: github.User{Login: "alice"}, RequestedReviewers: []github.User{
		{Login: "bob"}, {Login: "schematicx-vega[bot]", IsBot: true}, {Login: "schematicx-altair[bot]", IsBot: true},
	}}

	// When the runner works out the PR's reviewers
	got := runner.ReviewersOf(context.Background(), pr, nil)

	// Then altair is an agent, vega's login an app by its login, and bob still a person
	want := []factory.PullRequestReview{
		{Login: "schematicx-altair[bot]", Name: "altair", Kind: factory.ReviewerAgent, State: factory.ReviewRequested},
		{Login: "schematicx-vega[bot]", Name: "schematicx-vega", Kind: factory.ReviewerApp, State: factory.ReviewRequested},
		{Login: "bob", Name: "bob", Kind: factory.ReviewerPerson, State: factory.ReviewRequested},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
}

func TestRunnerReviewers_OrdersByTheWrittenOrderNotTheMaps(t *testing.T) {
	t.Parallel()

	// Given a runner whose identities and outside reviewers are written against alphabetical order
	runner := &engine.Runner{
		Remote: gitremote.Git{},
		Posters: map[string]engine.Identity{
			"vega": loginOnly{login: "schematicx-vega[bot]"}, "altair": loginOnly{login: "schematicx-altair[bot]"},
		},
		IdentityOrder:        []string{"vega", "altair"},
		OutsideReviewers:     map[string]string{"greptile": "greptile-apps[bot]", "coderabbit": "coderabbitai[bot]"},
		OutsideReviewerOrder: []string{"greptile", "coderabbit"},
	}
	pr := github.PullRequest{Number: 12, Author: github.User{Login: "alice"}, RequestedReviewers: []github.User{
		{Login: "coderabbitai[bot]", IsBot: true},
		{Login: "schematicx-altair[bot]", IsBot: true},
		{Login: "greptile-apps[bot]", IsBot: true},
		{Login: "schematicx-vega[bot]", IsBot: true},
	}}

	// When the runner works out the PR's reviewers
	got := runner.ReviewersOf(context.Background(), pr, nil)

	// Then they are in the written order
	var names []string
	for _, r := range got {
		names = append(names, r.Name)
	}
	if diff := cmp.Diff([]string{"vega", "altair", "greptile", "coderabbit"}, names); diff != "" {
		t.Errorf("reviewers (-want +got):\n%s", diff)
	}
}
