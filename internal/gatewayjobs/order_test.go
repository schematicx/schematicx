package gatewayjobs_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/gatewayjobs"
)

// gateway takes a board's jobs one take at a time over the protocol, each take held for at most the served hold, so a
// take that finds no job the board lets out answers that none came.
type gateway struct {
	t      *testing.T
	server *httptest.Server
	takes  int64
}

func gatewayOf(t *testing.T, server *httptest.Server) *gateway {
	return &gateway{t: t, server: server}
}

// take is the job the board gives, or false when it gave none within its hold.
func (g *gateway) take() (gatewayjobs.Job, bool) {
	g.t.Helper()
	g.takes++
	body, err := json.Marshal(gatewayjobs.TakeBody{Session: "the-gateway", Take: g.takes})
	if err != nil {
		g.t.Fatal(err)
	}
	status, data := g.post("take", body)
	switch status {
	case http.StatusNoContent:
		return gatewayjobs.Job{}, false
	case http.StatusOK:
		var j gatewayjobs.Job
		if err := json.Unmarshal(data, &j); err != nil {
			g.t.Fatal(err)
		}
		return j, true
	}
	g.t.Fatalf("take answered %d: %s", status, data)
	return gatewayjobs.Job{}, false
}

// answer hands in 200 with text as the answer of j.
func (g *gateway) answer(j gatewayjobs.Job, text string) {
	g.t.Helper()
	body, err := json.Marshal(gatewayjobs.AnswerBody{
		Board: j.Board, Answer: &gatewayjobs.Answer{Status: http.StatusOK, Body: []byte(text)},
	})
	if err != nil {
		g.t.Fatal(err)
	}
	if status, data := g.post("jobs/"+strconv.FormatInt(j.ID, 10)+"/answer", body); status != http.StatusOK {
		g.t.Fatalf("answer of job %d answered %d: %s", j.ID, status, data)
	}
}

