package factory

import "time"

// WaitPRMerged is the waits_for value of a station that holds a work item, once its agent finished, until its PR
// merges.
const WaitPRMerged = "pr_merged"

// WaitPersonApproval is the waits_for value of a station that holds a work item, once its agent finished, until a
// trusted person approves its PR's head commit or merges the PR.
const WaitPersonApproval = "person_approval"

// WaitPRSettled is the waits_for value merge_pr holds a work item with, once its agent's run ended, until GitHub has
// finished with its PR's head: no check on it still runs. Engine-only, no station's waits_for; the hold's exit is the
// station itself, so merge runs again.
const WaitPRSettled = "pr_settled"

// WaitGitHubApprovals is the waits_for value finish holds a work item with, once its agent's run ended, until the
// approvals on GitHub its chosen exit requires, from outside reviewers or a person, are all in or one requests changes.
// Engine-only, no station's waits_for; the hold's exit is the station itself and its outcome the exit chosen.
const WaitGitHubApprovals = "github_approvals"

// WaitPersonReply is the waits_for value of a station that holds a work item, once its agent finished, until a trusted
// person replies on an unresolved review thread of its PR.
const WaitPersonReply = "person_reply"

// WaitMCPSignIn is the waits_for value the engine holds a work item with, its run, on the main line or spawned, queued
// again before its agent started or once the server's access ended mid-run, until the MCP server the wait names has
// usable access, which `schematicx mcp connect` stores. Engine-only, no station's waits_for.
const WaitMCPSignIn = "mcp_sign_in"

// WaitingOn is who a work item waiting for waitFor waits on, as the web API names it: "github" for a PR wait,
// "sign_in" for a sign-in to an MCP server, "" for a value it does not know.
func WaitingOn(waitFor string) string {
	switch waitFor {
	case WaitPRMerged, WaitPersonApproval, WaitPersonReply, WaitPRSettled, WaitGitHubApprovals:
		return "github"
	case WaitMCPSignIn:
		return "sign_in"
	}
	return ""
}

// Wait is a work item held at its station after its agent finished: the run that finished, what the station waits
// for, the exit the agent chose and the work item's PR, 0 when it has none.
type Wait struct {
	// RunID is the held run, which settling the wait appends its event entry to.
	RunID   int64
	Item    WorkItem
	WaitFor string
	Next    string
	Outcome string
	PR      int
	// HeldAt is when the hold began: the end of the held run, or the move into a wait station after an earlier hold.
	HeldAt time.Time
	// Answered holds the ids of the review comments a person_reply wait already resumed the agent for.
	Answered []string
	// Server is the MCP server an mcp_sign_in wait waits for a sign-in to.
	Server string
	// SpawnStation and SpawnNumber are the agent of the spawned run RunID holds the work item for, "" and 0 for a run
	// on the main line.
	SpawnStation string
	SpawnNumber  int
}

// ReviewRequestPost is a review request posted, or tried, at At in Repo on the hold that began at HeldAt, with the
// reviewer, tries and interval its repo.yaml named then.
type ReviewRequestPost struct {
	HeldAt   time.Time
	Repo     string
	Reviewer string
	Tries    int
	Every    time.Duration
	At       time.Time
}

// ReviewAsking is how a hold's reviewer was asked again: Asked requests out of Tries, the last at LastAsked, Every
// apart, Tries and Every as the repo.yaml named them at the engine's latest pass, Head the PR's head the engine last
// saw, "" before it looked, and whether it saw Reviewer give a verdict on Head after the last request.
type ReviewAsking struct {
	Reviewer  string
	Asked     int
	Tries     int
	Every     time.Duration
	LastAsked time.Time
	Head      string
	Reviewed  bool
}

// SpentTries reports whether the hold got all its requests, so the engine asks no more.
func (a ReviewAsking) SpentTries() bool {
	return a.Tries > 0 && a.Asked >= a.Tries
}

// SilentReviewer is the reviewer while the hold is spent at now, so it waits for a person: it got all its requests,
// the last at least Every before now, and the reviewer gave no verdict on the head since; "" otherwise.
func (a ReviewAsking) SilentReviewer(now time.Time) string {
	if !a.SpentTries() || a.Reviewed || now.Sub(a.LastAsked) < a.Every {
		return ""
	}
	return a.Reviewer
}
