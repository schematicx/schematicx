package runner_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

// roundTrip checks that v, every field of it filled, comes back from encoding/json as it was.
func roundTrip[T any](t *testing.T, v T) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %T: %v", v, err)
	}
	var fields any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatalf("read %s back: %v", data, err)
	}
	if empty := emptyIn(fields, fmt.Sprintf("%T", v)); empty != "" {
		t.Errorf("%s is empty in %s: fill it in the test, or it does not survive encoding/json", empty, data)
	}
	var got T
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal %T from %s: %v", v, data, err)
	}
	if diff := cmp.Diff(v, got); diff != "" {
		t.Errorf("%T after encoding/json (-sent +got):\n%s", v, diff)
	}
}

// emptyIn is the path of the first null, zero, false, empty or empty-object value in the decoded JSON v, or "".
func emptyIn(v any, path string) string {
	switch v := v.(type) {
	case map[string]any:
		if len(v) == 0 {
			return path
		}
		for k, field := range v {
			if empty := emptyIn(field, path+"."+k); empty != "" {
				return empty
			}
		}
	case []any:
		if len(v) == 0 {
			return path
		}
		for i, item := range v {
			if empty := emptyIn(item, fmt.Sprintf("%s[%d]", path, i)); empty != "" {
				return empty
			}
		}
	case string:
		if v == "" {
			return path
		}
	case float64:
		if v == 0 {
			return path
		}
	case bool:
		if !v {
			return path
		}
	case nil:
		return path
	}
	return ""
}

func TestWorkData_SurvivesEncodingJSON(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 28, 9, 30, 0, 0, time.UTC)

	// Given a filled value of every request and answer of Work that is not a single string, number or bool
	cases := map[string]func(t *testing.T){
		"FolderRequest": func(t *testing.T) {
			roundTrip(t, runner.FolderRequest{
				Repo: "acme/widgets", Ref: "G-1", RunID: 7, SpawnRunID: 8, Branch: "schematicx/G-1-work", BranchMade: true,
				SourceSpawnRunID: 6, SpawnerRunID: 5, Authorization: "Basic run-key", Repos: []string{"acme/widgets", "acme/other"},
			})
		},
		"Prepared": func(t *testing.T) {
			roundTrip(t, runner.Prepared{
				BranchExisted: true, WorktreeExisted: true,
				Failure: &runner.PrepareFailure{Step: runner.StepAdd, FirstLine: "fatal: already exists", CloneBusy: true},
			})
		},
		"MergeRequest": func(t *testing.T) {
			roundTrip(t, runner.MergeRequest{
				Repo: "acme/widgets", Ref: "G-1", IntoRunID: 3, SpawnRunID: 4, Branch: "schematicx/G-1-spawn", Number: 12,
				Title: "Label the button", Authorization: "Basic run-key",
			})
		},
		"MergeResult": func(t *testing.T) {
			roundTrip(t, runner.MergeResult{Commit: "abc1234", Conflict: "CONFLICT (content)", NothingNew: true, SpawnLeft: "remove worktree: locked"})
		},
		"PushRequest": func(t *testing.T) {
			roundTrip(t, runner.PushRequest{Repo: "acme/widgets", Ref: "G-1", Branch: "schematicx/G-1-work", Base: "main"})
		},
		"PushFacts": func(t *testing.T) {
			roundTrip(t, runner.PushFacts{
				CheckedOutRef: "refs/heads/schematicx/G-1-work", CheckedOutRefError: "fatal: not a symbolic ref",
				Changed: true, ChangesError: "fatal: not a git repository", AheadOfBase: 2,
				AheadOfBaseError: "fatal: bad revision", Unpushed: 1, UnpushedError: "fatal: ambiguous argument",
				Head: "abc1234", HeadError: "fatal: bad HEAD",
			})
		},
		"HandOverRequest": func(t *testing.T) {
			roundTrip(t, runner.HandOverRequest{
				Repo: "acme/widgets", Ref: "G-1", SpawnRunID: 8, RunID: 7, Branch: "schematicx/G-1-work",
				Commit: "abc1234", Authorization: "Bearer run-key",
			})
		},
		"HandedOver": func(t *testing.T) {
			roundTrip(t, runner.HandedOver{Ref: "refs/runs/7/schematicx/G-1-work", Refused: true, Output: "blocked"})
		},
		"MeasureRequest": func(t *testing.T) {
			roundTrip(t, runner.MeasureRequest{
				Repo: "acme/widgets", Numbers: []int{7, 9}, DefaultBranch: "main",
				Authorization: "Basic a-read-key",
			})
		},
		"Measured": func(t *testing.T) {
			roundTrip(t, runner.Measured{
				Branch: "main", OriginHeadUnset: true, FetchFailure: "fatal: could not read from remote",
				PullRequests: []runner.MeasuredPullRequest{{
					Number: 7, MergeCommit: "abc1234", Title: "Add x", MergedAt: at, ChangedLines: 12,
					Failure: "diff abc1234: exit status 128",
				}},
			})
		},
		"SummaryRequest": func(t *testing.T) {
			roundTrip(t, runner.SummaryRequest{
				Ref: "G-1", Prompt: []byte("Summarize the diff.\n+caf\xe9 in Latin-1\n"), TimeLimit: time.Minute,
			})
		},
		"TurnRequest": func(t *testing.T) {
			roundTrip(t, runner.TurnRequest{
				RunID: 7, Ref: "G-1", SpawnRunID: 8, Provider: factory.ProviderCodex, Model: "gpt-5", Prompt: "Build it.",
				Session: "s-1", AllowedTools: []string{"Edit"}, MCPURL: "http://127.0.0.1:1/mcp/7",
				TimeLimit: time.Hour, Authorization: "Basic run-key", Read: true,
			})
		},
		"Event": func(t *testing.T) {
			roundTrip(t, runner.Event{
				Outputs: []runner.Output{{
					Kind: runner.Tools, Text: "Reading", At: at,
					Tools: []runner.ToolCall{{
						ID: "t1", Name: "Read", Arg: "main.go", Detail: "12 lines", State: "done", Input: `{"file_path":"main.go"}`,
						InputCut: 1, Output: "package main\n", OutputCut: 2, Waiting: true,
					}},
				}},
				Session: "s-1",
			})
		},
		"TurnEnd": func(t *testing.T) {
			roundTrip(t, runner.TurnEnd{
				StartFailure: "claude is not on PATH",
				Usage: factory.Usage{
					InputTokens: 1, OutputTokens: 2, CacheReadTokens: 3, CacheCreationTokens: 4,
				},
				SawResult: true, Session: "s-1", LastMessage: "Done.", ResultError: "max turns", ExitFailed: true,
				ExitReason: "exit status 1", ResumeRefused: true, RefusalReason: "no such session", TimedOut: true,
			})
		},
		"Repos": func(t *testing.T) {
			roundTrip(t, []string{"acme/widgets", "acme/gadgets"})
		},
		"MergedSubtasks": func(t *testing.T) {
			roundTrip(t, map[int]bool{3: true, 12: true, 140: true})
		},
		"SaveDesignFile content": func(t *testing.T) {
			roundTrip(t, []byte{0x89, 'P', 'N', 'G', 0xff, 0xfe, 0x01})
		},
		"Diff": func(t *testing.T) {
			roundTrip(t, []byte("+caf\xe9 in Latin-1\n-\xff\n"))
		},
	}

	for name, check := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// When it is marshaled through encoding/json and back
			// Then it is as it was, every field filled
			check(t)
		})
	}
}
