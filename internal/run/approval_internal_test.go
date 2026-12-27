package run

import (
	"testing"

	"github.com/schematicx/schematicx/internal/github"
)

func TestVerdictOf_ApprovesOnlyATrustedApprovalOfTheHeadAndTellsChangesRequestedOnTheHeadFromOlderOnes(t *testing.T) {
	t.Parallel()

	approve := func(author, commit string) github.Review {
		return github.Review{Author: author, State: reviewApproved, CommitID: commit}
	}
	changes := func(author string) github.Review {
		return github.Review{Author: author, State: reviewChangesRequested, CommitID: "head"}
	}
	staleChanges := func(author string) github.Review {
		return github.Review{Author: author, State: reviewChangesRequested, CommitID: "old"}
	}
	comment := func(author string) github.Review {
		return github.Review{Author: author, State: "COMMENTED", CommitID: "head"}
	}
	tests := []struct {
		name    string
		reviews []github.Review
		want    reviewVerdict
	}{
		{"a trusted approval of the head approves", []github.Review{approve("alice", "head")}, approvedAtHead},
		{
			"the latest review per person wins",
			[]github.Review{changes("alice"), approve("alice", "head")},
			approvedAtHead,
		},
		{
			"a comment does not replace an approval",
			[]github.Review{approve("alice", "head"), comment("alice")},
			approvedAtHead,
		},
		{
			"a later changes-requested after an approval rejects",
			[]github.Review{approve("alice", "head"), changes("alice")},
			changesRequestedAtHead,
		},
		{
			"another trusted person's changes-requested rejects",
			[]github.Review{changes("bob"), approve("alice", "head")},
			changesRequestedAtHead,
		},
		{
			"a changes-requested on an older commit is stale",
			[]github.Review{staleChanges("alice")},
			changesRequestedEarlier,
		},
		{
			"a stale changes-requested is not outweighed by another person's approval of the head",
			[]github.Review{staleChanges("bob"), approve("alice", "head")},
			changesRequestedEarlier,
		},
		{
			"the same person's approval of the head after a stale changes-requested approves",
			[]github.Review{staleChanges("alice"), approve("alice", "head")},
			approvedAtHead,
		},
		{
			"the same person's later approval of another older commit replaces their stale changes-requested",
			[]github.Review{staleChanges("alice"), approve("alice", "old2"), approve("bob", "head")},
			approvedAtHead,
		},
		{
			"a changes-requested on the head outweighs a stale one",
			[]github.Review{staleChanges("alice"), changes("bob")},
			changesRequestedAtHead,
		},
		{"an approval on an old head does not count", []github.Review{approve("alice", "old")}, notApproved},
		{"a stranger's approval does not count", []github.Review{approve("mallory", "head")}, notApproved},
		{"the token's own approval does not count", []github.Review{approve("Factory-Bot", "head")}, notApproved},
		{
			"a stranger's changes-requested does not reject",
			[]github.Review{changes("mallory"), approve("alice", "head")},
			approvedAtHead,
		},
		{"the token's own changes-requested does not reject", []github.Review{changes("factory-bot")}, notApproved},
		{"no reviews are pending", nil, notApproved},
	}
	trust := github.NewTrust("factory-bot", []string{"alice", "bob"})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given reviews of a PR at head by alice and bob, trusted, mallory, not, and the token's login factory-bot

			// When judging the verdict on the PR
			got := verdictOf(tt.reviews, "head", nil, trust.Trusted, trust.TokenLogin())

			// Then the verdict is as the case says
			if got != tt.want {
				t.Errorf("verdictOf = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestVerdictOf_ExcludesNobodyByLoginWhileTheTokensLoginIsUnknown(t *testing.T) {
	t.Parallel()

	// Given a trusted approval of the head by alice and an unknown token login
	reviews := []github.Review{{Author: "alice", State: reviewApproved, CommitID: "head"}}
	trust := github.NewTrust("", []string{"alice"})

	// When deciding whether it approves the PR
	got := verdictOf(reviews, "head", nil, trust.Trusted, trust.TokenLogin())

	// Then it does
	if got != approvedAtHead {
		t.Errorf("verdictOf = %d, want approvedAtHead", got)
	}
}
