package run_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/store"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/workitem"
)

// resumableClaude puts a claude first on PATH that prints the init line of testdata/success.jsonl, then runs onResume
// when called with --resume and asks the person "Which colour?" otherwise, and prints that stream's result line.
func resumableClaude(t *testing.T, runner *run.Runner, onResume string) {
	t.Helper()
	askingClaude(t, runner, `if [ -n "$resume" ]; then
`+onResume+`
else
  tool ask_person '{"question":"Which colour?"}'
fi`)
}

// parkG1 runs the runner once, so G-1's agent asks the person and its run waits.
func parkG1(t *testing.T, f fixture) {
	t.Helper()
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if d := detail(t, f.store); d.Run.Status != run.Waiting {
		t.Fatalf("G-1 run = %+v, want waiting", d.Run)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func TestReply_ResumesTheSessionWithTheEscapedReplyAndItsFinishMovesTheWorkItemOn(t *testing.T) {
	t.Parallel()

	// Given G-1 at implement, which leads to review, whose agent asked the person in session S and waits, and a
	// claude that records its --resume and prompt and calls finish when the prompt holds the person's reply
	f := newFixture(t, "")
	withAskPerson(f)
	stations := &f.runner.Definition.Current().Factories[0].Stations
	(*stations)[0].Next = definition.Next{Station: "review"}
	*stations = append(*stations, definition.Station{
		Name: "review", Tools: []definition.Tool{{Name: "ask_person"}}, Next: definition.Next{Station: run.End},
		Prompt: "Review it.",
	})
	dir := t.TempDir()
	resumeFile, promptFile := filepath.Join(dir, "resume"), filepath.Join(dir, "prompt")
	resumableClaude(t, f.runner, `printf '%s' "$resume" > '`+resumeFile+`'
printf '%s' "$prompt" > '`+promptFile+`'
case "$prompt" in *"<person_reply>"*) finish_ok ;; esac`)
	parkG1(t, f)

	// When the person replies to agent implement 1 and the runner runs once
	if err := f.runner.Reply(t.Context(), "G", 1, "implement", 1, "Use <b>blue</b> & bold", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then claude resumed session S with the escaped reply between the tags, the implement agent ended done for
	// review, and G-1 moved to review, where its next agent started
	if got := readFile(t, resumeFile); got != sessionOfSuccess {
		t.Errorf("--resume = %q, want %s", got, sessionOfSuccess)
	}
	wantReply := "<person_reply>\nUse &lt;b&gt;blue&lt;/b&gt; &amp; bold\n</person_reply>"
	if got := readFile(t, promptFile); !strings.Contains(got, wantReply) {
		t.Errorf("prompt = %q, want it to hold %q", got, wantReply)
	}
	implement, err := f.store.AgentRun(t.Context(), "G", 1, "implement", 1)
	if err != nil {
		t.Fatalf("read implement 1: %v", err)
	}
	if implement.Run.Status != run.Done || implement.Run.Finish.Next != "review" {
		t.Errorf("implement 1 = %+v, want done for review", implement.Run)
	}
	d := detail(t, f.store)
	if d.Item.Station != "review" || d.Run.Station != "review" || d.Run.Number != 1 {
		t.Errorf("G-1 at %s with latest run %s %d, want at review with review 1", d.Item.Station, d.Run.Station,
			d.Run.Number)
	}
}

func TestReply_StoresTheReplyButWaitsForAFreeSlotBeforeResuming(t *testing.T) {
	t.Parallel()

	// Given max_working 1, G-1 waiting for a reply, and G-2 whose claude holds the one slot until released
	f := newFixture(t, "")
	withAskPerson(f)
	f.runner.MaxWorking = 1
	dir := t.TempDir()
	started, release := filepath.Join(dir, "g2-started"), filepath.Join(dir, "release")
	resumedAfterRelease := filepath.Join(dir, "resumed-after-release")
	askingClaude(t, f.runner, `if [ -n "$resume" ]; then
  [ -e '`+release+`' ] && touch '`+resumedAfterRelease+`'
  finish_ok
else
  case "$prompt" in
    *"# Another"*)
      touch '`+started+`'
      while [ ! -e '`+release+`' ]; do sleep 0.01; done
      finish_ok ;;
    *) tool ask_person '{"question":"Which colour?"}' ;;
  esac
fi`)
	parkG1(t, f)
	_, err := f.store.InsertWorkItem(t.Context(), workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 8, Author: "octocat", CreatedAt: now.Add(-time.Hour),
		}, ticket.InProgress),
		Title: "Another", Body: "More.",
		Station: "implement", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("insert work item: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- f.runner.RunOnce(t.Context()) }()
	if err := waitForFile(started); err != nil {
		t.Fatal(err)
	}

	// When the person replies to G-1's agent while G-2 holds the slot
	if err := f.runner.Reply(t.Context(), "G", 1, "implement", 1, "Blue.", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}

	// Then the reply entry is stored and G-1 still waits; once G-2 is released, G-1 resumes after it and ends done
	d := detail(t, f.store)
	if last := d.Entries[len(d.Entries)-1]; d.Run.Status != run.Waiting || last.Kind != run.KindReply {
		t.Errorf("G-1 run %s with last entry %s, want waiting with the reply entry last", d.Run.Status, last.Kind)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if d := detail(t, f.store); d.Run.Status != run.Done {
		t.Errorf("G-1 run = %+v, want done", d.Run)
	}
	if _, err := os.Stat(resumedAfterRelease); err != nil {
		t.Errorf("G-1 resumed before G-2 was released: %v", err)
	}
}

func TestReply_AResumedRunThatAsksAgainWaitsWithTheSecondQuestion(t *testing.T) {
	t.Parallel()

	// Given G-1 waiting for a reply, and a claude that asks a second question when resumed
	f := newFixture(t, "")
	withAskPerson(f)
	resumableClaude(t, f.runner, `tool ask_person '{"question":"Which shade of blue?"}'`)
	parkG1(t, f)

	// When the person replies and the runner runs once
	if err := f.runner.Reply(t.Context(), "G", 1, "implement", 1, "Blue.", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run waits again with the second question
	if d := detail(t, f.store); d.Run.Status != run.Waiting || d.Run.Question != "Which shade of blue?" {
		t.Errorf("run = %+v, want waiting with the second question", d.Run)
	}
}

func TestReply_RefusesTheParkedTurnsMCPTokenAfterTheResumeAndAcceptsTheNewOne(t *testing.T) {
	t.Parallel()

	// Given G-1 waiting for a reply, its asking turn's MCP config noted, and a claude that, resumed, calls finish with
	// the noted config, records how that ended, then calls finish with its own
	f := newFixture(t, "")
	withAskPerson(f)
	dir := t.TempDir()
	oldConfig, oldExit := filepath.Join(dir, "old-config"), filepath.Join(dir, "old-exit")
	askingClaude(t, f.runner, `if [ -n "$resume" ]; then
  (mcp_config=$(cat '`+oldConfig+`'); finish_ok)
  echo $? > '`+oldExit+`'
  finish_ok
else
  printf '%s' "$mcp_config" > '`+oldConfig+`'
  tool ask_person '{"question":"Which colour?"}'
fi`)
	parkG1(t, f)

	// When the person replies and the runner runs once
	if err := f.runner.Reply(t.Context(), "G", 1, "implement", 1, "Blue.", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the call with the old token failed, and the finish with the new one ended the run done
	if got := strings.TrimSpace(readFile(t, oldExit)); got != "9" {
		t.Errorf("finish with the old token exited %s, want 9 for a refused call", got)
	}
	if d := detail(t, f.store); d.Run.Status != run.Done {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestReply_AnswersErrNotWaitingForARunThatIsNotWaiting(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run ended done
	f := newFixture(t, "")
	fakeClaude(t, f.runner, "")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// When the person replies to its agent
	err := f.runner.Reply(t.Context(), "G", 1, "implement", 1, "Blue.", nil)

	// Then it answers ErrNotWaiting and stores no reply entry
	if !errors.Is(err, run.ErrNotWaiting) {
		t.Errorf("Reply = %v, want ErrNotWaiting", err)
	}
	if replies := entriesOfKind(t, detail(t, f.store), run.KindReply); len(replies) != 0 {
		t.Errorf("reply entries = %v, want none", replies)
	}
}

func TestReply_AnswersNotFoundForAnUnknownAgent(t *testing.T) {
	t.Parallel()

	// Given G-1 waiting for a reply
	f := newFixture(t, "")
	withAskPerson(f)
	resumableClaude(t, f.runner, "finish_ok")
	parkG1(t, f)

	// When the person replies to agent implement 2, which G-1 has not had
	err := f.runner.Reply(t.Context(), "G", 1, "implement", 2, "Blue.", nil)

	// Then it answers the store's not-found error
	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Reply = %v, want ErrNotFound", err)
	}
}
