package runner_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/runner"
)

func TestWorkDo_CallsTheMethodItsKindNamesAndAnswersItsResult(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		req  runner.ActionRequest
		// want is the answer expected once the action ran on the work item's worktree main.
		want func(t *testing.T, main string) runner.ActionAnswer
	}{
		{
			name: "exists",
			req:  runner.ActionRequest{Kind: runner.ActionExists, Ref: "G-30"},
			want: func(*testing.T, string) runner.ActionAnswer { return runner.ActionAnswer{Bool: true} },
		},
		{
			name: "exists of a spawn without a worktree",
			req:  runner.ActionRequest{Kind: runner.ActionExists, Ref: "G-30", SpawnRunID: 9},
			want: func(*testing.T, string) runner.ActionAnswer { return runner.ActionAnswer{} },
		},
		{
			name: "head",
			req:  runner.ActionRequest{Kind: runner.ActionHead, Ref: "G-30"},
			want: func(t *testing.T, main string) runner.ActionAnswer {
				return runner.ActionAnswer{Text: strings.TrimSpace(gitIn(t, main, []string{"rev-parse", "HEAD"}))}
			},
		},
		{
			name: "merged subtasks before any merge",
			req:  runner.ActionRequest{Kind: runner.ActionMergedSubtasks, Repo: "o/r", Ref: "G-30"},
			want: func(*testing.T, string) runner.ActionAnswer { return runner.ActionAnswer{Merged: map[int]bool{}} },
		},
		{
			name: "merge spawn",
			req: runner.ActionRequest{Kind: runner.ActionMergeSpawn, Merge: runner.MergeRequest{
				Repo: "o/r", Ref: "G-30", SpawnRunID: 3, Branch: "schematicx/G-30-spawn", Number: 7, Title: "Add b",
			}},
			want: func(t *testing.T, main string) runner.ActionAnswer {
				short := gitIn(t, main, []string{"rev-parse", "--short", "HEAD"})
				return runner.ActionAnswer{Merge: runner.MergeResult{Commit: short}}
			},
		},
		{
			name: "unknown kind",
			req:  runner.ActionRequest{Kind: "nope", Ref: "G-30"},
			want: func(*testing.T, string) runner.ActionAnswer {
				return runner.ActionAnswer{Failure: `unknown action kind "nope"`}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// Given the work item G-30's worktree and a spawn's branch holding a commit it lacks
			f, main, spawn := mergeSetup(t, "G-30", 3, "schematicx/G-30-spawn")
			writeFile(t, filepath.Join(spawn, "b.txt"), "b\n")
			gitIn(t, spawn, []string{"add", "b.txt"}, append(commitArgs, "add b"))
			work := &runner.Work{Home: f.Home, Clones: f.Clones}

			// When the action is done
			got := work.Do(t.Context(), tt.req)

			// Then it answers the method's result
			if diff := cmp.Diff(tt.want(t, main), got); diff != "" {
				t.Errorf("answer (-want +got):\n%s", diff)
			}
		})
	}
}
