// Package gatewayjobs carries the engine's HTTP calls to the gateway as jobs the gateway takes from the engine: a
// Board the engine's client sends through as its http.RoundTripper, the protocol's handler the gateway takes jobs and
// hands in answers at, and a Taker the gateway does both with. It knows no engine, gateway or GitHub.
package gatewayjobs

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Job is a request the engine asks the gateway to carry out.
type Job struct {
	// Board names the board that holds the job, a new one each time the engine starts; its ids start again on each.
	Board  string `json:"board"`
	ID     int64  `json:"id"`
	Method string `json:"method"`
	// Path is the request's path with its query, as it would be sent over HTTP.
	Path   string      `json:"path"`
	Header http.Header `json:"header,omitempty"`
	Body   []byte      `json:"body,omitempty"`
	// TimeoutMS is how long, in milliseconds, its caller still waits for the answer as it is handed out; 0 is no limit.
	TimeoutMS int64 `json:"timeout_ms,omitempty"`
}

// Answer is what the gateway answered a Job.
type Answer struct {
	Status int         `json:"status"`
	Header http.Header `json:"header,omitempty"`
	Body   []byte      `json:"body,omitempty"`
}

// ErrNotSent is the error of a request whose job the gateway never took, so nothing of it was carried out.
var ErrNotSent = errors.New("the gateway did not take the job, so nothing was sent")

// ErrRunEnded is the error of a job in a run's name sent once the run's end is on the board, or not yet taken when it
// came: nothing of it was sent.
var ErrRunEnded = errors.New("the run's grant has ended, so nothing more is done in its name")

// OrderHeader names the run a job is about, so that the board orders it among the run's jobs: InRun, GrantOf, RenewOf,
// EndOf or EndOfAll. A job without it is the engine's own, which waits for no other job.
const OrderHeader = "Schematicx-Run-Order"

// EndOfAll is OrderHeader's value for the end of every run's grant, which orders as an end of each run.
const EndOfAll = "end *"

// InRun is OrderHeader's value for a job in run runID's name: it is handed out once the run's grants and renewals asked
// before it are answered, and refused once the run's end is on the board.
func InRun(runID int64) string { return "run " + strconv.FormatInt(runID, 10) }

// GrantOf is OrderHeader's value for run runID's grant, which also lets the run's jobs in again after its end.
func GrantOf(runID int64) string { return "grant " + strconv.FormatInt(runID, 10) }

// RenewOf is OrderHeader's value for the renewal of run runID's grant, which, as a grant, lets the run's jobs in again
// after an end: the gateway refuses the renewal and the jobs of a run whose grant it ended.
func RenewOf(runID int64) string { return "renew " + strconv.FormatInt(runID, 10) }

// EndOf is OrderHeader's value for the end of run runID's grant: it is handed out once the run's jobs taken before it
// are answered.
func EndOf(runID int64) string { return "end " + strconv.FormatInt(runID, 10) }

// errClosed is the error of a job on a closed board.
var errClosed = errors.New("the board of gateway jobs is closed")

// Board holds the jobs the engine asks the gateway to carry out until the gateway answers them. A run's grant, renewals
// and end are handed out one at a time in the order asked, a job in the run's name only after the grants and renewals
// asked before it are answered, and the run's end only after its jobs taken before it are answered; jobs of different
// runs and the engine's own never wait for each other. Use NewBoard.
type Board struct {
	id      string
	mu      sync.Mutex
	last    int64
	waiting []*job
	// live holds every job not yet answered nor withdrawn, taken or not; a taken job its caller gave up stays until the
	// gateway answers it, as the gateway may still carry it out.
	live    map[int64]*job
	changed chan struct{}
	// foundNone, when a test made it, is closed and cleared once a take finds no job to hand out and waits for changed.
	foundNone chan struct{}
	// wantedWaits, when a test made it, is closed and cleared once a wanted call finds its job wanted and waits.
	wantedWaits chan struct{}
	closed      bool
	// grantedAt, endedAt and endedAllAt are the ids of each run's last grant and end and of the last end of every run, so
	// a run is ended when an end came after its last grant. grantTakenAt is each run's last grant taken, which a grant
	// withdrawn later falls back to.
	grantedAt    map[int64]int64
	grantTakenAt map[int64]int64
	endedAt      map[int64]int64
	endedAllAt   int64
}

type job struct {
	Job
	order     order
	taken     bool
	abandoned bool
	// deadline is when its caller stops waiting; zero is never.
	deadline time.Time
	gotConn  func(httptrace.GotConnInfo)
	ended    chan result
}

