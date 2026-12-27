package github

import (
	"strconv"
	"strings"

	"github.com/schematicx/schematicx/internal/factory"
)

// Tracker is the ticket tracker name of GitHub's issues.
const Tracker = "github"

// TicketKey is the ticket key of issue number in repo (owner/repo): owner/repo#12.
func TicketKey(repo string, number int) string {
	return repo + "#" + strconv.Itoa(number)
}

// Ticket is issue of repo (owner/repo) as a ticket in state.
func Ticket(repo string, issue Issue, state factory.State) *factory.Ticket {
	var trackerID string
	if issue.ID != 0 {
		trackerID = strconv.FormatInt(issue.ID, 10)
	}
	return &factory.Ticket{
		Tracker:   Tracker,
		Key:       TicketKey(repo, issue.Number),
		TrackerID: trackerID,
		URL:       "https://github.com/" + repo + "/issues/" + strconv.Itoa(issue.Number),
		Title:     issue.Title,
		Text:      issue.Body,
		Author:    issue.Author,
		CreatedAt: issue.CreatedAt,
		State:     state,
	}
}

// IssueNumber is the number of the GitHub issue t is, read from its key; 0 when t is nil or not a GitHub issue.
func IssueNumber(t *factory.Ticket) int {
	if t == nil || t.Tracker != Tracker {
		return 0
	}
	i := strings.LastIndexByte(t.Key, '#')
	if i < 0 {
		return 0
	}
	n, err := strconv.Atoi(t.Key[i+1:])
	if err != nil || n <= 0 {
		return 0
	}
	return n
}
