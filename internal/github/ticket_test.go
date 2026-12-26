package github_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/ticket"
)

func TestIssueNumber_IsTheNumberInAGitHubTicketsKeyAndZeroOtherwise(t *testing.T) {
	tests := []struct {
		name   string
		ticket *ticket.Ticket
		want   int
	}{
		{name: "a GitHub issue", ticket: &ticket.Ticket{Tracker: "github", Key: "acme/widgets#12"}, want: 12},
		{name: "no ticket", ticket: nil, want: 0},
		{name: "another tracker", ticket: &ticket.Ticket{Tracker: "jira", Key: "acme/widgets#12"}, want: 0},
		{name: "a key without a number", ticket: &ticket.Ticket{Tracker: "github", Key: "acme/widgets"}, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given the ticket
			// When reading its issue number
			got := github.IssueNumber(tt.ticket)

			// Then it is the number of the GitHub issue, or 0
			if got != tt.want {
				t.Errorf("IssueNumber = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestTicket_KeysTheIssueByRepoAndNumber(t *testing.T) {
	// Given issue 12 of acme/widgets with GitHub's id 345
	issue := github.Issue{ID: 345, Number: 12, Title: "Label it", Body: "No label.", Author: "octocat"}

	// When making it a ticket
	got := github.Ticket("acme/widgets", issue, ticket.InProgress)

	// Then it is the github ticket acme/widgets#12 with id 345 and the issue's page
	want := ticket.Ticket{
		Tracker: "github", Key: "acme/widgets#12", TrackerID: "345", URL: "https://github.com/acme/widgets/issues/12",
		Title: "Label it", Text: "No label.", Author: "octocat", State: ticket.InProgress,
	}
	if diff := cmp.Diff(want, *got); diff != "" {
		t.Errorf("Ticket (-want +got):\n%s", diff)
	}
}
