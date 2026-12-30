// Package gatewayjobs carries the engine's HTTP calls to the gateway as jobs the gateway takes from the engine: a
// Board the engine's client sends through as its http.RoundTripper, the protocol's handler the gateway takes jobs and
// hands in answers at, and a Taker the gateway does both with. It knows no engine, gateway or GitHub.
package gatewayjobs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"sync"
)

// Job is a request the engine asks the gateway to carry out.
type Job struct {
	ID     int64  `json:"id"`
	Method string `json:"method"`
	// Path is the request's path with its query, as it would be sent over HTTP.
	Path   string      `json:"path"`
	Header http.Header `json:"header,omitempty"`
	Body   []byte      `json:"body,omitempty"`
}

// Answer is what the gateway answered a Job.
type Answer struct {
	Status int         `json:"status"`
	Header http.Header `json:"header,omitempty"`
	Body   []byte      `json:"body,omitempty"`
}

// ErrNotSent is the error of a request whose job the gateway never took, so nothing of it was carried out.
var ErrNotSent = errors.New("the gateway did not take the job, so nothing was sent")

// errClosed is the error of a job on a closed board.
var errClosed = errors.New("the board of gateway jobs is closed")

// Board holds the jobs the engine asks the gateway to carry out until the gateway answers them. Use NewBoard.
type Board struct {
	mu      sync.Mutex
	last    int64
	waiting []*job
	// live holds every job not yet answered nor given up by its caller, taken or not.
	live    map[int64]*job
	changed chan struct{}
	closed  bool
}

type job struct {
	Job
	taken   bool
	gotConn func(httptrace.GotConnInfo)
	ended   chan result
}

type result struct {
	answer Answer
	err    error
}

// NewBoard returns an empty board.
func NewBoard() *Board {
	return &Board{live: map[int64]*job{}, changed: make(chan struct{})}
}

// RoundTrip puts req on the board as a job and waits for the gateway's answer or for req's context to end. A job not
// taken by then is withdrawn and its error wraps ErrNotSent. Once the gateway takes the job, req's httptrace GotConn
// is called, as a transport does once it has a connection to send on.
func (b *Board) RoundTrip(req *http.Request) (*http.Response, error) {
	body, err := readBody(req)
	if err != nil {
		return nil, fmt.Errorf("read the body of %s %s: %w", req.Method, req.URL.Path, err)
	}
	j := &job{
		Job:   Job{Method: req.Method, Path: req.URL.RequestURI(), Header: req.Header.Clone(), Body: body},
		ended: make(chan result, 1),
	}
	if trace := httptrace.ContextClientTrace(req.Context()); trace != nil {
		j.gotConn = trace.GotConn
	}
	if !b.add(j) {
		return nil, fmt.Errorf("%s %s: %w: %w", req.Method, req.URL.Path, ErrNotSent, errClosed)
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

// add numbers j and puts it on the board, waking the takes that wait, or reports false when the board is closed.
func (b *Board) add(j *job) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return false
	}
	b.last++
	j.ID = b.last
	b.waiting = append(b.waiting, j)
	b.live[j.ID] = j
	close(b.changed)
	b.changed = make(chan struct{})
	return true
}

// giveUp takes j off the board for a caller that no longer waits, and reports whether the gateway had taken it.
func (b *Board) giveUp(j *job) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.live, j.ID)
	if j.taken {
		return true
	}
	for i, w := range b.waiting {
		if w == j {
			b.waiting = append(b.waiting[:i], b.waiting[i+1:]...)
			break
		}
	}
	return false
}

// next takes the first job waiting, or reports false with the change to wait for before asking again.
func (b *Board) next() (Job, <-chan struct{}, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || len(b.waiting) == 0 {
		return Job{}, b.changed, false
	}
	j := b.waiting[0]
	b.waiting = b.waiting[1:]
	j.taken = true
	// Called before the take can be answered, so a caller giving up after it sees its job as sent.
	if j.gotConn != nil {
		j.gotConn(httptrace.GotConnInfo{})
	}
	return j.Job, nil, true
}

// retake is job id again, which was taken, while its caller still waits for its answer.
func (b *Board) retake(id int64) (Job, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	j, ok := b.live[id]
	if !ok || !j.taken {
		return Job{}, false
	}
	return j.Job, true
}

var (
	errNotTaken   = errors.New("the job has not been taken")
	errUnknownJob = errors.New("the board never held the job")
)

// answer hands a to the caller of job id and reports true, or false when an answer to it came before or its caller no
// longer waits, so a is not needed.
func (b *Board) answer(id int64, a Answer) (bool, error) {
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
	j.ended <- result{answer: a}
	return true, nil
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
