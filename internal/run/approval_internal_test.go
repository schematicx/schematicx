package run

import (
	"testing"

	"github.com/schematicx/schematicx/internal/github"
)

func TestVerdictOf_ApprovesOnlyATrustedApprovalOfTheHeadAndRejectsOnATrustedChangesRequested(t *testing.T) {
	approve := func(author, commit string) github.Review {
		return github.Review{Author: author, State: reviewApproved, CommitID: commit}
	}
	changes := func(author string) github.Review {
		return github.Review{Author: author, State: reviewChangesRequested, CommitID: "head"}
	}
	comment := func(author string) github.Review {
		return github.Review{Author: author, State: "COMMENTED", CommitID: "head"}
	}
	type verdict struct{ approved, changesRequested bool }
	tests := []struct {
		name    string
		reviews []github.Review
		want    verdict
	}{
		{"a trusted approval of the head approves", []github.Review{approve("alice", "head")}, verdict{true, false}},
		{
			"the latest review per person wins",
			[]github.Review{changes("alice"), approve("alice", "head")},
			verdict{true, false},
		},
		{
			"a comment does not replace an approval",
			[]github.Review{approve("alice", "head"), comment("alice")},
			verdict{true, false},
		},
		{
			"a later changes-requested after an approval rejects",
			[]github.Review{approve("alice", "head"), changes("alice")},
			verdict{false, true},
		},
		{
			"another trusted person's changes-requested rejects",
			[]github.Review{changes("bob"), approve("alice", "head")},
			verdict{false, true},
		},
		{"an approval on an old head does not count", []github.Review{approve("alice", "old")}, verdict{}},
		{"a stranger's approval does not count", []github.Review{approve("mallory", "head")}, verdict{}},
		{"the token's own approval does not count", []github.Review{approve("Factory-Bot", "head")}, verdict{}},
		{
			"a stranger's changes-requested does not reject",
			[]github.Review{changes("mallory"), approve("alice", "head")},
			verdict{true, false},
		},
		{"the token's own changes-requested does not reject", []github.Review{changes("factory-bot")}, verdict{}},
		{"no reviews are pending", nil, verdict{}},
	}
	trust := github.NewTrust("factory-bot", []string{"alice", "bob"})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given reviews of a PR at head by alice and bob, trusted, mallory, not, and the token's login factory-bot

			// When judging the verdict on the PR
			approved, changesRequested := verdictOf(tt.reviews, "head", trust.Trusted, trust.TokenLogin())

			// Then the verdict is as the case says
			if got := (verdict{approved, changesRequested}); got != tt.want {
				t.Errorf("verdictOf = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestVerdictOf_ExcludesNobodyByLoginWhileTheTokensLoginIsUnknown(t *testing.T) {
	// Given a trusted approval of the head by alice and an unknown token login
	reviews := []github.Review{{Author: "alice", State: reviewApproved, CommitID: "head"}}
	trust := github.NewTrust("", []string{"alice"})

	// When deciding whether it approves the PR
	approved, _ := verdictOf(reviews, "head", trust.Trusted, trust.TokenLogin())

	// Then it does
	if !approved {
		t.Error("verdictOf approved = false, want true")
	}
}
