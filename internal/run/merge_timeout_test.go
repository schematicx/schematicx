package run_test

import (
	"strings"
	"testing"
	"time"
)

// hangingMerge is a checks fixture whose GitHub never answers a request for path, and whose GitHub requests each give
// up after 50ms.
func hangingMerge(t *testing.T, path string) (fixture, *mergeGitHub) {
	t.Helper()
	gh := &mergeGitHub{hangs: map[string]bool{path: true}}
	f := checksFixture(t, gh, time.Minute)
	f.runner.GitHubRequestTimeout = 50 * time.Millisecond
	return f, gh
}

func TestMergePR_AnswersWhenReadingThePullRequestHangs(t *testing.T) {
	// Given GitHub never answers the read of pull request #5
	f, gh := hangingMerge(t, "/repos/acme/widgets/pulls/5")

	// When the agent calls merge_pr
	start := time.Now()
	answer := callMergePR(t, f, 5, "{}")
	took := time.Since(start)

	// Then it answers within a second that no answer came and nothing merged, and asked GitHub for no merge
	if took > time.Second {
		t.Errorf("merge_pr took %s, want under a second", took)
	}
	want := "merge_pr could not read GitHub: the request for pull request #5 got no answer within 50ms; nothing was " +
		"merged. Call merge_pr again. Do not work around this."
	if !answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want an error %q", answer, want)
	}
	if puts := gh.mergesAsked(); len(puts) != 0 {
		t.Errorf("merges asked = %v, want none", puts)
	}
}

func TestMergePR_AnswersWhenReadingAGateHangs(t *testing.T) {
	tests := []struct {
		name, path, what string
	}{
		{"repo.yaml", "/repos/acme/widgets/contents/.factory/repo.yaml", "the repository settings"},
		{"checks", "/repos/acme/widgets/commits/abc/check-runs", "the checks on pull request #5"},
		{"files", "/repos/acme/widgets/pulls/5/files", "the files of pull request #5"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given GitHub never answers the read of the gate
			f, gh := hangingMerge(t, tt.path)

			// When the agent calls merge_pr
			start := time.Now()
			answer := callMergePR(t, f, 5, "{}")
			took := time.Since(start)

			// Then it answers within a second that the read got no answer and nothing merged, and asked for no merge
			if took > time.Second {
				t.Errorf("merge_pr took %s, want under a second", took)
			}
			want := "the request for " + tt.what + " got no answer within 50ms; nothing was merged"
			if !answer.IsError || !strings.Contains(answer.Text, want) {
				t.Errorf("answer = %+v, want an error containing %q", answer, want)
			}
			if puts := gh.mergesAsked(); len(puts) != 0 {
				t.Errorf("merges asked = %v, want none", puts)
			}
		})
	}
}
