package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// WorkItemDetail is a work item with its change count, its latest run with that run's entries when it has one, and
// its agents.
type WorkItemDetail struct {
	Item factory.WorkItem
	Seq  int64
	Run  *factory.Run
	// Entries are Run's entries, its tools entries without the calls' inputs and answers.
	Entries []factory.Entry
	// Agents holds the latest run of each agent, one per visit to a station, in the order the agents first started.
	Agents []factory.Run
	// PR is the work item's pull request, nil until one is recorded.
	PR *PullRequest
	// WaitFor is what the work item is held at its station for, "" when it is not held.
	WaitFor string
	// WaitServer is the MCP server an mcp_sign_in hold waits for a sign-in to, "" for any other.
	WaitServer string
	// WaitingOnSpawns is how many spawns of Run it has not collected while it waits on them, else 0.
	WaitingOnSpawns int
	// AskingStation and AskingNumber are the station and agent number of a spawned run that waits for the person's reply
	// and has none yet, "" and 0 when none does.
	AskingStation string
	AskingNumber  int
	// ReviewAsking is how the reviewer of the work item's hold was asked again, nil when it is not held or was not asked.
	ReviewAsking *factory.ReviewAsking
}

// PullRequest is the number and URL of a work item's pull request, and whether its size was recorded at its merge,
// with its title, added and deleted lines and reviewers as GitHub last gave them: "", nil and nil until known.
type PullRequest struct {
	Number    int
	URL       string
	Merged    bool
	Title     string
	Additions *int
	Deletions *int
	Reviews   []factory.PullRequestReview
}

func workItemPullRequest(row WorkItem, merged bool) (*PullRequest, error) {
	if !row.PrNumber.Valid {
		return nil, nil
	}
	reviews, err := unmarshalPullRequestReviews(row.PrReviews)
	if err != nil {
		return nil, err
	}
	return &PullRequest{
		Number: int(row.PrNumber.Int64), URL: row.PrUrl.String, Merged: merged, Title: row.PrTitle.String,
		Additions: nullInt(row.PrAdditions), Deletions: nullInt(row.PrDeletions), Reviews: reviews,
	}, nil
}