func (g *gateway) post(path string, body []byte) (int, []byte) {
	g.t.Helper()
	req, err := http.NewRequestWithContext(g.t.Context(), http.MethodPost, g.server.URL+gatewayjobs.ProtocolPath+path,
		bytes.NewReader(body))
	if err != nil {
		g.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := g.server.Client().Do(req)
	if err != nil {
		g.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		g.t.Fatal(err)
	}
	return resp.StatusCode, data
}

// sendOrdered sends a GET of path through board with OrderHeader set to order, "" for none.
func sendOrdered(ctx context.Context, board *gatewayjobs.Board, order, path string) <-chan sent {
	done := make(chan sent, 1)
	go func() {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://gateway.invalid"+path, nil)
		if err != nil {
			done <- sent{err: err}
			return
		}
		if order != "" {
			req.Header.Set(gatewayjobs.OrderHeader, order)
		}
		resp, err := (&http.Client{Transport: board}).Do(req)
		if err != nil {
			done <- sent{err: err}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		data, err := io.ReadAll(resp.Body)
		done <- sent{status: resp.StatusCode, body: string(data), err: err}
	}()
	return done
}

// onBoard sends each of orders, with its path, through board one after another, each once the one before is on the
// board, and gives what each got.
func onBoard(t *testing.T, board *gatewayjobs.Board, orders ...[2]string) []<-chan sent {
	t.Helper()
	var got []<-chan sent
	for i, o := range orders {
		got = append(got, sendOrdered(t.Context(), board, o[0], o[1]))
		if !gatewayjobs.AwaitOnBoard(t.Context(), board, i+1) {
			t.Fatalf("job %d never came on the board", i+1)
		}
	}
	return got
}

func TestBoard_HandsOutAnActionInARunsNameOnlyOnceTheRunsGrantIsAnswered(t *testing.T) {
	// Given run 7's grant and then an action in its name on the board, with no take open
	board, server := served(t, 50*time.Millisecond)
	gw := gatewayOf(t, server)
	onBoard(t, board, [2]string{gatewayjobs.GrantOf(7), "/grant"}, [2]string{gatewayjobs.InRun(7), "/action"})

	// When the gateway takes, takes again before answering the grant, and again after
	first, _ := gw.take()
	_, early := gw.take()
	gw.answer(first, "granted")
	second, late := gw.take()

	// Then the first take gets the grant, the action is not handed out before the grant is answered, and is after
	if first.Path != "/grant" || early || !late || second.Path != "/action" {
		t.Errorf("took %q, then a job %v, then %q (%v); want the grant, none, then the action", first.Path, early,
			second.Path, late)
	}
}

func TestBoard_HandsOutAnotherRunsGrantAndActionWhileARunsActionIsTaken(t *testing.T) {
	// Given run 1's action taken and not answered, and then run 2's grant and an action in its name on the board
	board, server := served(t, 50*time.Millisecond)
	gw := gatewayOf(t, server)
	slow := onBoard(t, board, [2]string{gatewayjobs.InRun(1), "/slow"})[0]
	held, _ := gw.take()
	answered := onBoard(t, board, [2]string{gatewayjobs.GrantOf(2), "/grant"}, [2]string{gatewayjobs.InRun(2), "/action"})

	// When the gateway takes and answers run 2's jobs one after another
	var took []string
	for range 2 {
		j, ok := gw.take()
		if !ok {
			break
		}
		took = append(took, j.Path)
		gw.answer(j, "done")
	}

	// Then both are carried out and answered while run 1's action is still held
	if !slices.Equal(took, []string{"/grant", "/action"}) {
		t.Fatalf("took %v while run 1's action was held, want [/grant /action]", took)
	}
	for i, got := range answered {
		if r := <-got; r.err != nil || r.body != "done" {
			t.Errorf("job %d of run 2 got %+v, want its answer", i+1, r)
		}
	}
	select {
	case r := <-slow:
		t.Errorf("run 1's held action got %+v before it was answered", r)
	default:
	}
	gw.answer(held, "slow")
}

func TestBoard_HandsOutTheEnginesOwnJobPastARunsJobsThatWait(t *testing.T) {
	// Given run 3's grant taken and not answered, an action in its name waiting for it, and then a job of the engine
	board, server := served(t, 50*time.Millisecond)
	gw := gatewayOf(t, server)
	onBoard(t, board, [2]string{gatewayjobs.GrantOf(3), "/grant"})
	grant, _ := gw.take()
	onBoard(t, board, [2]string{gatewayjobs.InRun(3), "/action"}, [2]string{"", "/own"})

	// When the gateway takes
	j, ok := gw.take()

	// Then it gets the engine's job
	if !ok || j.Path != "/own" {
		t.Errorf("took %q (%v), want the engine's /own", j.Path, ok)
	}
	gw.answer(grant, "granted")
}

func TestBoard_HandsOutARunsEndOnlyOnceItsTakenJobsAreAnswered(t *testing.T) {
	// Given an action of run 4 taken and not answered, and then the run's end on the board
	board, server := served(t, 50*time.Millisecond)
	gw := gatewayOf(t, server)
	onBoard(t, board, [2]string{gatewayjobs.InRun(4), "/action"})
	action, _ := gw.take()
	onBoard(t, board, [2]string{gatewayjobs.EndOf(4), "/end"})

	// When the gateway takes before answering the action, and again after
	_, early := gw.take()
	gw.answer(action, "done")
	end, late := gw.take()

	// Then the end is handed out only after the action is answered
	if early || !late || end.Path != "/end" {
		t.Errorf("took a job %v, then %q (%v); want none, then the end", early, end.Path, late)
	}
}

func TestBoard_RefusesARunsActionsOnceItsEndIsOnTheBoard(t *testing.T) {
	cases := []struct {
		name, end string
	}{
		{"its own end", gatewayjobs.EndOf(5)},
		{"the end of every run", gatewayjobs.EndOfAll},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Given run 5's grant taken and not answered, an action in its name waiting for it, and then c.end
			board, server := served(t, 50*time.Millisecond)
			gw := gatewayOf(t, server)
			onBoard(t, board, [2]string{gatewayjobs.GrantOf(5), "/grant"})
			grant, _ := gw.take()
			waiting := onBoard(t, board, [2]string{gatewayjobs.InRun(5), "/early"})[0]
			sendOrdered(t.Context(), board, c.end, "/end")
			early := <-waiting

			// When another action in the run's name is sent
			late := <-sendOrdered(t.Context(), board, gatewayjobs.InRun(5), "/late")

			// Then both actions are refused as the run's grant ended and not sent, and the gateway gets neither
			for name, got := range map[string]sent{"waiting": early, "late": late} {
				if !errors.Is(got.err, gatewayjobs.ErrRunEnded) || !errors.Is(got.err, gatewayjobs.ErrNotSent) {
					t.Errorf("the %s action got %+v, want gatewayjobs.ErrRunEnded and ErrNotSent", name, got)
				}
			}
			gw.answer(grant, "granted")
			if j, ok := gw.take(); !ok || j.Path != "/end" {
				t.Errorf("then took %q (%v), want the end alone", j.Path, ok)
			}
		})
	}
}

