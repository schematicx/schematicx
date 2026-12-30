package engine_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// hangingMerge is a checks fixture whose GitHub never answers a request for path, and whose GitHub requests each give
// up, as after their limit of 50ms, once such a request arrives.
func hangingMerge(t *testing.T, path string) (fixture, *mergeGitHub) {
	t.Helper()
	gh := &mergeGitHub{hangs: map[string]bool{path: true}}
	return timingOutAtHangs(t, gh), gh
}

// timingOutAtHangs is a checks fixture on gh whose GitHub requests have a limit of 50ms, reached only by the requests
// in flight when a request gh never answers arrives, so a slow machine cannot time out a request gh answers.
func timingOutAtHangs(t *testing.T, gh *mergeGitHub) fixture {
	t.Helper()
	f := checksFixture(t, gh)
	f.engine.GitHubRequestTimeout = 50 * time.Millisecond
	gh.onHang(f.engine.GitHubRequestsTimeOutOnCall())
	return f
}

func TestMergePR_AnswersWhenReadingThePullRequestHangs(t *testing.T) {
	t.Parallel()

	// Given GitHub never answers the read of pull request #5, the first request, under a real request limit of 50ms
	gh := &mergeGitHub{hangs: map[string]bool{"/repos/acme/widgets/pulls/5": true}}
	f := checksFixture(t, gh)
	f.engine.GitHubRequestTimeout = 50 * time.Millisecond

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then it answers that no answer came and nothing merged, and asked GitHub for no merge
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
	t.Parallel()

	tests := []struct {
		name, path, what string
	}{
		{"repo.yaml", "/repos/acme/widgets/contents/.factory/repo.yaml", "the repository settings"},
		{"checks", "/repos/acme/widgets/commits/abc/check-runs", "the checks on pull request #5"},
		{"files", "/repos/acme/widgets/pulls/5/files", "the files of pull request #5"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given GitHub never answers the read of the gate
			f, gh := hangingMerge(t, tt.path)

			// When the agent calls merge_pr
			answer := callMergePR(t, f, 5, "{}")

			// Then it answers that the read got no answer and nothing merged, and asked for no merge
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

// lostMergeFixture is a checks fixture whose GitHub never answers the merge of PR #5, ending it as lost says, and whose
// GitHub requests time out as timingOutAtHangs has them.
func lostMergeFixture(t *testing.T, lost lostMerge) (fixture, *mergeGitHub) {
	t.Helper()
	gh := &mergeGitHub{mergeLost: lost}
	return timingOutAtHangs(t, gh), gh
}

func TestMergePR_ReportsMergedWhenTheMergeWentThroughButItsAnswerWasLost(t *testing.T) {
	t.Parallel()

	// Given GitHub merges pull request #5 but never answers the merge request
	f, gh := lostMergeFixture(t, mergeApplied)

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then it answers that #5 merged, having read the pull request after asking for the merge
	want := "Merged pull request #5 by squash; its branch is kept. Now call finish."
	if answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want %q", answer, want)
	}
	requests := gh.recorded()
	put := slices.Index(requests, "PUT /repos/acme/widgets/pulls/5/merge?")
	if put < 0 || !slices.Contains(requests[put+1:], "GET /repos/acme/widgets/pulls/5?") {
		t.Errorf("requests = %v, want a GET of pull request #5 after its merge", requests)
	}
}

func TestMergePR_ReportsStillOpenWhenTheMergeRequestHangs(t *testing.T) {
	t.Parallel()

	// Given GitHub never answers the merge request of pull request #5 and does not merge it
	f, _ := lostMergeFixture(t, mergeIgnored)

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then it refuses, saying #5 may not be merged and was still open when read, and that merge_pr may be called again
	want := "pull request #5 may not be merged: GitHub gave no answer to the merge within 50ms, and the pull request " +
		"was still open when read after it. Call merge_pr again, which reads the merge state first. Do not work " +
		"around this."
	if !answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want an error %q", answer, want)
	}
}

func TestMergePR_ReportsClosedWhenTheMergeRequestHangsAndThePullRequestWasClosed(t *testing.T) {
	t.Parallel()

	// Given GitHub never answers the merge request of pull request #5, which is then closed without merging
	f, _ := lostMergeFixture(t, mergeClosed)

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then it refuses, saying #5 was closed without merging
	want := "pull request #5 was not merged: GitHub gave no answer to the merge within 50ms, and the pull request is " +
		"closed without merging"
	if !answer.IsError || !strings.Contains(answer.Text, want) {
		t.Errorf("answer = %+v, want an error containing %q", answer, want)
	}
}

func TestMergePR_ReportsTheMergeStateUnreadWhenTheMergeAndTheReadAfterItHang(t *testing.T) {
	t.Parallel()

	// Given GitHub answers neither the merge of pull request #5 nor any read of it after the merge
	f, gh := lostMergeFixture(t, mergeIgnored)
	gh.hangsAfterMerge = map[string]bool{"/repos/acme/widgets/pulls/5": true}

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then it refuses, saying the merge state could not be read and merge_pr may be called again
	want := "pull request #5 may not be merged: GitHub gave no answer to the merge within 50ms, and its merge state " +
		"could not be read: the request for pull request #5 got no answer within 50ms. Call merge_pr again, which " +
		"reads the merge state first. Do not work around this."
	if !answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want an error %q", answer, want)
	}
}