type orderKind uint8

const (
	ownJob orderKind = iota
	inRunJob
	grantJob
	renewJob
	endJob
	endAllJob
)

// order is what OrderHeader says of a job: its kind and run.
type order struct {
	kind orderKind
	run  int64
}

// grants reports whether o is a run's grant or its renewal, after which the run's jobs are let in.
func (o order) grants() bool {
	return o.kind == grantJob || o.kind == renewJob
}

// orderOf reads OrderHeader's value; one it cannot read is the engine's own job, which the gateway checks as any other.
func orderOf(value string) order {
	if value == EndOfAll {
		return order{kind: endAllJob}
	}
	word, id, _ := strings.Cut(value, " ")
	run, err := strconv.ParseInt(id, 10, 64)
	if err != nil || run <= 0 {
		return order{}
	}
	kinds := map[string]orderKind{"run": inRunJob, "grant": grantJob, "renew": renewJob, "end": endJob}
	kind, ok := kinds[word]
	if !ok {
		return order{}
	}
	return order{kind: kind, run: run}
}

type result struct {
	answer Answer
	err    error
}

// NewBoard returns an empty board.
func NewBoard() *Board {
	return &Board{
		id:   rand.Text(),
		live: map[int64]*job{}, changed: make(chan struct{}),
		grantedAt: map[int64]int64{}, grantTakenAt: map[int64]int64{}, endedAt: map[int64]int64{},
	}
}

// RoundTrip puts req on the board as a job and waits for the gateway's answer or for req's context to end. A job not
// taken by then is withdrawn and its error wraps ErrNotSent; a job in the name of a run whose end is on the board is
// refused with an error wrapping ErrNotSent and ErrRunEnded. Once the gateway takes the job, req's httptrace GotConn
// is called, as a transport does once it has a connection to send on.
func (b *Board) RoundTrip(req *http.Request) (*http.Response, error) {
	body, err := readBody(req)
	if err != nil {
		return nil, fmt.Errorf("read the body of %s %s: %w", req.Method, req.URL.Path, err)
	}
	j := &job{
		Job:   Job{Method: req.Method, Path: req.URL.RequestURI(), Header: req.Header.Clone(), Body: body},
		order: orderOf(req.Header.Get(OrderHeader)),
		ended: make(chan result, 1),
	}
	if deadline, ok := req.Context().Deadline(); ok {
		j.deadline = deadline
	}
	if trace := httptrace.ContextClientTrace(req.Context()); trace != nil {
		j.gotConn = trace.GotConn
	}
	if err := b.add(j); err != nil {
		return nil, fmt.Errorf("%s %s: %w: %w", req.Method, req.URL.Path, ErrNotSent, err)
	}
	var r result
	select {
	case r = <-j.ended:
	case <-req.Context().Done():
		if !b.giveUp(j) {
			return nil, fmt.Errorf("%s %s: %w: %w", req.Method, req.URL.Path, ErrNotSent, req.Context().Err())
		}
		select {
		case r = <-j.ended:
		default:
			return nil, fmt.Errorf("%s %s: the gateway took the job but did not answer it: %w", req.Method,
				req.URL.Path, req.Context().Err())
		}
	}
	if r.err != nil {
		return nil, fmt.Errorf("%s %s: %w", req.Method, req.URL.Path, r.err)
	}
	return response(req, r.answer), nil
}

func readBody(req *http.Request) ([]byte, error) {
	if req.Body == nil {
		return nil, nil
	}
	defer func() { _ = req.Body.Close() }()
	return io.ReadAll(req.Body)
}

func response(req *http.Request, a Answer) *http.Response {
	header := a.Header
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{
		Status:     strconv.Itoa(a.Status) + " " + http.StatusText(a.Status),
		StatusCode: a.Status, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: header, Body: io.NopCloser(bytes.NewReader(a.Body)), ContentLength: int64(len(a.Body)),
		Request: req,
	}
}

// add numbers j and puts it on the board, waking the takes that wait. It refuses j on a closed board, and a job in the
// name of a run whose end is on the board. An end withdraws the jobs in its runs' names not yet taken.
func (b *Board) add(j *job) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return errClosed
	}
	if j.order.kind == inRunJob && b.ended(j.order.run) {
		return ErrRunEnded
	}
	b.last++
	j.Board, j.ID = b.id, b.last
	switch j.order.kind {
	case ownJob, inRunJob:
	case grantJob, renewJob:
		b.grantedAt[j.order.run] = j.ID
	case endJob:
		b.endedAt[j.order.run] = j.ID
		b.refuseWaiting(func(o order) bool { return o.run == j.order.run })
	case endAllJob:
		b.endedAllAt = j.ID
		b.refuseWaiting(func(order) bool { return true })
	}
	b.waiting = append(b.waiting, j)
	b.live[j.ID] = j
	b.wake()
	return nil
}

