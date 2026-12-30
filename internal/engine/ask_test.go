package engine_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// sessionOfSuccess is the session id in the init line of testdata/success.jsonl.
const sessionOfSuccess = "5f2c9a3e-1b7d-4c1e-9a0b-2f6d8e4c7a10"

// withAskPerson makes f's implement station list ask_person.
func withAskPerson(f fixture) {
	station := &f.engine.Definition.Current().Factories[0].Stations[0]
	station.Tools = append(station.Tools, factory.Tool{Name: "ask_person"})
}

// askingClaude puts a claude first on PATH that prints the init line of testdata/success.jsonl, runs script and then
// prints that stream's result line.
func askingClaude(t *testing.T, eng *engine.Engine, script string) {
	t.Helper()
	stream := testdataPath(t, "success.jsonl")
	fakeClaudeScript(t, eng, "sed -n 1p '"+stream+"'\n"+script+"\nsed -n 3p '"+stream+"'")
}

func TestAskPerson_ParksTheRunAsWaitingAndFreesItsSlotForTheNextWorkItem(t *testing.T) {
	t.Parallel()

	// Given max_working 1, work items G-1 and G-2 at a station listing ask_person, and a claude that counts its calls,
	// prints its init line and asks the person
	f := newFixture(t, "")
	withAskPerson(f)
	f.setPlaces(t, 1)
	_, err := f.store.InsertWorkItem(t.Context(), factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 8, Author: "octocat", CreatedAt: now.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Another", Body: "More.",
		Station: "implement", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("insert work item: %v", err)
	}
	calls := filepath.Join(t.TempDir(), "calls")
	askingClaude(t, f.engine, "echo call >> '"+calls+"'\ntool ask_person '"+`{"question":"Which colour should it be?"}`+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1's run waits with the question and the session from its init line, its last entry is the question, it
	// has no failed entry, claude ran once per work item with no reminder turn, and G-2's run started after it
	d := detail(t, f.store)
	if d.Run.Status != factory.RunWaiting || d.Run.Question != "Which colour should it be?" ||
		d.Run.SessionID != sessionOfSuccess {
		t.Errorf("run = %+v, want waiting with the question and session %s", d.Run, sessionOfSuccess)
	}
	last := d.Entries[len(d.Entries)-1]
	if last.Kind != factory.KindQuestion {
		t.Errorf("last entry kind = %s, want question", last.Kind)
	}
	want := []map[string]string{{"text": "Which colour should it be?", "at": now.Format(time.RFC3339)}}
	if diff := cmp.Diff(want, entriesOfKind(t, d, factory.KindQuestion)); diff != "" {
		t.Errorf("question entries (-want +got):\n%s", diff)
	}
	if failed := entriesOfKind(t, d, factory.KindFailed); len(failed) != 0 {
		t.Errorf("failed entries = %v, want none", failed)
	}
	if data, err := os.ReadFile(calls); err != nil || strings.Count(string(data), "call") != 2 {
		t.Errorf("claude calls = %q, %v; want 2, one per work item", data, err)
	}
	second, err := f.store.WorkItemDetail(t.Context(), "G", 2)
	if err != nil {
		t.Fatalf("read G-2: %v", err)
	}
	if second.Run == nil || second.Run.Status != factory.RunWaiting {
		t.Errorf("G-2 run = %+v, want started and waiting", second.Run)
	}
}

func TestAskPerson_KeepsTheWorktreeOfTheWaitingRun(t *testing.T) {
	t.Parallel()

	// Given a station listing ask_person and a claude that leaves a file in its worktree and asks the person
	f := newFixture(t, "")
	withAskPerson(f)
	askingClaude(t, f.engine, "echo draft > notes.txt\ntool ask_person '"+`{"question":"Which colour?"}`+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the worktree is still there with the uncommitted file
	if data, err := os.ReadFile(filepath.Join(f.home, "checkouts", "G-1", "notes.txt")); err != nil ||
		string(data) != "draft\n" {
		t.Errorf("notes.txt = %q, %v; want the draft kept in the worktree", data, err)
	}
}

func TestAskPerson_RefusesABlankQuestionAndLeavesTheRunRunning(t *testing.T) {
	t.Parallel()

	// Given a station listing ask_person and a claude that asks a blank question, then calls finish
	f := newFixture(t, "")
	withAskPerson(f)
	out := filepath.Join(t.TempDir(), "answer")
	fakeClaude(t, f.engine, "tool ask_person '"+`{"question":"  "}`+"' '"+out+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the ask answered an error, and the run went on to end done through finish without a question
	answer := readToolAnswer(t, out)
	if !answer.IsError || answer.Content[0].Text != "question must say what you need to know" {
		t.Errorf("answer = %+v, want the error that the question must say what you need to know", answer)
	}
	if d := detail(t, f.store); d.Run.Status != factory.RunDone || d.Run.Question != "" {
		t.Errorf("run = %+v, want done with no question", d.Run)
	}
}

func TestAskPerson_CutsAQuestionOver4000CharactersThere(t *testing.T) {
	t.Parallel()

	// Given a station listing ask_person and a claude that asks a question of 5,000 characters
	f := newFixture(t, "")
	withAskPerson(f)
	question := strings.Repeat("ä", 5000)
	askingClaude(t, f.engine, "tool ask_person '"+`{"question":"`+question+`"}`+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run waits with the question's first 4,000 characters
	if d := detail(t, f.store); d.Run.Status != factory.RunWaiting || d.Run.Question != strings.Repeat("ä", 4000) {
		t.Errorf("run status %s with a question of %d characters, want waiting with 4000", d.Run.Status,
			len([]rune(d.Run.Question)))
	}
}

// waitForFile waits up to 10 seconds for path to exist, not for its content: a writer that may be seen half done
// writes to another name and moves the file to path when it is complete.
func waitForFile(path string) error {
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for %s", path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAskPerson_ASecondAskInTheSameTurnAnswersThatTheAgentAlreadyAsked(t *testing.T) {
	t.Parallel()

	// Given a store that parks a run only once a second ask has answered, and a claude that asks, then asks again
	// while the first ask is parking the run
	dir := t.TempDir()
	parking, out := filepath.Join(dir, "parking"), filepath.Join(dir, "answer")
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.parkRun = func(ctx context.Context, runID int64, question factory.Entry, text string) (int64, int64, error) {
			if err := os.WriteFile(parking, nil, 0o600); err != nil {
				return 0, 0, err
			}
			if err := waitForFile(out); err != nil {
				return 0, 0, err
			}
			return fs.Store.ParkRun(ctx, runID, question, text)
		}
	})
	withAskPerson(f)
	askingClaude(t, f.engine, "tool ask_person '"+`{"question":"First?"}`+"' &\n"+
		"while [ ! -e '"+parking+"' ]; do sleep 0.01; done\n"+
		"tool ask_person '"+`{"question":"Second?"}`+"' '"+out+"'\nwait")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the second ask answered that the agent already asked, and the run waits with the first question
	answer := readToolAnswer(t, out)
	if !answer.IsError || answer.Content[0].Text != "you already asked; end your turn" {
		t.Errorf("answer = %+v, want the error that the agent already asked", answer)
	}
	if d := detail(t, f.store); d.Run.Status != factory.RunWaiting || d.Run.Question != "First?" {
		t.Errorf("run = %+v, want waiting with the first question", d.Run)
	}
}

func TestAskPerson_AnAskAfterTheFirstHasParkedTheRunAnswersThatTheAgentAlreadyAsked(t *testing.T) {
	t.Parallel()

	// Given a station listing ask_person and a claude that asks, and once that ask has answered asks again
	f := newFixture(t, "")
	withAskPerson(f)
	out := filepath.Join(t.TempDir(), "answer")
	askingClaude(t, f.engine, "tool ask_person '"+`{"question":"First?"}`+"'\n"+
		"tool ask_person '"+`{"question":"Second?"}`+"' '"+out+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the second ask answered that the agent already asked, and the run waits with the first question
	answer := readToolAnswer(t, out)
	if !answer.IsError || answer.Content[0].Text != "you already asked; end your turn" {
		t.Errorf("answer = %+v, want the error that the agent already asked", answer)
	}
	if d := detail(t, f.store); d.Run.Status != factory.RunWaiting || d.Run.Question != "First?" {
		t.Errorf("run = %+v, want waiting with the first question", d.Run)
	}
}

func TestAskPerson_AnotherToolCalledInTheTurnAfterTheAskAnswersThatTheRunHasEnded(t *testing.T) {
	t.Parallel()

	// Given a station listing ask_person and a claude that asks, and once that ask has answered calls finish
	f := newFixture(t, "")
	withAskPerson(f)
	out := filepath.Join(t.TempDir(), "answer")
	askingClaude(t, f.engine, "tool ask_person '"+`{"question":"First?"}`+"'\n"+
		"tool finish '"+fakeclaude.OKFinishArgs+"' '"+out+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then finish answered that the run has ended, and the run still waits
	answer := readToolAnswer(t, out)
	if !answer.IsError || !strings.HasPrefix(answer.Content[0].Text, "the run has ended") {
		t.Errorf("answer = %+v, want the error that the run has ended", answer)
	}
	if d := detail(t, f.store); d.Run.Status != factory.RunWaiting {
		t.Errorf("run = %+v, want waiting", d.Run)
	}
}

func TestAskPerson_TheTokenOfAWaitingRunAnswers404(t *testing.T) {
	t.Parallel()

	// Given a station listing ask_person and a claude that notes its MCP config and asks the person, run to its end
	f := newFixture(t, "")
	withAskPerson(f)
	configFile := filepath.Join(t.TempDir(), "mcp-config")
	askingClaude(t, f.engine, `printf '%s' "$mcp_config" > '`+configFile+"'\ntool ask_person '"+`{"question":"Which colour?"}`+"'")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	config, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}

	// When calling finish at the waiting run's MCP endpoint
	url := mcpServerURL(t, []string{"--mcp-config", string(config)})
	resp, err := fakeclaude.Post(t.Context(), url, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":`+
		`{"name":"finish","arguments":`+fakeclaude.OKFinishArgs+`}}`)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	// Then it answers 404 and the run still waits
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404", resp.StatusCode)
	}
	if d := detail(t, f.store); d.Run.Status != factory.RunWaiting {
		t.Errorf("run = %+v, want waiting", d.Run)
	}
}

func TestAskPerson_RefusesWhenTheWorkItemHasMovedOffTheRunsStationAndParksNothing(t *testing.T) {
	t.Parallel()

	// Given stations implement and review that list ask_person, a store that moves G-1 to review as its run starts,
	// and a claude that asks the person
	var dbPath string
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.setRunMCPTokenHash = func(ctx context.Context, runID int64, hash string) error {
			if err := fs.Store.SetRunMCPTokenHash(ctx, runID, hash); err != nil {
				return err
			}
			db, err := sql.Open("sqlite", rawDSN(dbPath))
			if err != nil {
				return err
			}
			_, err = db.ExecContext(ctx, "UPDATE work_items SET station = 'review'")
			return errors.Join(err, db.Close())
		}
	})
	dbPath = f.dbPath
	withAskPerson(f)
	stations := &f.engine.Definition.Current().Factories[0].Stations
	*stations = append(*stations, factory.Station{
		Name: "review", Tools: []factory.Tool{{Name: "ask_person"}}, Next: factory.Next{Station: factory.End},
	})
	out := filepath.Join(t.TempDir(), "answer")
	askingClaude(t, f.engine, "tool ask_person '"+`{"question":"Which colour?"}`+"' '"+out+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the ask answered an error that the ticket has moved, and the run holds no question and does not wait
	answer := readToolAnswer(t, out)
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "the ticket has moved from Implement to Review") {
		t.Errorf("answer = %+v, want the error that the ticket has moved", answer)
	}
	d := detail(t, f.store)
	if d.Run.Status == factory.RunWaiting || d.Run.Question != "" || len(entriesOfKind(t, d, factory.KindQuestion)) != 0 {
		t.Errorf("run = %+v, want neither waiting nor a question", d.Run)
	}
}