// pullRequestReviewJSON is a factory.PullRequestReview as pr_reviews stores it, at as UTC RFC 3339 text.
type pullRequestReviewJSON struct {
	Login  string `json:"login"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	State  string `json:"state"`
	Avatar string `json:"avatar,omitempty"`
	At     string `json:"at,omitempty"`
}

func marshalPullRequestReviews(reviews []factory.PullRequestReview) (string, error) {
	stored := make([]pullRequestReviewJSON, 0, len(reviews))
	for _, rv := range reviews {
		entry := pullRequestReviewJSON{Login: rv.Login, Name: rv.Name, Kind: rv.Kind, State: rv.State, Avatar: rv.Avatar}
		if !rv.At.IsZero() {
			entry.At = rv.At.UTC().Format(time.RFC3339Nano)
		}
		stored = append(stored, entry)
	}
	text, err := json.Marshal(stored)
	if err != nil {
		return "", fmt.Errorf("encode PR reviews: %w", err)
	}
	return string(text), nil
}

// unmarshalPullRequestReviews reads pr_reviews, nil when it was never written.
func unmarshalPullRequestReviews(text sql.NullString) ([]factory.PullRequestReview, error) {
	if !text.Valid {
		return nil, nil
	}
	var stored []pullRequestReviewJSON
	if err := json.Unmarshal([]byte(text.String), &stored); err != nil {
		return nil, fmt.Errorf("decode PR reviews: %w", err)
	}
	reviews := make([]factory.PullRequestReview, 0, len(stored))
	for _, entry := range stored {
		rv := factory.PullRequestReview{
			Login: entry.Login, Name: entry.Name, Kind: entry.Kind, State: entry.State, Avatar: entry.Avatar,
		}
		if entry.At != "" {
			at, err := time.Parse(time.RFC3339Nano, entry.At)
			if err != nil {
				return nil, fmt.Errorf("decode PR reviews: time of %s: %w", entry.Login, err)
			}
			rv.At = at
		}
		reviews = append(reviews, rv)
	}
	return reviews, nil
}

func nullInt(n sql.NullInt64) *int {
	if !n.Valid {
		return nil
	}
	v := int(n.Int64)
	return &v
}

// WorkItemDetail returns the work item letter-number read in one snapshot, or ErrNotFound when there is none. The
// latest run's tools entries leave out the calls' inputs and answers.
func (s *Store) WorkItemDetail(ctx context.Context, letter string, number int) (WorkItemDetail, error) {
	ref := factory.Ref(letter, number)
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
	}
	defer func() { _ = tx.Rollback() }()
	q := New(tx)
	got, err := q.GetWorkItemByRef(ctx, GetWorkItemByRefParams{
		Letter: factory.NormalLetter(letter), Number: int64(number),
	})
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
	}
	row := got.WorkItem
	w, err := toWorkItem(row, got.Ticket)
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
	}
	detail := WorkItemDetail{Item: w, Seq: row.Seq, WaitFor: row.WaitFor, WaitServer: row.WaitServer}
	if row.PrNumber.Valid {
		merged, err := q.IsPullRequestMerged(ctx, IsPullRequestMergedParams{Repo: row.Repo, Number: row.PrNumber.Int64})
		if err != nil {
			return WorkItemDetail{}, fmt.Errorf("read work item %s: merged: %w", ref, err)
		}
		if detail.PR, err = workItemPullRequest(row, merged); err != nil {
			return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
		}
	}
	if row.WaitFor != "" && row.WaitRunID.Valid {
		askings, err := reviewAskings(ctx, q, []int64{row.WaitRunID.Int64})
		if err != nil {
			return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
		}
		if asking, ok := askings[row.WaitRunID.Int64]; ok {
			detail.ReviewAsking = &asking
		}
	}
	agentRows, err := q.ListAgentRuns(ctx, row.ID)
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: agents: %w", ref, err)
	}
	detail.Agents = make([]factory.Run, 0, len(agentRows))
	for _, ar := range agentRows {
		r, err := toRun(ar)
		if err != nil {
			return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
		}
		detail.Agents = append(detail.Agents, r)
	}
	asking, err := q.AskingSpawnOfWorkItem(ctx, row.ID)
	switch {
	case err == nil:
		detail.AskingStation, detail.AskingNumber = asking.Station, int(asking.AgentNumber)
	case !errors.Is(err, sql.ErrNoRows):
		return WorkItemDetail{}, fmt.Errorf("read work item %s: asking spawn: %w", ref, err)
	}
	runRow, err := q.LatestRunOfWorkItem(ctx, row.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return detail, nil
	}
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: latest run: %w", ref, err)
	}
	r, err := toRun(runRow)
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
	}
	detail.Run = &r
	detail.Entries, err = chatEntries(ctx, q, runRow.ID)
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
	}
	if r.Status == factory.RunWaiting && r.WaitsOnSpawns {
		n, err := q.CountUncollectedSpawns(ctx, runRow.ID)
		if err != nil {
			return WorkItemDetail{}, fmt.Errorf("read work item %s: spawns: %w", ref, err)
		}
		detail.WaitingOnSpawns = int(n)
	}
	return detail, nil
}

// AgentRun is one agent's latest run with that run's entries.
type AgentRun struct {
	Run factory.Run
	// Entries are Run's entries, its tools entries without the calls' inputs and answers.
	Entries []factory.Entry
}

// AgentRun returns the latest run of agent agentNumber at station of the work item letter-number, with its entries,
// read in one snapshot; its tools entries leave out the calls' inputs and answers. An unknown work item or agent
// answers ErrNotFound.
func (s *Store) AgentRun(ctx context.Context, letter string, number int, station string, agentNumber int) (AgentRun,
	error,
) {
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err == nil {
		defer func() { _ = tx.Rollback() }()
		var a AgentRun
		a, err = agentRun(ctx, New(tx), letter, number, station, agentNumber)
		if err == nil {
			return a, nil
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return AgentRun{}, fmt.Errorf("read agent %s %d of %s: %w", station, agentNumber, factory.Ref(letter, number), err)
}

func agentRun(ctx context.Context, q *Queries, letter string, number int, station string, agentNumber int) (AgentRun,
	error,
) {
	r, err := latestAgentRun(ctx, q, letter, number, station, agentNumber)
	if err != nil {
		return AgentRun{}, err
	}
	entries, err := chatEntries(ctx, q, r.ID)
	if err != nil {
		return AgentRun{}, err
	}
	return AgentRun{Run: r, Entries: entries}, nil
}

// LatestAgentRun returns the latest run of agent agentNumber at station of the work item letter-number, without its
// entries. An unknown work item or agent answers ErrNotFound.
func (s *Store) LatestAgentRun(ctx context.Context, letter string, number int, station string, agentNumber int) (
	factory.Run, error,
) {
	r, err := latestAgentRun(ctx, New(s.reader), letter, number, station, agentNumber)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return factory.Run{}, fmt.Errorf("read agent %s %d of %s: %w", station, agentNumber, factory.Ref(letter, number), err)
	}
	return r, nil
}

func latestAgentRun(ctx context.Context, q *Queries, letter string, number int, station string, agentNumber int) (
	factory.Run, error,
) {
	workItemID, err := q.WorkItemIDByRef(ctx, WorkItemIDByRefParams{
		Letter: factory.NormalLetter(letter), Number: int64(number),
	})
	if err != nil {
		return factory.Run{}, err
	}
	row, err := q.LatestRunOfAgent(ctx, LatestRunOfAgentParams{
		WorkItemID: workItemID, Station: station, AgentNumber: int64(agentNumber),
	})
	if err != nil {
		return factory.Run{}, err
	}
	return toRun(row)
}