// ended reports whether an end of run, or of every run, came after the run's last grant; b.mu is held.
func (b *Board) ended(run int64) bool {
	return max(b.endedAt[run], b.endedAllAt) > b.grantedAt[run]
}

// refuseWaiting withdraws the jobs in a run's name not yet taken whose order of matches, refusing them with
// ErrRunEnded; b.mu is held.
func (b *Board) refuseWaiting(of func(order) bool) {
	b.waiting = slices.DeleteFunc(b.waiting, func(w *job) bool {
		if w.order.kind != inRunJob || !of(w.order) {
			return false
		}
		delete(b.live, w.ID)
		w.ended <- result{err: fmt.Errorf("%w: %w", ErrNotSent, ErrRunEnded)}
		return true
	})
}

// wake wakes the takes waiting for a change; b.mu is held.
func (b *Board) wake() {
	close(b.changed)
	b.changed = make(chan struct{})
}

// giveUp takes j off the board for a caller that no longer waits, and reports whether the gateway had taken it. A taken
// job stays on the board until the gateway answers it, so the jobs ordered after it still wait for it.
func (b *Board) giveUp(j *job) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if j.taken {
		j.abandoned = true
		if !b.closed {
			b.wake()
		}
		return true
	}
	if _, ok := b.live[j.ID]; !ok {
		return false
	}
	delete(b.live, j.ID)
	b.waiting = slices.DeleteFunc(b.waiting, func(w *job) bool { return w == j })
	if j.order.grants() {
		b.withdrawGrant(j)
	}
	b.wake()
	return false
}

// withdrawGrant takes back the grant of j's run that j, withdrawn before it was taken, gave on the board: the run's last
// grant is again the last one taken or still on the board, and when that leaves the run ended, the jobs in its name
// waiting are refused; b.mu is held.
func (b *Board) withdrawGrant(j *job) {
	run := j.order.run
	if b.grantedAt[run] != j.ID {
		return
	}
	last := b.grantTakenAt[run]
	for id, w := range b.live {
		if w.order.run == run && w.order.grants() {
			last = max(last, id)
		}
	}
	b.grantedAt[run] = last
	if b.ended(run) {
		b.refuseWaiting(func(o order) bool { return o.run == run })
	}
}

// next takes the first job waiting that its order lets out, or reports false with the change to wait for before asking
// again.
func (b *Board) next() (Job, <-chan struct{}, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return Job{}, b.changed, false
	}
	first := b.firstUnanswered()
	i := slices.IndexFunc(b.waiting, first.letsOut)
	if i < 0 {
		if b.foundNone != nil {
			close(b.foundNone)
			b.foundNone = nil
		}
		return Job{}, b.changed, false
	}
	j := b.waiting[i]
	b.waiting = slices.Delete(b.waiting, i, i+1)
	j.taken = true
	if j.order.grants() {
		b.grantTakenAt[j.order.run] = max(b.grantTakenAt[j.order.run], j.ID)
	}
	j.TimeoutMS = timeLeft(j.deadline)
	// Called before the take can be answered, so a caller giving up after it sees its job as sent.
	if j.gotConn != nil {
		j.gotConn(httptrace.GotConnInfo{})
	}
	return j.Job, nil, true
}

// retake is job id again, which was taken and not yet answered. A job its caller gave up is given too, with the least
// time left: a copy of the take may have reached the gateway, which may be carrying it out, so the jobs ordered after it
// wait until the gateway answers it.
func (b *Board) retake(id int64) (Job, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	j, ok := b.live[id]
	if !ok || !j.taken {
		return Job{}, false
	}
	j.TimeoutMS = timeLeft(j.deadline)
	if j.abandoned {
		j.TimeoutMS = 1
	}
	return j.Job, true
}

// wanted waits until job id of board's caller no longer waits for it, or it leaves the board, and reports false then,
// or true when ctx ends first. A job of another board is no longer on it.
func (b *Board) wanted(ctx context.Context, board string, id int64) bool {
	if board != b.id {
		return false
	}
	for {
		b.mu.Lock()
		j, ok := b.live[id]
		still := ok && !j.abandoned && !b.closed
		changed := b.changed
		if still && b.wantedWaits != nil {
			close(b.wantedWaits)
			b.wantedWaits = nil
		}
		b.mu.Unlock()
		if !still {
			return false
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return true
		}
	}
}

