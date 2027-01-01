package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/gateway"
)

func runCommand(args ...string) (code int, stdout, stderr string) {
	return runCommandWithInput("", args...)
}

func runCommandWithInput(input string, args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	code = run(args, strings.NewReader(input), &out, &errOut, logger)
	return code, out.String(), errOut.String()
}

func TestCheck_PrintsOkForAFolderThatReads(t *testing.T) {
	// Given the minimal example folder
	dir := filepath.Join("..", "..", "examples", "minimal")

	// When checking it
	code, stdout, _ := runCommand("check", dir)

	// Then it prints ok with the folder, then the labels the repo needs, and exits 0
	want := "ok " + dir + "\n" +
		"labels " + dir + ":\n" +
		"  factory:answer\n" +
		"  factory:done\n" +
		"  factory:minimal\n" +
		"  factory:subissue-done\n" +
		"  ready\n"
	if code != 0 || stdout != want {
		t.Errorf("check = %d, %q; want 0, %q", code, stdout, want)
	}
}

func TestCheck_PassesTheFullExampleWhoseBuildStationAnswersReviewThreads(t *testing.T) {
	// Given the full example folder
	dir := filepath.Join("..", "..", "examples", "full")

	// When checking it and reading its build station
	code, stdout, stderr := runCommand("check", dir)
	def, err := definition.Read(dir)

	// Then the check passes and build may answer inside a review thread
	if code != 0 || !strings.HasPrefix(stdout, "ok "+dir+"\n") {
		t.Fatalf("check = %d, stdout %q, stderr %q; want 0 and ok", code, stdout, stderr)
	}
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	var tools []string
	for _, factory := range def.Factories {
		for _, station := range factory.Stations {
			if factory.Key == "full" && station.Name == "build" {
				for _, tool := range station.Tools {
					tools = append(tools, tool.Name)
				}
			}
		}
	}
	if !slices.Contains(tools, "answer_thread") {
		t.Errorf("build tools = %v; want answer_thread among them", tools)
	}
}

func TestFullExample_BuildAnswersTheThreadsAReviewSendsBackAndReviewSkipsThreadsItAnswered(t *testing.T) {
	// Given the full example's definition
	def, err := definition.Read(filepath.Join("..", "..", "examples", "full"))
	if err != nil {
		t.Fatalf("Read: %v", err)
	}

	// When reading build's section for a review's findings and review's instructions
	var build, review string
	for _, factory := range def.Factories {
		for _, station := range factory.Stations {
			if factory.Key == "full" && station.Name == "build" {
				build = promptSection(station.Prompt, "## Changes requested by review")
			}
			if factory.Key == "full" && station.Name == "review" {
				review = station.Prompt
			}
		}
	}

	// Then build answers the threads a review sends back, and review counts no thread the factory answered last
	if !strings.Contains(build, "`answer_thread`") {
		t.Errorf("build's section for a review's findings = %q; want it to answer threads with answer_thread", build)
	}
	if !strings.Contains(review, "kind=thread-answer") {
		t.Errorf("review's prompt names no thread-answer marker; want it to skip threads the factory answered last")
	}
}

// promptSection returns the part of prompt from heading up to the next heading of the same level.
func promptSection(prompt, heading string) string {
	_, rest, found := strings.Cut(prompt, heading+"\n")
	if !found {
		return ""
	}
	section, _, _ := strings.Cut(rest, "\n## ")
	return section
}