func TestMergePR_AnswersABaseModifiedRefusalWhenTheBudgetCannotHoldARetry(t *testing.T) {
	t.Parallel()

	// Given GitHub refuses every merge of PR #5 as base modified, and a budget too short for another request
	gh := &mergeGitHub{merges: []mergeReply{{405, "Base branch was modified. Review and try the merge again."}}}
	f := checksFixture(t, gh)
	// The budget leaves room for the first merge unless the reads before it take 50s, so a slow machine still asks it.
	f.engine.MergeRetryDelay = time.Minute
	f.engine.GitHubRequestTimeout = 10 * time.Second
	f.engine.MergePRLimit = 70 * time.Second

	// When the agent calls merge_pr
	start := time.Now()
	answer := callMergePR(t, f, 5, "{}")
	took := time.Since(start)

	// Then it answers the refusal without waiting for a retry, after asking one merge
	if took >= time.Minute {
		t.Errorf("merge_pr took %s, want under the minute's retry delay", took)
	}
	if asked := len(gh.mergesAsked()); asked != 1 {
		t.Errorf("merges asked = %d, want 1", asked)
	}
	want := "pull request #5 was not merged: GitHub refused the merge: 405 Base branch was modified. Review and " +
		"try the merge again. Do not work around this."
	if !answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
}

func TestMergePR_AnswersPlainlyWhenTheBudgetRunsOutDuringARead(t *testing.T) {
	t.Parallel()

	// The files read comes after other reads, so its budget is long enough that only the hanging read can reach it.
	cases := []struct {
		name   string
		path   string
		budget time.Duration
		want   string
	}{
		{
			name: "pull request", path: "/repos/acme/widgets/pulls/5", budget: 50 * time.Millisecond,
			want: "merge_pr ran out of its 50ms while reading pull request #5; nothing was merged",
		},
		{
			name: "files", path: "/repos/acme/widgets/pulls/5/files", budget: 5 * time.Second,
			want: "merge_pr ran out of its 5s while reading the files of pull request #5; nothing was merged",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Given GitHub never answers the case's read, with requests timing out after a minute and a real budget
			// that only that read can reach
			gh := &mergeGitHub{hangs: map[string]bool{tc.path: true}}
			f := checksFixture(t, gh)
			f.engine.GitHubRequestTimeout = time.Minute
			f.engine.MergePRLimit = tc.budget

			// When the agent calls merge_pr
			answer := callMergePR(t, f, 5, "{}")

			// Then it answers as an error that its time ran out while reading what hung, and nothing was merged
			if !answer.IsError || !strings.Contains(answer.Text, tc.want) {
				t.Errorf("answer = %+v, want an error containing %q", answer, tc.want)
			}
			if puts := gh.mergesAsked(); len(puts) != 0 {
				t.Errorf("merges asked = %v, want none", puts)
			}
		})
	}
}

func TestMergePR_ReportsMergedWhenGitHubAppliedTheMergeBehindA504(t *testing.T) {
	t.Parallel()

	// Given GitHub merges pull request #5 but answers the merge request with 504 Gateway Timeout
	gh := &mergeGitHub{merges: []mergeReply{{http.StatusGatewayTimeout, "Gateway Timeout"}}, appliedBehind5xx: true}
	f := checksFixture(t, gh)

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then it answers that #5 merged
	want := "Merged pull request #5 by squash; its branch is kept. Now call finish."
	if answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want %q", answer, want)
	}
}

func TestMergePR_ReportsStillOpenWhenGitHubAnswersTheMergeWithA502(t *testing.T) {
	t.Parallel()

	// Given GitHub answers the merge request of pull request #5 with 502 Bad Gateway and does not merge it
	gh := &mergeGitHub{merges: []mergeReply{{http.StatusBadGateway, "Bad Gateway"}}}
	f := checksFixture(t, gh)

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then it refuses, saying #5 may not be merged and was still open when read
	want := "pull request #5 may not be merged: GitHub answered the merge with 502 Bad Gateway, and the pull request " +
		"was still open when read after it. Call merge_pr again, which reads the merge state first. Do not work " +
		"around this."
	if !answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want an error %q", answer, want)
	}
}

func TestMergePR_AsksNoRetryWhenTheBudgetCannotHoldTheReadAfterIt(t *testing.T) {
	t.Parallel()

	// Given GitHub refuses the first merge of PR #5 as base modified, with a budget that holds one more merge request
	// and its delay but not the read of the merge state after it
	gh := &mergeGitHub{merges: []mergeReply{
		{http.StatusMethodNotAllowed, "Base branch was modified. Review and try the merge again."},
		{http.StatusOK, "Pull Request successfully merged"},
	}}
	f := checksFixture(t, gh)
	// The budget leaves room for the first merge unless the reads before it take 20s, so a slow machine still asks it.
	f.engine.MergeRetryDelay = 30 * time.Second
	f.engine.GitHubRequestTimeout = 40 * time.Second
	f.engine.MergePRLimit = 100 * time.Second

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then it answers the refusal after asking one merge
	if asked := len(gh.mergesAsked()); asked != 1 {
		t.Errorf("merges asked = %d, want 1", asked)
	}
	want := "pull request #5 was not merged: GitHub refused the merge: 405 Base branch was modified. Review and " +
		"try the merge again. Do not work around this."
	if !answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
}

func TestMergePR_AsksNoMergeWhenTheBudgetCannotHoldTheReadAfterIt(t *testing.T) {
	t.Parallel()

	// Given checks that pass and a budget shorter than a merge request and the read of the merge state after it
	gh := &mergeGitHub{}
	f := checksFixture(t, gh)
	f.engine.GitHubRequestTimeout = time.Minute
	f.engine.MergePRLimit = 90 * time.Second

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then it refuses, saying nothing was asked, and asked GitHub for no merge
	want := "nothing was asked. Call merge_pr again"
	if !answer.IsError || !strings.Contains(answer.Text, want) {
		t.Errorf("answer = %+v, want an error containing %q", answer, want)
	}
	if puts := gh.mergesAsked(); len(puts) != 0 {
		t.Errorf("merges asked = %v, want none", puts)
	}
}