func TestBoard_LetsARunsActionsInAgainAfterAGrantThatFollowsItsEnd(t *testing.T) {
	// Given run 6's end, and then its grant, on the board
	board, server := served(t, 50*time.Millisecond)
	gw := gatewayOf(t, server)
	onBoard(t, board, [2]string{gatewayjobs.EndOf(6), "/end"}, [2]string{gatewayjobs.GrantOf(6), "/grant"})

	// When an action in its name is sent and the gateway answers each job it takes
	got := sendOrdered(t.Context(), board, gatewayjobs.InRun(6), "/action")
	var took []string
	for range 3 {
		j, ok := gw.take()
		if !ok {
			break
		}
		took = append(took, j.Path)
		gw.answer(j, "done")
	}

	// Then the action is handed out after the grant and answered
	if r := <-got; r.err != nil || !slices.Equal(took, []string{"/end", "/grant", "/action"}) {
		t.Errorf("took %v and the action got %+v, want [/end /grant /action] and its answer", took, r)
	}
}

func TestBoard_RefusesARunsActionsAgainWhenTheGrantAfterItsEndIsWithdrawn(t *testing.T) {
	// Given run 6's action taken and unanswered, then its end, then a grant whose caller gives up before it is taken
	board, server := served(t, 50*time.Millisecond)
	gw := gatewayOf(t, server)
	onBoard(t, board, [2]string{gatewayjobs.InRun(6), "/action"})
	if _, ok := gw.take(); !ok {
		t.Fatal("the action was not handed out")
	}
	onBoard(t, board, [2]string{gatewayjobs.EndOf(6), "/end"})
	ctx, cancel := context.WithCancel(t.Context())
	grant := sendOrdered(ctx, board, gatewayjobs.GrantOf(6), "/grant")
	if !gatewayjobs.AwaitOnBoard(t.Context(), board, 2) {
		t.Fatal("the grant never came on the board")
	}
	cancel()
	<-grant

	// When another action in its name is sent
	// An action let in would wait for a take; the limit turns that into a failure instead of a hang.
	lateCtx, cancelLate := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancelLate()
	got := <-sendOrdered(lateCtx, board, gatewayjobs.InRun(6), "/late")

	// Then it is refused, as the run is ended again
	if !errors.Is(got.err, gatewayjobs.ErrRunEnded) {
		t.Errorf("the late action got status %d, error %v; want gatewayjobs.ErrRunEnded", got.status, got.err)
	}
}

func TestBoard_HandsOutARunsGrantRenewalsAndEndInTheOrderAsked(t *testing.T) {
	// Given run 8's grant, renewals and end on the board, in that order
	board, server := served(t, 20*time.Millisecond)
	gw := gatewayOf(t, server)
	var orders [][2]string
	var want []string
	for i := range 20 {
		value, path := gatewayjobs.RenewOf(8), fmt.Sprintf("/renew-%d", i)
		switch i {
		case 0:
			value, path = gatewayjobs.GrantOf(8), "/grant"
		case 19:
			value, path = gatewayjobs.EndOf(8), "/end"
		}
		orders = append(orders, [2]string{value, path})
		want = append(want, path)
	}
	onBoard(t, board, orders...)

	// When the gateway takes a job, takes again before answering it, and then answers it, until none is left
	var took []string
	var handedOutEarly []string
	for {
		j, ok := gw.take()
		if !ok {
			break
		}
		took = append(took, j.Path)
		if next, early := gw.take(); early {
			handedOutEarly = append(handedOutEarly, next.Path)
		}
		gw.answer(j, "done")
	}

	// Then they reach the gateway in the order asked, none of them before the one before it is answered
	if !slices.Equal(took, want) || len(handedOutEarly) > 0 {
		t.Errorf("the gateway took\n%s\nwant\n%s\nand before an answer %v, want none", strings.Join(took, ", "),
			strings.Join(want, ", "), handedOutEarly)
	}
}

