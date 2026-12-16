package run

import (
	"testing"

	"github.com/schematicx/schematicx/internal/github"
)

func TestApprovalFrom_SettlesOnlyOnATrustedApprovalOfTheHeadWithNoChangesRequested(t *testing.T) {
	approve := func(author, commit string) github.Review {
		return github.Review{Author: author, State: reviewApproved, CommitID: commit}
	}
	changes := func(author string) github.Review {
		return github.Review{Author: author, State: reviewChangesRequested, CommitID: "head"}
	}
	comment := func(author string) github.Review {
		return github.Review{Author: author, State: "COMMENTED", CommitID: "head"}
	}
	tests := []struct {
		name    string
		reviews []github.Review
		want    bool
	}{
		{"a trusted approval of the head approves", []github.Review{approve("alice", "head")}, true},
		{"the latest review per person wins", []github.Review{changes("alice"), approve("alice", "head")}, true},
		{"a comment does not replace an approval", []github.Review{approve("alice", "head"), comment("alice")}, true},
		{
			"a later changes-requested after an approval blocks",
			[]github.Review{approve("alice", "head"), changes("alice")},
			false,
		},
		{
			"another trusted person's changes-requested blocks",
			[]github.Review{changes("bob"), approve("alice", "head")},
			false,
		},
		{"an approval on an old head does not count", []github.Review{approve("alice", "old")}, false},
		{"a stranger's approval does not count", []github.Review{approve("mallory", "head")}, false},
		{"the token's own approval does not count", []github.Review{approve("Factory-Bot", "head")}, false},
		{
			"a stranger's changes-requested does not block",
			[]github.Review{changes("mallory"), approve("alice", "head")},
			true,
		},
		{"no reviews do not approve", nil, false},
	}
	trust := github.NewTrust("factory-bot", []string{"alice", "bob"})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given reviews of a PR at head by alice and bob, trusted, mallory, not, and the token's login factory-bot

			// When deciding whether they approve the PR
			got := approvalFrom(tt.reviews, "head", trust.Trusted, trust.TokenLogin())

			// Then the answer is as the case says
			if got != tt.want {
				t.Errorf("approvalFrom = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestApprovalFrom_ExcludesNobodyByLoginWhileTheTokensLoginIsUnknown(t *testing.T) {
	// Given a trusted approval of the head by alice and an unknown token login
	reviews := []github.Review{{Author: "alice", State: reviewApproved, CommitID: "head"}}
	trust := github.NewTrust("", []string{"alice"})

	// When deciding whether it approves the PR
	got := approvalFrom(reviews, "head", trust.Trusted, trust.TokenLogin())

	// Then it does
	if !got {
		t.Error("approvalFrom = false, want true")
	}
}
