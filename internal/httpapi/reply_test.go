package httpapi_test

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
)

// postReply posts body to the reply path of agent station number of ref with a session, and returns the status and
// the response body.
func postReply(t *testing.T, f fixture, ref, station, number, body string) (int, string) {
	t.Helper()
	path := "/api/work-items/" + ref + "/agents/" + station + "/" + number + "/reply"
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.server.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	cookie := sessionCookie(t, f.server)
	req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	resp, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read POST %s: %v", path, err)
	}
	return resp.StatusCode, strings.TrimSpace(string(answer))
}

func TestReplyToAgent_AcceptsAReplyToAWaitingAgentAndStoresItsEntry(t *testing.T) {
	t.Parallel()

	// Given G-1 whose agent implement 1 waits for the person
	f := newServer(t)
	parkRun(t, f, insertRunningRun(t, f))

	// When replying to it
	status, body := postReply(t, f, "G-1", "implement", "1", `{"text":"Use Save."}`)

	// Then it answers 202 and the agent's run ends with the reply entry
	if status != http.StatusAccepted {
		t.Errorf("POST reply = %d %s, want 202", status, body)
	}
	d := detailOf(t, f)
	last := d.Run.Entries[len(d.Run.Entries)-1]
	if diff := cmp.Diff(map[string]any{"kind": "reply", "text": "Use Save.", "at": "2026-12-16T09:00:00Z"},
		last); diff != "" {
		t.Errorf("last entry (-want +got):\n%s", diff)
	}
}

func TestReplyToAgent_AnswersBadRequestForATextThatIsMissingEmptyTooLongOrMalformed(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"missing":   `{}`,
		"empty":     `{"text":""}`,
		"blank":     `{"text":"  "}`,
		"too long":  `{"text":"` + strings.Repeat("ä", 20_001) + `"}`,
		"malformed": `{"text":`,
		"trailing":  `{"text":"yes"}junk`,
		"two":       `{"text":"yes"}{"text":"no"}`,
		"not text":  `{"text":7}`,
	}
	for name, reply := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given G-1 whose agent implement 1 waits for the person
			f := newServer(t)
			parkRun(t, f, insertRunningRun(t, f))

			// When replying with the body
			status, body := postReply(t, f, "G-1", "implement", "1", reply)

			// Then it answers 400 and the run still waits without a reply entry
			if status != http.StatusBadRequest {
				t.Errorf("POST reply = %d %s, want 400", status, body)
			}
			d := detailOf(t, f)
			if kinds := entryKinds(d); d.Status != "needs-input" || kinds[len(kinds)-1] != factory.KindQuestion {
				t.Errorf("G-1 %s with entries %v, want needs-input ending with the question", d.Status, kinds)
			}
		})
	}
}

func TestReplyToAgent_AcceptsAReplyOf20000Characters(t *testing.T) {
	t.Parallel()

	// Given G-1 whose agent implement 1 waits for the person
	f := newServer(t)
	parkRun(t, f, insertRunningRun(t, f))

	// When replying with 20,000 characters
	status, body := postReply(t, f, "G-1", "implement", "1", `{"text":"`+strings.Repeat("ä", 20_000)+`"}`)

	// Then it answers 202
	if status != http.StatusAccepted {
		t.Errorf("POST reply = %d %s, want 202", status, body)
	}
}

func TestReplyToAgent_AnswersConflictForARunningAgent(t *testing.T) {
	t.Parallel()

	// Given G-1 whose agent implement 1 is running
	f := newServer(t)
	insertRunningRun(t, f)

	// When replying to it
	status, body := postReply(t, f, "G-1", "implement", "1", `{"text":"Use Save."}`)

	// Then it answers 409 not waiting for a reply
	if status != http.StatusConflict || body != `{"error":"not waiting for a reply"}` {
		t.Errorf("POST reply = %d %s, want 409 not waiting for a reply", status, body)
	}
}

func TestReplyToAgent_AnswersConflictForADoneAgent(t *testing.T) {
	t.Parallel()

	// Given G-1 whose agent implement 1 ended done
	f := newServer(t)
	insertDoneRun(t, f)

	// When replying to it
	status, body := postReply(t, f, "G-1", "implement", "1", `{"text":"Use Save."}`)

	// Then it answers 409 not waiting for a reply
	if status != http.StatusConflict || body != `{"error":"not waiting for a reply"}` {
		t.Errorf("POST reply = %d %s, want 409 not waiting for a reply", status, body)
	}
}

func TestReplyToAgent_AnswersNotFoundForAnUnknownAgentOrWorkItem(t *testing.T) {
	t.Parallel()
	cases := map[string]struct{ ref, station, number string }{
		"unknown number":    {"G-1", "implement", "2"},
		"unknown station":   {"G-1", "review", "1"},
		"unknown work item": {"G-9", "implement", "1"},
		"number not valid":  {"G-1", "implement", "x"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given G-1 whose agent implement 1 waits for the person
			f := newServer(t)
			parkRun(t, f, insertRunningRun(t, f))

			// When replying to the agent
			status, body := postReply(t, f, c.ref, c.station, c.number, `{"text":"Use Save."}`)

			// Then it answers 404
			if status != http.StatusNotFound {
				t.Errorf("POST reply = %d %s, want 404", status, body)
			}
		})
	}
}

func TestReplyToAgent_StreamsTheReplyEntryThenTheRunningStatusAfterTheQuestionAndWaiting(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run asked a question in a claude session and waits, a runner whose claude waits for a gate, and
	// G-1's event stream open past its stored events up to the waiting status
	f := newServer(t)
	runner, gate := newStreamRunner(t, f)
	runID, _, err := f.store.StartRun(t.Context(), "G", 1, start, entry(t, factory.KindIssue, factory.IssueData{
		Title: "Label the button", Body: "The save button has no label.", Label: "ready", At: "2026-12-16T09:00:00Z",
	}, start))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if err := f.store.SetRunSession(t.Context(), runID, "session-1"); err != nil {
		t.Fatalf("set session: %v", err)
	}
	parkRun(t, f, runID)
	_, _, stream := openEvents(t, f, "/api/work-items/G-1/events")
	var events []streamEvent
	for len(events) == 0 || events[len(events)-1].Type != "status" {
		e, ok := stream.next()
		if !ok {
			t.Fatalf("the stream ended after %+v", events)
		}
		events = append(events, e)
	}

	// When replying to the agent and letting the runner resume it
	status, body := postReply(t, f, "G-1", "implement", "1", `{"text":"Use Save."}`)
	ran := make(chan error, 1)
	go func() { ran <- runner.RunOnce(t.Context()) }()
	ranErr := sync.OnceValue(func() error { return <-ran })
	t.Cleanup(func() {
		openGate(t, gate)
		_ = ranErr()
	})
	for range 2 {
		e, ok := stream.next()
		if !ok {
			t.Fatalf("the stream ended after %+v", events)
		}
		events = append(events, e)
	}

	// Then the reply answers 202, and the stream sends the question, the waiting status, the reply entry and the
	// running status, in that order and with increasing seq
	if status != http.StatusAccepted {
		t.Errorf("POST reply = %d %s, want 202", status, body)
	}
	want := []kindAndStatus{
		{Type: "entry", Kind: factory.KindQuestion},
		{Type: "status", Status: "waiting"},
		{Type: "entry", Kind: factory.KindReply},
		{Type: "status", Status: "running"},
	}
	if diff := cmp.Diff(want, kindsOf(events[len(events)-4:])); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
	assertIncreasingSeq(t, events)
}