func TestBoard_HandsOutARunsEndOnceTheGatewayAnswersAnActionWhoseTakeWasLostAndWhoseCallerGaveUp(t *testing.T) {
	// Given an action of run 6 taken by take 1, whose answer the gateway never read, and whose caller then gave up
	board, server := served(t, 50*time.Millisecond)
	gw := gatewayOf(t, server)
	action := abandonedTakenAction(t, board, gw)

	// When the gateway sends take 1 again, answers the job it gets, and takes after the run's end comes on the board
	status, data := gw.post("take", []byte(`{"session":"the-gateway","take":1}`))
	var again gatewayjobs.Job
	if status == http.StatusOK {
		if err := json.Unmarshal(data, &again); err != nil {
			t.Fatal(err)
		}
		gw.answer(again, "done")
	}
	onBoard(t, board, [2]string{gatewayjobs.EndOf(6), "/end"})
	end, ok := gw.take()

	// Then the resent take gives the action again, and the end is handed out
	if status != http.StatusOK || again.ID != action.ID || !ok || end.Path != "/end" {
		t.Errorf("resent take answered %d with job %d, then took %q (%v); want 200 with job %d, then the end", status,
			again.ID, end.Path, ok, action.ID)
	}
}

func TestBoard_HoldsARunsEndWhileAnActionWhoseCallerGaveUpIsUnansweredAfterALateCopyOfItsTake(t *testing.T) {
	// Given an action of run 6 the gateway took with take 1 and carries out, whose caller then gave up
	board, server := served(t, 50*time.Millisecond)
	gw := gatewayOf(t, server)
	abandonedTakenAction(t, board, gw)

	// When a late copy of take 1 arrives and the run's end comes on the board
	gw.post("take", []byte(`{"session":"the-gateway","take":1}`))
	onBoard(t, board, [2]string{gatewayjobs.EndOf(6), "/end"})
	got, ok := gw.take()

	// Then the end is not handed out while the action is unanswered
	if ok {
		t.Errorf("took %q while the action was unanswered, want nothing", got.Path)
	}
}

// abandonedTakenAction puts an action of run 6 on board, has gw take it with its take 1, and then gives up its caller.
func abandonedTakenAction(t *testing.T, board *gatewayjobs.Board, gw *gateway) gatewayjobs.Job {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	action := sendOrdered(ctx, board, gatewayjobs.InRun(6), "/action")
	if !gatewayjobs.AwaitOnBoard(t.Context(), board, 1) {
		t.Fatal("the action never came on the board")
	}
	j, ok := gw.take()
	if !ok {
		t.Fatal("take 1 got no job")
	}
	cancel()
	<-action
	return j
}

func TestBoard_LetsARunsActionsInAgainAfterARenewalThatFollowsTheEndOfEveryRun(t *testing.T) {
	// Given the end of every run, as a restarted engine sends it keeping run 7, and then run 7's renewal, on the board
	board, server := served(t, 50*time.Millisecond)
	gw := gatewayOf(t, server)
	onBoard(t, board, [2]string{gatewayjobs.EndOfAll, "/end-all"}, [2]string{gatewayjobs.RenewOf(7), "/renew"})

	// When an action in its name is sent and the gateway answers each job it takes
	got := sendOrdered(t.Context(), board, gatewayjobs.InRun(7), "/action")
	var took []string
	for range 3 {
		j, ok := gw.take()
		if !ok {
			break
		}
		took = append(took, j.Path)
		gw.answer(j, "done")
	}

	// Then the action is handed out after the renewal and answered
	if r := <-got; r.err != nil || !slices.Equal(took, []string{"/end-all", "/renew", "/action"}) {
		t.Errorf("took %v and the action got %+v, want [/end-all /renew /action] and its answer", took, r)
	}
}

func TestBoard_HandsOutARunsEndToANewGatewayAfterTheOneBeforeItTookAnActionAndNeverAnswered(t *testing.T) {
	// Given an action of run 6 taken by a gateway that is gone since, and the run's end waiting for its answer
	board, server := served(t, 50*time.Millisecond)
	gw := gatewayOf(t, server)
	action := onBoard(t, board, [2]string{gatewayjobs.InRun(6), "/action"})[0]
	if _, ok := gw.take(); !ok {
		t.Fatal("take 1 got no job")
	}
	onBoard(t, board, [2]string{gatewayjobs.EndOf(6), "/end"})

	// When another gateway takes
	status, data := gw.post("take", []byte(`{"session":"another-gateway","take":1}`))

	// Then it gets the end, and the action's caller hears that it was taken and not answered
	if status != http.StatusOK || !strings.Contains(string(data), `"/end"`) {
		t.Errorf("take = %d %s, want 200 with the end", status, data)
	}
	select {
	case got := <-action:
		if got.err == nil || errors.Is(got.err, gatewayjobs.ErrNotSent) {
			t.Errorf("the action's caller got %+v, want an error that does not say it was not sent", got)
		}
	case <-time.After(5 * time.Second):
		t.Error("the action's caller still waits")
	}
}