func TestFullFlow_ATicketGoesToAMergedPullRequestWithNoCallOfTheEngineOnTheGatewaysListener(t *testing.T) {
	// Given a home that may merge acme/widgets, whose minimal factory builds issue 7 on its branch and opens its PR at
	// build, then merges it at merge, a fake GitHub that admits issue 7 as M-1 and merges PR #5, a claude that commits
	// and calls open_pr at build and merge_pr at merge, and a gateway listener that refuses the engine's gateway API
	clone := gitClone(t)
	home := t.TempDir()
	token := tokenLine.FindString(mustInit(t, "--home", home, "--repo", clone, "--github", "acme/widgets", "--yes"))
	var stations string
	rewriteConfig(t, home, func(c *config.Config) {
		c.MayMerge = []string{"acme/widgets"}
		stations = filepath.Join(c.Definition, "factories", "minimal", "stations")
	})
	if err := os.Remove(filepath.Join(stations, "answer.md")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, stations, "build.md", "---\nstarts_on: { label: ready }\ntools: [Bash, open_pr]\nnext: merge\n---\n"+
		"Build the widget and open its pull request.\n")
	writeFile(t, stations, "merge.md", "---\ntools: [merge_pr]\nnext: { to: end, requires: {} }\n---\n"+
		"Merge the pull request.\n")
	fakeGitHub := &mergingGitHub{origin: cloneOrigin(config.Repo{Path: clone})}
	gitHubServer := httptest.NewServer(fakeGitHub)
	t.Cleanup(gitHubServer.Close)
	stream, err := filepath.Abs(filepath.Join("..", "..", "internal", "engine", "testdata", "success.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	fakeClaudeOnPath(t, fakeclaude.Header(t)+`case "$prompt" in
*"Build the widget and open its pull request."*)
  echo widget > widget.txt && git add widget.txt &&
    git -c user.name=test -c user.email=test commit --quiet -m "Add a widget" || exit 7
  tool open_pr '{}' ;;
*) tool merge_pr '{}' ;;
esac
finish_ok; cat '`+stream+"'")
	listenerWatch := &gatewayListenerWatch{t: t}
	base, _ := startWithOptions(t, startOptions{
		gitHubGitURL: cloneOrigin, home: home, pollInterval: 10 * time.Millisecond,
		github:          gateway.Tokens{GitHubURL: gitHubServer.URL, Main: staticToken("t")},
		gatewayListener: listenerWatch.wrap,
	})

	// When the engine runs M-1 until it ends
	cookie := signInCookie(t, base, token)
	detail := getDetail(t, base, cookie)
	for deadline := time.Now().Add(15 * time.Second); detail.Status != "done"; detail = getDetail(t, base, cookie) {
		if detail.Status == "failed" || time.Now().After(deadline) {
			_, unknown := fakeGitHub.recorded()
			t.Fatalf("M-1 did not end done; it reads %+v; GitHub got unknown requests %v", detail, unknown)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Then PR #5 was squash-merged once at the commit build pushed, GitHub got only requests it knows, git reached the
	// gateway's listener, and no call of the engine's gateway API did
	merges, unknown := fakeGitHub.recorded()
	head := fakeGitHub.headCommit()
	if head == "" {
		t.Errorf("PR #5 has no head commit on origin; want build's commit pushed there")
	}
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": head}}, merges); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
	if len(unknown) != 0 {
		t.Errorf("GitHub got requests it does not know: %v", unknown)
	}
	if got := listenerWatch.gitIn.Load(); got == 0 {
		t.Errorf("git requests on the gateway's listener = 0, want at least one")
	}
	if got := listenerWatch.engineAPI.Load(); got != 0 {
		t.Errorf("requests under /gateway/v1/ on the gateway's listener = %d, want 0", got)
	}
}

func TestCheck_FailsOnAStationThatOpensAPRWithoutAWorktree(t *testing.T) {
	// Given a station whose only tool is open_pr
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolor: red\n")
	writeFile(t, dir, "factories/minimal/stations/ship.md",
		"---\nstarts_on: { label: ready }\ntools: [open_pr]\nnext: end\n---\nS.\n")

	// When checking it
	code, stdout, stderr := runCommand("check", dir)

	// Then it names the station file and tools on stderr, prints no labels, and exits 1
	want := filepath.Join(dir, "factories/minimal/stations/ship.md") +
		": tools: open_pr needs a worktree: add Edit, Write or Bash\n"
	if code != 1 || stdout != "" || stderr != want {
		t.Errorf("check = %d, stdout %q, stderr %q; want 1, empty, %q", code, stdout, stderr, want)
	}
}

func TestCheck_FailsOnAStationThatListsReviewPRWithoutPostsAs(t *testing.T) {
	// Given a review station listing review_pr with no posts_as
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolor: red\n")
	writeFile(t, dir, "factories/minimal/stations/review.md",
		"---\nstarts_on: { label: ready }\ntools: [read_pr, review_pr]\nnext: end\n---\nR.\n")

	// When checking it without a home
	code, stdout, stderr := runCommand("check", dir)

	// Then it names the station file and posts_as with the reason on stderr, and exits 1
	prefix := filepath.Join(dir, "factories/minimal/stations/review.md") + ": posts_as: review_pr needs posts_as"
	if code != 1 || stdout != "" || !strings.HasPrefix(stderr, prefix) ||
		!strings.Contains(stderr, "login that opened the pull request") {
		t.Errorf("check = %d, stdout %q, stderr %q; want 1 with prefix %q and the reason", code, stdout, stderr, prefix)
	}
}

// writeMergeFactory writes a factory whose station check reviews and whose station merge lists merge_pr with next.
func writeMergeFactory(t *testing.T, dir, next string) {
	t.Helper()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolor: red\n")
	writeFile(t, dir, "factories/minimal/stations/check.md",
		"---\nstarts_on: { label: ready }\ntools: [read_pr]\nnext: merge\n---\nC.\n")
	writeFile(t, dir, "factories/minimal/stations/merge.md", "---\ntools: [merge_pr]\n"+next+"\n---\nM.\n")
}

func TestCheck_FailsOnAMergeStationWhoseExitToEndHasNoRequiresAndPrintsTheConditions(t *testing.T) {
	// Given a merge station whose exit to end leaves out requires, in a factory whose review station is check
	dir := t.TempDir()
	writeMergeFactory(t, dir, "next: { merged: end, conflict: check }")

	// When checking it
	code, stdout, stderr := runCommand("check", dir)

	// Then it names the file and key and prints the three conditions ready to paste, and exits 1
	prefix := filepath.Join(dir, "factories/minimal/stations/merge.md") + ": next.merged: "
	block := "next:\n  merged:\n    to: end\n    requires:\n      passed: [check]\n      threads_answered: true\n" +
		"      checks_passed: true\n"
	if code != 1 || stdout != "" || !strings.HasPrefix(stderr, prefix) || !strings.HasSuffix(stderr, block) {
		t.Errorf("check = %d, stdout %q, stderr %q; want 1 with prefix %q and ending %q", code, stdout, stderr, prefix, block)
	}
}

func TestCheck_PassesAMergeStationOnceThePrintedConditionsArePasted(t *testing.T) {
	// Given a merge station whose exit to end carries the conditions check printed
	dir := t.TempDir()
	writeMergeFactory(t, dir, "next:\n  merged:\n    to: end\n    requires:\n      passed: [check]\n"+
		"      threads_answered: true\n      checks_passed: true\n  conflict: check")

	// When checking it
	code, stdout, stderr := runCommand("check", dir)

	// Then it passes
	if code != 0 || !strings.HasPrefix(stdout, "ok "+dir+"\n") {
		t.Errorf("check = %d, stdout %q, stderr %q; want 0 and ok", code, stdout, stderr)
	}
}

func TestCheck_PassesAMergeStationWhoseExitToEndHasAnEmptyRequires(t *testing.T) {
	// Given a merge station whose single exit to end is written with requires: {}
	dir := t.TempDir()
	writeMergeFactory(t, dir, "next: { to: end, requires: {} }")

	// When checking it
	code, stdout, stderr := runCommand("check", dir)

	// Then it passes
	if code != 0 || !strings.HasPrefix(stdout, "ok "+dir+"\n") {
		t.Errorf("check = %d, stdout %q, stderr %q; want 0 and ok", code, stdout, stderr)
	}
}

func TestCheck_FailsNamingAFolderThatDoesNotExist(t *testing.T) {
	// Given a folder that does not exist
	dir := filepath.Join(t.TempDir(), "does-not-exist")

	// When checking it
	code, _, stderr := runCommand("check", dir)

	// Then it names the folder on stderr and exits 1
	if code != 1 || !strings.Contains(stderr, dir) {
		t.Errorf("check = %d, stderr %q; want 1 and the folder named", code, stderr)
	}
}

func TestCheck_PrintsEveryProblemAndFails(t *testing.T) {
	// Given a definition with a fault in factory.yaml and another in a station
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolour: red\n")
	writeFile(t, dir, "factories/minimal/stations/answer.md", "---\nstarts_on: { label: ready }\n---\nA.\n")

	// When checking it
	code, stdout, stderr := runCommand("check", dir)

	// Then it prints each problem as folder and file, key and message on stderr, no ok, and exits 1
	want := filepath.Join(dir, "factories/minimal/factory.yaml") + ": color: required key is missing\n" +
		filepath.Join(dir, "factories/minimal/factory.yaml") + ": colour: unknown key\n" +
		filepath.Join(dir, "factories/minimal/stations/answer.md") + ": next: required key is missing\n"
	if code != 1 || stdout != "" || stderr != want {
		t.Errorf("check = %d, stdout %q, stderr %q; want 1, empty, %q", code, stdout, stderr, want)
	}
}

func TestCheck_NamesTheDefinitionOfEachProblemAcrossTwoDefinitions(t *testing.T) {
	// Given two definitions with the same fault in the same relative file
	first, second := t.TempDir(), t.TempDir()
	for _, dir := range []string{first, second} {
		writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\n")
		writeFile(t, dir, "factories/minimal/stations/a.md", "---\nstarts_on: { label: ready }\nnext: end\n---\nA.\n")
	}

	// When checking both, as check does for every folder under examples/
	var stdout, stderr bytes.Buffer
	code := check(checkOptions{now: time.Now}, []string{first, second}, &stdout, &stderr, slog.New(slog.DiscardHandler))

	// Then each problem names its own definition folder
	want := filepath.Join(first, "factories/minimal/factory.yaml") + ": color: required key is missing\n" +
		filepath.Join(second, "factories/minimal/factory.yaml") + ": color: required key is missing\n"
	if code != 1 || stderr.String() != want {
		t.Errorf("check = %d, stderr %q; want 1, %q", code, stderr.String(), want)
	}
}

func TestCheck_FailsOnTwoFactoriesWhoseLettersMakeOneRef(t *testing.T) {
	cases := []struct {
		name          string
		first, second string
	}{
		{name: "the same letter", first: "F", second: "F"},
		{name: "letters that differ only in case", first: "g", second: "G"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given two factories whose letters would both make the same refs
			dir := t.TempDir()
			writeFile(t, dir, "factories/feature/factory.yaml", "name: Feature\nletter: "+tc.first+"\ncolor: red\n")
			writeFile(t, dir, "factories/feature/stations/a.md", "---\nstarts_on: { label: ready }\nnext: end\n---\nA.\n")
			writeFile(t, dir, "factories/fix/factory.yaml", "name: Fix\nletter: "+tc.second+"\ncolor: blue\n")
			writeFile(t, dir, "factories/fix/stations/a.md", "---\nstarts_on: { label: fix }\nnext: end\n---\nA.\n")

			// When checking it
			code, stdout, stderr := runCommand("check", dir)

			// Then it prints on stderr that the second factory's letter is also used by the first, and exits 1
			wantPrefix := filepath.Join(dir, "factories/fix/factory.yaml") + ": letter: "
			if code != 1 || stdout != "" || !strings.HasPrefix(stderr, wantPrefix) ||
				!strings.Contains(stderr, "is also used by factory") {
				t.Errorf("check = %d, stdout %q, stderr %q; want 1 and the letter problem", code, stdout, stderr)
			}
		})
	}
}

func TestCheck_FailsOnAWaitsForValueThatIsNotImplemented(t *testing.T) {
	// Given a station that waits for a spec PR to merge
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolor: red\n")
	writeFile(t, dir, "factories/minimal/stations/spec.md",
		"---\nstarts_on: { label: ready }\nwaits_for: spec_pr_merged\nnext: end\n---\nS.\n")

	// When checking it
	code, stdout, stderr := runCommand("check", dir)

	// Then it prints the file, waits_for and that the value is not implemented yet, and exits 1
	want := filepath.Join(dir, "factories/minimal/stations/spec.md") + ": waits_for: spec_pr_merged is not implemented yet\n"
	if code != 1 || stdout != "" || stderr != want {
		t.Errorf("check = %d, stdout %q, stderr %q; want 1, empty, %q", code, stdout, stderr, want)
	}
}

func TestCheck_FailsOnAWaitStationWithTools(t *testing.T) {
	// Given a front-matter-only wait station that lists a tool
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolor: red\n")
	writeFile(t, dir, "factories/minimal/stations/answer.md", "---\nstarts_on: { label: ready }\nnext: approve\n---\nA.\n")
	writeFile(t, dir, "factories/minimal/stations/approve.md", "---\nwaits_for: person_approval\ntools: [Bash]\nnext: end\n---\n")

	// When checking it
	code, stdout, stderr := runCommand("check", dir)

	// Then it prints the wait station's file and the tools key, and exits 1
	wantPrefix := filepath.Join(dir, "factories/minimal/stations/approve.md") + ": tools: a wait station has no agent"
	if code != 1 || stdout != "" || !strings.HasPrefix(stderr, wantPrefix) {
		t.Errorf("check = %d, stdout %q, stderr %q; want 1, empty, prefix %q", code, stdout, stderr, wantPrefix)
	}
}

func TestCheck_RefusesABadScheduleWithItsMessage(t *testing.T) {
	tests := []struct {
		schedule string
		want     string
	}{
		{"0 9 * *", `must be a five-field cron string such as "0 6 * * *" or a macro such as @daily, got "0 9 * *"`},
		{"0 25 * * *", `is not a valid cron string "0 25 * * *": hour 25 is out of range 0-23`},
		{"0 0 30 2 *", `"0 0 30 2 *" never runs`},
		{"* * * * *", "can run twice within 1 minutes"},
		{"0,3 * * * *", "can run twice within 3 minutes"},
	}
	for _, tt := range tests {
		t.Run(tt.schedule, func(t *testing.T) {
			// Given a station that starts on the schedule
			dir := writeScheduledDefinition(t, "schedule: \""+tt.schedule+"\"")

			// When checking it
			code, stdout, stderr := runCommand("check", dir)

			// Then it prints the problem under starts_on.schedule with the message and exits 1
			prefix := filepath.Join(dir, "factories/minimal/stations/nightly.md") + ": starts_on.schedule: starts_on schedule "
			if code != 1 || stdout != "" || !strings.HasPrefix(stderr, prefix) || !strings.Contains(stderr, tt.want) {
				t.Errorf("check = %d, stdout %q, stderr %q; want 1 and %q", code, stdout, stderr, tt.want)
			}
		})
	}
}

func TestCheck_LoadsASchedule(t *testing.T) {
	for _, text := range []string{"*/5 * * * *", "@daily"} {
		t.Run(text, func(t *testing.T) {
			// Given a station that starts on the schedule
			dir := writeScheduledDefinition(t, "schedule: \""+text+"\"")

			// When checking it
			code, stdout, stderr := runCommand("check", dir)

			// Then it prints ok and exits 0
			if code != 0 || !strings.HasPrefix(stdout, "ok "+dir+"\n") {
				t.Errorf("check = %d, stdout %q, stderr %q; want 0 and ok", code, stdout, stderr)
			}
		})
	}
}

func TestCheck_RefusesReposWithoutASchedule(t *testing.T) {
	// Given a station that names repos and starts on a label
	dir := writeScheduledDefinition(t, "label: ready, repos: [acme/widgets]")

	// When checking it
	code, stdout, stderr := runCommand("check", dir)

	// Then it prints the problem under starts_on.repos and exits 1
	prefix := filepath.Join(dir, "factories/minimal/stations/nightly.md") + ": starts_on.repos: "
	if code != 1 || stdout != "" || !strings.HasPrefix(stderr, prefix) {
		t.Errorf("check = %d, stdout %q, stderr %q; want 1 and prefix %q", code, stdout, stderr, prefix)
	}
}

func TestCheck_WithAHomeRefusesARepoTheConfigDoesNotServe(t *testing.T) {
	// Given a home serving only acme/widgets and a schedule on acme/other
	home := writeCheckHome(t, "")
	dir := writeScheduledDefinition(t, "schedule: \"@daily\", repos: [acme/other]")

	// When checking it with the home
	code, stdout, stderr := runCommand("check", "--home", home, dir)

	// Then it prints the problem naming the repo and exits 1
	prefix := filepath.Join(dir, "factories/minimal/stations/nightly.md") + ": starts_on.repos: "
	if code != 1 || stdout != "" || !strings.HasPrefix(stderr, prefix) || !strings.Contains(stderr, "acme/other") {
		t.Errorf("check = %d, stdout %q, stderr %q; want 1 naming acme/other", code, stdout, stderr)
	}
}

func TestCheck_WithAHomeRefusesAPostsAsTheConfigDoesNotName(t *testing.T) {
	// Given a home naming no identities and a station posting as vega
	home := writeCheckHome(t, "")
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolor: red\n")
	writeFile(t, dir, "factories/minimal/stations/review.md",
		"---\nstarts_on: { label: ready }\nnext: end\nposts_as: vega\n---\nR.\n")

	// When checking it with the home
	code, stdout, stderr := runCommand("check", "--home", home, dir)

	// Then it prints the problem under posts_as naming the station, the identity and both files it may go in, and exits 1
	prefix := filepath.Join(dir, "factories/minimal/stations/review.md") + ": posts_as: "
	if code != 1 || stdout != "" || !strings.HasPrefix(stderr, prefix) || !strings.Contains(stderr, "review") ||
		!strings.Contains(stderr, "vega") || !strings.Contains(stderr, "config.yaml") ||
		!strings.Contains(stderr, config.GatewayFile) {
		t.Errorf("check = %d, stdout %q, stderr %q; want 1 naming review, vega and both files", code, stdout, stderr)
	}
}

func TestCheck_WithAGatewaysFolderTakesAPostsAsItsGatewayYAMLNames(t *testing.T) {
	// Given a home naming no identities, its gateway's folder naming altair, and a station posting as altair
	home := writeCheckHome(t, "")
	gatewayDir := gatewayFolder(t, "http://engine.internal:7243",
		"identities:\n  altair: { token_env: ALTAIR_GITHUB_TOKEN }\n")
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolor: red\n")
	writeFile(t, dir, "factories/minimal/stations/review.md",
		"---\nstarts_on: { label: ready }\nnext: end\nposts_as: altair\n---\nR.\n")

	// When checking it with the home and the gateway's folder
	code, stdout, stderr := runCommand("check", "--home", home, "--gateway", gatewayDir, dir)

	// Then it prints ok and exits 0
	if code != 0 || !strings.HasPrefix(stdout, "ok "+dir+"\n") {
		t.Errorf("check = %d, stdout %q, stderr %q; want 0 and ok", code, stdout, stderr)
	}
}

func TestCheck_WithAGatewaysFolderTakesAPostsAsAMergeKeyBringsIn(t *testing.T) {
	// Given a gateway's folder whose identities get altair through a YAML merge key, and a station posting as altair
	home := writeCheckHome(t, "")
	gatewayDir := gatewayFolder(t, "http://engine.internal:7243", "identities:\n"+
		"  vega: { token_env: VEGA_GITHUB_TOKEN }\n"+
		"  <<: { altair: { token_env: ALTAIR_GITHUB_TOKEN } }\n")
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolor: red\n")
	writeFile(t, dir, "factories/minimal/stations/review.md",
		"---\nstarts_on: { label: ready }\nnext: end\nposts_as: altair\n---\nR.\n")

	// When checking it with the home and the gateway's folder
	code, stdout, stderr := runCommand("check", "--home", home, "--gateway", gatewayDir, dir)

	// Then it prints ok and exits 0
	if code != 0 || !strings.HasPrefix(stdout, "ok "+dir+"\n") {
		t.Errorf("check = %d, stdout %q, stderr %q; want 0 and ok", code, stdout, stderr)
	}
}

func TestCheck_RefusesAGatewayThatDoesNotServeARepoOfTheConfig(t *testing.T) {
	// Given a home listing acme/widgets, a gateway's folder listing only acme/other, and a valid definition
	home := writeCheckHome(t, "")
	gatewayDir := t.TempDir()
	writeFile(t, gatewayDir, config.GatewayFile, "engine: http://engine.internal:7243\nrepos: [acme/other]\n")
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolor: red\n")
	writeFile(t, dir, "factories/minimal/stations/review.md", "---\nstarts_on: { label: ready }\nnext: end\n---\nR.\n")

	// When checking it with the home and the gateway's folder
	code, stdout, stderr := runCommand("check", "--home", home, "--gateway", gatewayDir, dir)

	// Then it names the repo and exits 1
	if code != 1 || stdout != "" || !strings.Contains(stderr, "the gateway does not serve acme/widgets") {
		t.Errorf("check = %d, stdout %q, stderr %q; want 1 naming acme/widgets", code, stdout, stderr)
	}
}

func TestCheck_WithAHomeRefusesAToolOfAnMCPServerTheConfigDoesNotName(t *testing.T) {
	// Given a home naming no MCP servers and a station using every tool of sentry
	home := writeCheckHome(t, "")
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolor: red\n")
	writeFile(t, dir, "factories/minimal/stations/triage.md",
		"---\nstarts_on: { label: ready }\ntools: [sentry/*]\nnext: end\n---\nT.\n")

	// When checking it with the home
	code, stdout, stderr := runCommand("check", "--home", home, dir)

	// Then it prints the problem under tools naming the station and the server, and exits 1
	prefix := filepath.Join(dir, "factories/minimal/stations/triage.md") + ": tools: "
	if code != 1 || stdout != "" || !strings.HasPrefix(stderr, prefix) || !strings.Contains(stderr, "station triage") ||
		!strings.Contains(stderr, "MCP server sentry") {
		t.Errorf("check = %d, stdout %q, stderr %q; want 1 naming triage and sentry under %q", code, stdout, stderr, prefix)
	}
}

func writeJiraCheckHome(t *testing.T, statuses string) (home, dir string) {
	t.Helper()
	home = writeCheckHome(t, "")
	f, err := os.OpenFile(filepath.Join(home, "config.yaml"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString("jira:\n  site: https://acme.atlassian.net\n  projects:\n" +
		"    - { key: ABC, repo: acme/widgets, statuses: " + statuses + " }\n")
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	dir = t.TempDir()
	writeFile(t, dir, "factories/full/factory.yaml", "name: Full\nletter: F\ncolor: red\n")
	writeFile(t, dir, "factories/full/stations/build.md", "---\nstarts_on: { label: ready }\nnext: review\n---\nB.\n")
	writeFile(t, dir, "factories/full/stations/review.md", "---\nnext: end\n---\nR.\n")
	return home, dir
}

func TestCheck_WithAHomeRefusesAJiraStatusForAStationNoFactoryHas(t *testing.T) {
	// Given a home whose jira project ABC names reviw in its statuses, and a factory with build and review
	home, dir := writeJiraCheckHome(t, "{ build: In Progress, reviw: In Review }")

	// When checking the definition with the home
	code, stdout, stderr := runCommand("check", "--home", home, dir)

	// Then it exits 1 naming the project and reviw
	if code != 1 || stdout != "" || !strings.Contains(stderr, "project ABC") || !strings.Contains(stderr, "reviw") {
		t.Errorf("check = %d, stdout %q, stderr %q; want 1 naming ABC and reviw", code, stdout, stderr)
	}
}

func TestCheck_WithAHomeTakesJiraStatusesForTheFactorysStationsAndEnd(t *testing.T) {
	// Given a home whose jira project ABC names build, review and end, and a factory with build and review
	home, dir := writeJiraCheckHome(t, "{ build: In Progress, review: In Review, end: Done }")

	// When checking the definition with the home
	code, stdout, stderr := runCommand("check", "--home", home, dir)

	// Then it prints ok and exits 0
	if code != 0 || !strings.HasPrefix(stdout, "ok "+dir+"\n") {
		t.Errorf("check = %d, stdout %q, stderr %q; want 0 and ok", code, stdout, stderr)
	}
}

func TestCheck_WithAHomeRefusesAnApprovedNameTheConfigDoesNotName(t *testing.T) {
	// Given a home naming no identities and a station whose exit requires vega's approval
	home := writeCheckHome(t, "")
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolor: red\n")
	writeFile(t, dir, "factories/minimal/stations/review.md",
		"---\nstarts_on: { label: ready }\nnext: { to: end, requires: { approved: [vega] } }\n---\nR.\n")

	// When checking it with the home
	code, stdout, stderr := runCommand("check", "--home", home, dir)

	// Then it prints the problem under the exit's approved key naming vega, and exits 1
	prefix := filepath.Join(dir, "factories/minimal/stations/review.md") + ": next.requires.approved: "
	if code != 1 || stdout != "" || !strings.HasPrefix(stderr, prefix) || !strings.Contains(stderr, "vega") {
		t.Errorf("check = %d, stdout %q, stderr %q; want 1 naming vega under %q", code, stdout, stderr, prefix)
	}
}

func TestCheck_PrintsTheNextThreeRunsInTheHomesScheduleZone(t *testing.T) {
	// Given a home with schedule_zone Europe/Stockholm and a station that runs at nine
	home := writeCheckHome(t, "Europe/Stockholm")
	dir := writeScheduledDefinition(t, "schedule: \"0 9 * * *\", repos: [acme/widgets]")
	now := func() time.Time { return time.Date(2026, 3, 28, 12, 0, 0, 0, time.UTC) }

	// When checking it with the home at noon UTC on 28 March 2026
	var stdout, stderr bytes.Buffer
	code := check(checkOptions{home: home, now: now}, []string{dir}, &stdout, &stderr, slog.New(slog.DiscardHandler))

	// Then after ok it prints the next three nine o'clocks in Stockholm, across the change to summer time
	want := "ok " + dir + "\nschedule nightly (0 9 * * *, Europe/Stockholm): " +
		"2026-03-29T09:00:00+02:00, 2026-03-30T09:00:00+02:00, 2026-03-31T09:00:00+02:00\n"
	if code != 0 || !strings.HasPrefix(stdout.String(), want) {
		t.Errorf("check = %d, stdout %q, stderr %q; want 0 and prefix %q", code, stdout.String(), stderr.String(), want)
	}
}

func TestCheck_PrintsTheNextThreeRunsInUTCWithoutAHomeConfig(t *testing.T) {
	// Given a home without config.yaml and a station that runs at nine
	home := t.TempDir()
	dir := writeScheduledDefinition(t, "schedule: \"0 9 * * *\"")
	now := func() time.Time { return time.Date(2026, 3, 28, 12, 0, 0, 0, time.UTC) }

	// When checking it with the home
	var stdout, stderr bytes.Buffer
	code := check(checkOptions{home: home, now: now}, []string{dir}, &stdout, &stderr, slog.New(slog.DiscardHandler))

	// Then after ok it prints the next three nine o'clocks in UTC
	want := "ok " + dir + "\nschedule nightly (0 9 * * *, UTC): " +
		"2026-03-29T09:00:00Z, 2026-03-30T09:00:00Z, 2026-03-31T09:00:00Z\n"
	if code != 0 || !strings.HasPrefix(stdout.String(), want) {
		t.Errorf("check = %d, stdout %q, stderr %q; want 0 and prefix %q", code, stdout.String(), stderr.String(), want)
	}
}

// writeScheduledDefinition writes a one-station definition whose station nightly has the given starts_on entries.
func writeScheduledDefinition(t *testing.T, startsOn string) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolor: red\n")
	writeFile(t, dir, "factories/minimal/stations/nightly.md", "---\nstarts_on: { "+startsOn+" }\nnext: end\n---\nN.\n")
	return dir
}

// writeCheckHome writes a home whose config serves only acme/widgets, in zone when it is not empty.
func writeCheckHome(t *testing.T, zone string) string {
	t.Helper()
	home := t.TempDir()
	cfg := config.Config{
		Repos:           []config.Repo{{Path: t.TempDir(), GitHub: "acme/widgets"}},
		Definition:      filepath.Join(home, "definition"),
		SessionIdleDays: 90,
		MaxWorking:      2,
		ScheduleZone:    zone,
	}
	if err := config.Write(filepath.Join(home, "config.yaml"), cfg); err != nil {
		t.Fatal(err)
	}
	return home
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRun_PrintsUsageForAnUnknownSubcommand(t *testing.T) {
	// Given an unknown subcommand
	args := []string{"frobnicate"}

	// When running it
	code, _, stderr := runCommand(args...)

	// Then it prints usage and exits 2
	if code != 2 || !strings.Contains(stderr, "usage:") {
		t.Errorf("run = %d, stderr %q; want 2 and usage", code, stderr)
	}
}

func TestRun_PrintsUsageWithoutASubcommand(t *testing.T) {
	// Given no arguments
	var args []string

	// When running
	code, _, stderr := runCommand(args...)

	// Then it prints usage and exits 2
	if code != 2 || !strings.Contains(stderr, "usage:") {
		t.Errorf("run = %d, stderr %q; want 2 and usage", code, stderr)
	}
}

func TestStart_RefusesAStationPostingAsAnIdentityTheConfigDoesNotName(t *testing.T) {
	// Given a home whose config names identity altair and whose station posts as vega
	home := t.TempDir()
	definitionDir := filepath.Join(home, "definition")
	cfg := config.Config{
		Repos:           []config.Repo{{Path: t.TempDir(), GitHub: "acme/widgets"}},
		Definition:      definitionDir,
		SessionIdleDays: 90,
		MaxWorking:      2,
		Identities:      map[string]config.Identity{"altair": {TokenEnv: "ALTAIR_GITHUB_TOKEN"}},
	}
	if err := config.Write(filepath.Join(home, "config.yaml"), cfg); err != nil {
		t.Fatal(err)
	}
	writeFile(t, definitionDir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolor: red\n")
	writeFile(t, definitionDir, "factories/minimal/stations/review.md",
		"---\nstarts_on: { label: ready }\nnext: end\nposts_as: vega\n---\nR.\n")

	// When starting the home
	code, _, stderr := runCommand("start", "--home", home)

	// Then it exits non-zero naming the station and vega
	if code == 0 || !strings.Contains(stderr, "station review") || !strings.Contains(stderr, "vega") {
		t.Errorf("start = %d, stderr %q; want non-zero naming station review and vega", code, stderr)
	}
}

// startWithIdentities starts a fresh home on acme/widgets whose main token is "main-token" and whose identities read
// their tokens from the named environment variables, against a fake GitHub whose viewer answers each token's login
// from logins and 401 to any other token. It returns once start returns, or stops it once it lists issues.
func startWithIdentities(t *testing.T, identities, env, logins map[string]string) startResult {
	t.Helper()
	return startWithIdentitiesUntil(t, identities, env, logins, identityStart{lists: 1}).startResult
}

// identityStart is how startWithIdentitiesUntil's fake GitHub differs from startWithIdentities'.
type identityStart struct {
	// downOnce holds the tokens whose first viewer read is answered 503.
	downOnce map[string]bool
	// lists is how many issue listings start is let make before it is stopped.
	lists int
	// aliceIssue lists #7, labelled factory:minimal and ready by alice, a trusted login.
	aliceIssue bool
}

// identityStartResult is a start's result and the writes it sent to GitHub's repos, as "METHOD path".
type identityStartResult struct {
	startResult
	writes []string
}

// startWithIdentitiesUntil is startWithIdentities with the fake GitHub that how describes.
func startWithIdentitiesUntil(t *testing.T, identities, env, logins map[string]string, how identityStart,
) identityStartResult {
	t.Helper()
	var mu sync.Mutex
	down := maps.Clone(how.downOnce)
	var writes []string
	lists := how.lists
	home := t.TempDir()
	mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")
	rewriteConfig(t, home, func(cfg *config.Config) {
		cfg.TrustedLogins = []string{"alice"}
		cfg.Identities = map[string]config.Identity{}
		for name, variable := range identities {
			cfg.Identities[name] = config.Identity{TokenEnv: variable}
		}
	})
	for variable, token := range env {
		t.Setenv(variable, token)
	}
	listed := make(chan struct{}, lists)
	fakeGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/graphql":
			fields := strings.Fields(r.Header.Get("Authorization"))
			login, ok := "", len(fields) > 0
			if ok {
				token := fields[len(fields)-1]
				mu.Lock()
				wasDown := down[token]
				delete(down, token)
				mu.Unlock()
				if wasDown {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				login, ok = logins[token]
			}
			if !ok {
				http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"data":{"viewer":{"login":"`+login+`"}}}`)
			return
		case "/repos/acme/widgets/issues":
			select {
			case listed <- struct{}{}:
			default:
			}
			if how.aliceIssue {
				_, _ = io.WriteString(w, `[{"number":7,"title":"T","labels":[{"name":"factory:minimal"},{"name":"ready"}]}]`)
				return
			}
		case "/repos/acme/widgets/issues/7/events":
			_, _ = io.WriteString(w, `[`+
				`{"event":"labeled","label":{"name":"factory:minimal"},"actor":{"login":"alice"},"created_at":"2026-01-01T00:00:00Z"},`+
				`{"event":"labeled","label":{"name":"ready"},"actor":{"login":"alice"},"created_at":"2026-01-01T00:00:00Z"}]`)
			return
		}
		if r.Method != http.MethodGet && r.URL.Path != "/graphql" {
			mu.Lock()
			writes = append(writes, r.Method+" "+r.URL.Path)
			mu.Unlock()
		}
		_, _ = io.WriteString(w, "[]")
	}))
	t.Cleanup(fakeGitHub.Close)
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	opts := startOptions{
		gitHubGitURL: cloneOrigin,
		home:         home, github: gateway.Tokens{GitHubURL: fakeGitHub.URL, Main: staticToken("main-token")},
		pollInterval: 10 * time.Millisecond,
	}
	var out, errOut bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- serveHome(ctx, opts, func(string) (net.Listener, error) { return listener, nil }, &out, &errOut,
			slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()
	result := func(code int) identityStartResult {
		mu.Lock()
		defer mu.Unlock()
		return identityStartResult{
			startResult: startResult{code: code, stdout: out.String(), stderr: errOut.String()},
			writes:      slices.Clone(writes),
		}
	}
	for range lists {
		select {
		case code := <-done:
			return result(code)
		case <-listed:
		}
	}
	cancel()
	return result(<-done)
}

func TestStart_RefusesAnIdentityWhoseLoginIsTheMainLogin(t *testing.T) {
	// Given identity altair whose token's login is the main token's login in another case
	identities := map[string]string{"altair": "ALTAIR_GITHUB_TOKEN"}
	env := map[string]string{"ALTAIR_GITHUB_TOKEN": "altair-token"}
	logins := map[string]string{"main-token": "factory-bot", "altair-token": "Factory-Bot"}

	// When starting
	result := startWithIdentities(t, identities, env, logins)

	// Then it exits non-zero with stderr naming altair and the login
	if result.code == 0 || !strings.Contains(result.stderr, "altair") ||
		!strings.Contains(result.stderr, "Factory-Bot") {
		t.Errorf("start = %d, stderr %q; want non-zero naming altair and Factory-Bot", result.code, result.stderr)
	}
}

func TestStart_RefusesTwoIdentitiesSharingALoginInDifferentCase(t *testing.T) {
	// Given identities altair and vega whose tokens' logins are review-bot and Review-Bot
	identities := map[string]string{"altair": "ALTAIR_GITHUB_TOKEN", "vega": "VEGA_GITHUB_TOKEN"}
	env := map[string]string{"ALTAIR_GITHUB_TOKEN": "altair-token", "VEGA_GITHUB_TOKEN": "vega-token"}
	logins := map[string]string{"main-token": "factory-bot", "altair-token": "review-bot", "vega-token": "Review-Bot"}

	// When starting
	result := startWithIdentities(t, identities, env, logins)

	// Then it exits non-zero with stderr naming both identities and the login
	if result.code == 0 || !strings.Contains(result.stderr, "altair") || !strings.Contains(result.stderr, "vega") ||
		!strings.Contains(strings.ToLower(result.stderr), "review-bot") {
		t.Errorf("start = %d, stderr %q; want non-zero naming altair, vega and review-bot", result.code, result.stderr)
	}
}

func TestStart_StartsWithIdentitiesOfDistinctLogins(t *testing.T) {
	// Given identities altair and vega whose tokens' logins differ from each other and from the main login
	identities := map[string]string{"altair": "ALTAIR_GITHUB_TOKEN", "vega": "VEGA_GITHUB_TOKEN"}
	env := map[string]string{"ALTAIR_GITHUB_TOKEN": "altair-token", "VEGA_GITHUB_TOKEN": "vega-token"}
	logins := map[string]string{"main-token": "factory-bot", "altair-token": "altair-bot", "vega-token": "vega-bot"}

	// When starting until it polls GitHub's issues
	result := startWithIdentities(t, identities, env, logins)

	// Then it exits 0 once stopped, with nothing on stderr
	if result.code != 0 || result.stderr != "" {
		t.Errorf("start = %d, stderr %q; want 0 and empty stderr", result.code, result.stderr)
	}
}

func TestStart_RefusesAnIdentityWhoseTokenGitHubRefusesWithoutPrintingTheToken(t *testing.T) {
	// Given identity altair whose token GitHub answers 401
	identities := map[string]string{"altair": "ALTAIR_GITHUB_TOKEN"}
	env := map[string]string{"ALTAIR_GITHUB_TOKEN": "altair-secret-token"}
	logins := map[string]string{"main-token": "factory-bot"}

	// When starting
	result := startWithIdentities(t, identities, env, logins)

	// Then it exits non-zero naming altair, and stderr does not hold the token
	if result.code == 0 || !strings.Contains(result.stderr, "altair") ||
		strings.Contains(result.stderr, "altair-secret-token") {
		t.Errorf("start = %d, stderr %q; want non-zero naming altair without its token", result.code, result.stderr)
	}
}

func TestStart_RefusesOnceAnIdentitysLoginReadLaterIsTheMainLogin(t *testing.T) {
	// Given identity altair whose login GitHub first answers 503 for, and then as the main token's login
	identities := map[string]string{"altair": "ALTAIR_GITHUB_TOKEN"}
	env := map[string]string{"ALTAIR_GITHUB_TOKEN": "altair-token"}
	logins := map[string]string{"main-token": "factory-bot", "altair-token": "factory-bot"}

	// When starting and letting it poll a few times
	result := startWithIdentitiesUntil(t, identities, env, logins,
		identityStart{downOnce: map[string]bool{"altair-token": true}, lists: 5})

	// Then it warns of the unknown login, and exits non-zero naming altair and the login once it is read
	if !strings.Contains(result.stderr, "could not learn identity altair") {
		t.Errorf("stderr %q, want the warning naming altair", result.stderr)
	}
	if result.code == 0 || !strings.Contains(result.stderr, "identity altair has the GitHub login factory-bot") {
		t.Errorf("start = %d, stderr %q; want non-zero naming altair and factory-bot", result.code, result.stderr)
	}
}

func TestStart_KeepsRunningOnceAnIdentitysLoginReadLaterIsDistinct(t *testing.T) {
	// Given identity altair whose login GitHub first answers 503 for, and then as altair-bot
	identities := map[string]string{"altair": "ALTAIR_GITHUB_TOKEN"}
	env := map[string]string{"ALTAIR_GITHUB_TOKEN": "altair-token"}
	logins := map[string]string{"main-token": "factory-bot", "altair-token": "altair-bot"}

	// When starting and letting it poll a few times
	result := startWithIdentitiesUntil(t, identities, env, logins,
		identityStart{downOnce: map[string]bool{"altair-token": true}, lists: 5})

	// Then it is still running when stopped and exits 0, having only warned of the unknown login
	if result.code != 0 || strings.Contains(result.stderr, "refuse") {
		t.Errorf("start = %d, stderr %q; want 0 without a refusal", result.code, result.stderr)
	}
}

func TestStart_StartsNoWorkOnAPersonsLabelWhenAnIdentitysLoginReadLaterIsTheMainLogin(t *testing.T) {
	// Given #7 labelled by trusted alice, and identity altair whose login GitHub first answers 503 for, and then as
	// the main token's login
	identities := map[string]string{"altair": "ALTAIR_GITHUB_TOKEN"}
	env := map[string]string{"ALTAIR_GITHUB_TOKEN": "altair-token"}
	logins := map[string]string{"main-token": "factory-bot", "altair-token": "factory-bot"}

	// When starting and letting it poll a few times
	result := startWithIdentitiesUntil(t, identities, env, logins,
		identityStart{downOnce: map[string]bool{"altair-token": true}, lists: 5, aliceIssue: true})

	// Then it refuses naming altair, having written nothing to GitHub for #7
	if result.code == 0 || !strings.Contains(result.stderr, "identity altair has the GitHub login factory-bot") {
		t.Errorf("start = %d, stderr %q; want non-zero naming altair and factory-bot", result.code, result.stderr)
	}
	if len(result.writes) != 0 {
		t.Errorf("writes to GitHub = %q, want none", result.writes)
	}
}

func TestStart_StartsWorkOnAPersonsLabelOnceAnIdentitysLoginReadLaterIsDistinct(t *testing.T) {
	// Given #7 labelled by trusted alice, and identity altair whose login GitHub first answers 503 for, and then as
	// altair-bot
	identities := map[string]string{"altair": "ALTAIR_GITHUB_TOKEN"}
	env := map[string]string{"ALTAIR_GITHUB_TOKEN": "altair-token"}
	logins := map[string]string{"main-token": "factory-bot", "altair-token": "altair-bot"}

	// When starting and letting it poll a few times
	result := startWithIdentitiesUntil(t, identities, env, logins,
		identityStart{downOnce: map[string]bool{"altair-token": true}, lists: 5, aliceIssue: true})

	// Then #7 is admitted, which puts its station's label on it
	if !slices.Contains(result.writes, "POST /repos/acme/widgets/issues/7/labels") {
		t.Errorf("writes to GitHub = %q, want #7's labels written", result.writes)
	}
}

func TestCheck_WithAGatewaysFolderAndAHomeWithoutConfigNamesTheMissingFile(t *testing.T) {
	// Given a home without config.yaml, a gateway's folder, and a valid definition
	home := t.TempDir()
	gatewayDir := gatewayFolder(t, "http://engine.internal:7243", "")
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolor: red\n")
	writeFile(t, dir, "factories/minimal/stations/review.md", "---\nstarts_on: { label: ready }\nnext: end\n---\nR.\n")

	// When checking it with the home and the gateway's folder
	code, stdout, stderr := runCommand("check", "--home", home, "--gateway", gatewayDir, dir)

	// Then it exits 1 naming the home's config.yaml
	if code != 1 || stdout != "" || !strings.Contains(stderr, filepath.Join(home, "config.yaml")) {
		t.Errorf("check = %d, stdout %q, stderr %q; want 1 naming the missing config.yaml", code, stdout, stderr)
	}
}