// timeLeft is the milliseconds until deadline, at least 1, or 0 for a zero deadline.
func timeLeft(deadline time.Time) int64 {
	if deadline.IsZero() {
		return 0
	}
	return max(time.Until(deadline).Milliseconds(), 1)
}

// unanswered are the lowest ids of the jobs on the board not yet answered, waiting or taken, that the order of a job
// waiting depends on; 0 is none.
type unanswered struct {
	// grants are each run's grants and renewals, controls its grants, renewals and ends, and ofRun every job of it.
	grants, controls, ofRun map[int64]int64
	// endAll is the ends of every run, and anyRun every job about a run.
	endAll, anyRun int64
}

// firstUnanswered reads unanswered from b.live; b.mu is held.
func (b *Board) firstUnanswered() unanswered {
	u := unanswered{grants: map[int64]int64{}, controls: map[int64]int64{}, ofRun: map[int64]int64{}}
	lower := func(at *int64, id int64) {
		if *at == 0 || id < *at {
			*at = id
		}
	}
	lowerIn := func(m map[int64]int64, run, id int64) {
		at := m[run]
		lower(&at, id)
		m[run] = at
	}
	for id, j := range b.live {
		o := j.order
		switch o.kind {
		case ownJob:
			continue
		case endAllJob:
			lower(&u.anyRun, id)
			lower(&u.endAll, id)
			continue
		case inRunJob:
		case grantJob, renewJob:
			lowerIn(u.grants, o.run, id)
			lowerIn(u.controls, o.run, id)
		case endJob:
			lowerIn(u.controls, o.run, id)
		}
		lower(&u.anyRun, id)
		lowerIn(u.ofRun, o.run, id)
	}
	return u
}

// letsOut reports whether j's order lets it out now, the jobs it waits for answered.
func (u unanswered) letsOut(j *job) bool {
	before := func(first int64) bool { return first != 0 && first < j.ID }
	o := j.order
	switch o.kind {
	case ownJob:
		return true
	case inRunJob:
		return !before(u.grants[o.run])
	case grantJob, renewJob:
		return !before(u.controls[o.run]) && !before(u.endAll)
	case endJob:
		return !before(u.ofRun[o.run]) && !before(u.endAll)
	case endAllJob:
		return !before(u.anyRun)
	}
	return false
}

var (
	errNotTaken   = errors.New("the job has not been taken")
	errUnknownJob = errors.New("the board never held the job")
)

// answer hands a to the caller of job id of board and reports true, or false when an answer to it came before or its
// caller no longer waits, so a is not needed. A job of another board is unknown, so an answer meant for the board of an
// engine before it never reaches the job of the same id here.
func (b *Board) answer(board string, id int64, a Answer) (bool, error) {
	if board != b.id {
		return false, errUnknownJob
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	j, ok := b.live[id]
	switch {
	case !ok && id > 0 && id <= b.last:
		return false, nil
	case !ok:
		return false, errUnknownJob
	case !j.taken:
		return false, errNotTaken
	}
	delete(b.live, id)
	b.wake()
	if j.abandoned {
		return false, nil
	}
	j.ended <- result{answer: a}
	return true, nil
}

// errGatewayReplaced is the error of a job whose gateway was replaced by another before it answered.
var errGatewayReplaced = errors.New("the gateway took the job but did not answer it before another took its place")

// loseTaken ends every job taken and not yet answered, as the gateway that took them is gone and answers none of them:
// whether it carried them out is unknown, so they are not handed out again.
func (b *Board) loseTaken() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	for id, j := range b.live {
		if j.taken {
			j.ended <- result{err: errGatewayReplaced}
			delete(b.live, id)
		}
	}
	b.wake()
}

// isClosed reports whether Close was called.
func (b *Board) isClosed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed
}

// Close ends every job on the board, a job not taken with an error wrapping ErrNotSent, and refuses new ones and
// takes. Call it once nothing takes jobs any more, so no caller waits for an answer that will not come.
func (b *Board) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	close(b.changed)
	for id, j := range b.live {
		err := fmt.Errorf("%w: %w", ErrNotSent, errClosed)
		if j.taken {
			err = fmt.Errorf("the gateway took the job but did not answer it: %w", errClosed)
		}
		j.ended <- result{err: err}
		delete(b.live, id)
	}
	b.waiting = nil
}