func TestRunOnce_RunsAStationThatListsAskPerson(t *testing.T) {
	t.Parallel()

	// Given a station listing ask_person and a claude that calls finish
	f := newFixture(t, "")
	withAskPerson(f)
	fakeClaude(t, f.engine, "")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done
	if d := detail(t, f.store); d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestActiveRuns_KeepsARunParkedByAskPersonUntilItsClaudeExits(t *testing.T) {
	t.Parallel()

	// Given a station listing ask_person, and a claude that asks the person and then waits at a gate before it exits
	f := newFixture(t, "")
	withAskPerson(f)
	gate := newPauseGate(t)
	askingClaude(t, f.engine, "tool ask_person '"+`{"question":"Which colour?"}`+"'\n"+gate.script())
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(t.Context()) }()

	// When its run has been parked, then claude exits
	if _, err := os.ReadFile(gate.started); err != nil {
		t.Fatalf("wait for the agent: %v", err)
	}
	parked := detail(t, f.store).Run
	activeWhileParked := f.engine.ActiveRuns()
	if err := os.WriteFile(gate.proceed, []byte("go\n"), 0o600); err != nil {
		t.Fatalf("let the agent go on: %v", err)
	}
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	activeAfterExit := f.engine.ActiveRuns()

	// Then the parked run waits and is active until claude exits, and no run is active after
	if parked.Status != factory.RunWaiting {
		t.Errorf("run status = %s, want waiting", parked.Status)
	}
	if diff := cmp.Diff([]int64{parked.ID}, activeWhileParked); diff != "" {
		t.Errorf("active runs while claude runs (-want +got):\n%s", diff)
	}
	if len(activeAfterExit) != 0 {
		t.Errorf("active runs after claude exited = %v, want none", activeAfterExit)
	}
}
