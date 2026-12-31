package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime/debug"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/gatewayjobs"
)

// JobTaker gives the jobs the engine asks the gateway to carry out, and hands their answers back, as
// *gatewayjobs.Taker does.
type JobTaker interface {
	// Announce sends the gateway's settings to the engine.
	Announce(ctx context.Context, settings gatewayjobs.Settings) error
	// Take waits for the next job, reporting false once ctx ends.
	Take(ctx context.Context) (gatewayjobs.Job, bool, error)
	// Wanted waits a while for job's caller to stop waiting for it, reporting false once it has.
	Wanted(ctx context.Context, job gatewayjobs.Job) (bool, error)
	// Answer hands in the answer of job to its board, reporting false when the engine needed it no more.
	Answer(ctx context.Context, job gatewayjobs.Job, answer gatewayjobs.Answer) (bool, error)
}

// answerTimeout bounds the handing in of an answer once Pull's ctx has ended.
const answerTimeout = 10 * time.Second

// jobTimeLimit bounds the carrying out of a job whose caller waits without a limit, so that a GitHub or origin that
// stops answering cannot hold a repo's lock, the run's end or Pull's return for good.
const jobTimeLimit = 10 * time.Minute

// Pull takes jobs from taker one after another until ctx ends, carrying out each in its own goroutine for the caller
// whose key it carries, within the time its caller still waits, and hands in what it answered. A job is ended early once
// its caller stops waiting for it, so that a stopped run's end, which waits for its jobs, does not wait for a GitHub or
// origin that is slow to answer, and once ctx has ended and the settings' JobGrace after it has passed. A job it has started is not carried out again, also when a take gives it
// again: its kept answer is sent instead, until the board has stored one, after which no take gives the job. A job is
// known by its board and id, as an engine started again numbers the jobs of its new board from 1, and the kept answers
// of an earlier board are dropped once a job of a new one comes, as no caller waits for them. Pull returns once every
// answer is handed in; a refused take ends the jobs under way as the end of ctx does. Before its first take it announces the gateway's settings: its identities' names, may_merge and
// repos. Its error is the announcement or a take taker refused.
func (s *Server) Pull(ctx context.Context, taker JobTaker) error {
	if err := taker.Announce(ctx, s.announced); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("announce the gateway's settings to the engine: %w", err)
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	jobsCtx, endJobs := context.WithCancel(context.WithoutCancel(ctx))
	defer endJobs()
	defer context.AfterFunc(ctx, func() {
		if s.jobGrace > 0 {
			time.AfterFunc(s.jobGrace, endJobs)
			return
		}
		endJobs()
	})()
	started := &startedJobs{byID: map[int64]*startedJob{}}
	var wg sync.WaitGroup
	defer wg.Wait()
	for ctx.Err() == nil {
		job, ok, err := taker.Take(ctx)
		if err != nil {
			// Before the deferred wait for the jobs, which their grace then bounds.
			stop()
			return fmt.Errorf("take the engine's gateway jobs: %w", err)
		}
		if !ok {
			return nil
		}
		sj, isNew := started.start(job)
		wg.Go(func() { s.carryOut(ctx, jobsCtx, taker, started, job, sj, isNew) })
	}
	return nil
}

// carryOut carries out job under jobsCtx when it is new and hands in its answer, trying as handIn does with ctx.
func (s *Server) carryOut(ctx, jobsCtx context.Context, taker JobTaker, started *startedJobs, job gatewayjobs.Job,
	sj *startedJob, isNew bool,
) {
	if isNew {
		limit := jobTimeLimit
		if job.TimeoutMS > 0 {
			limit = min(limit, time.Duration(job.TimeoutMS)*time.Millisecond)
		}
		jobCtx, cancel := context.WithTimeout(jobsCtx, limit)
		watched := make(chan struct{})
		go func() {
			defer close(watched)
			s.endWhenUnwanted(jobCtx, taker, job, cancel)
		}()
		sj.answer = s.serveJob(jobCtx, job)
		cancel()
		<-watched
		close(sj.done)
	} else {
		<-sj.done
	}
	err := handIn(ctx, taker, job, sj.answer)
	if errors.Is(err, gatewayjobs.ErrJobUnknown) {
		s.logger.Warn("the engine's board no longer knows a gateway job, as after the engine started again; dropping "+
			"its answer", "job", job.ID, "method", job.Method, "path", job.Path, "status", sj.answer.Status)
		return
	}
	if errors.Is(err, gatewayjobs.ErrCallRefused) {
		s.logger.Error("the engine refused a gateway job's answer; handing in that its outcome is unknown", "job",
			job.ID, "method", job.Method, "path", job.Path, "err", err)
		err = handIn(ctx, taker, job, s.outcomeUnknown(job))
	}
	if err != nil {
		s.logger.Error("hand in a gateway job's answer", "job", job.ID, "method", job.Method, "path", job.Path,
			"err", err)
		return
	}
	// The board gives no job again once it holds an answer to it.
	started.forget(job)
}

// endWhenUnwanted calls end once the board says that job's caller no longer waits for it, asking again until ctx ends.
func (s *Server) endWhenUnwanted(ctx context.Context, taker JobTaker, job gatewayjobs.Job, end context.CancelFunc) {
	for ctx.Err() == nil {
		wanted, err := taker.Wanted(ctx, job)
		if err != nil {
			if ctx.Err() == nil {
				s.logger.Warn("ask whether a gateway job is still wanted; carrying it out to its end", "job", job.ID,
					"method", job.Method, "path", job.Path, "err", err)
			}
			return
		}
		if !wanted {
			end()
			return
		}
	}
}

// handIn hands in answer as the answer of job, trying again while ctx lasts and for answerTimeout once it has ended, so
// that a board slow to take it still frees the job.
func handIn(ctx context.Context, taker JobTaker, job gatewayjobs.Job, answer gatewayjobs.Answer) error {
	_, err := taker.Answer(ctx, job, answer)
	if err == nil || ctx.Err() == nil || errors.Is(err, gatewayjobs.ErrCallRefused) {
		return err
	}
	late, cancel := context.WithTimeout(context.WithoutCancel(ctx), answerTimeout)
	defer cancel()
	_, err = taker.Answer(late, job, answer)
	return err
}

// outcomeUnknown is the answer to job when the engine refused the one the gateway made: the job was carried out, but
// what came of it cannot reach the engine.
func (s *Server) outcomeUnknown(job gatewayjobs.Job) gatewayjobs.Answer {
	w := &heldResponse{header: http.Header{}}
	s.writeError(w, errorWire{Kind: kindOutcomeUnknown, Method: job.Method, Path: job.Path})
	return w.answer()
}

// serveJob carries out job for the caller whose key it carries, as the listener would for a caller of its own, and
// answers what it answered. A handler that panics answers that the job's outcome is unknown, as it may have written.
func (s *Server) serveJob(ctx context.Context, job gatewayjobs.Job) (answer gatewayjobs.Answer) {
	// net/http recovers a handler's panic for its one request; here the panic would end the engine's whole program.
	defer func() {
		if rec := recover(); rec != nil {
			s.logger.Error("a gateway job's handler panicked", "job", job.ID, "method", job.Method, "path", job.Path,
				"panic", rec, "stack", string(debug.Stack()))
			answer = s.outcomeUnknown(job)
		}
	}()
	w := &heldResponse{header: http.Header{}}
	r, err := http.NewRequestWithContext(ctx, job.Method, job.Path, bytes.NewReader(job.Body))
	if err != nil {
		s.writeError(w, errorWire{Kind: kindBadRequest, Message: "the job is not a request: " + err.Error()})
		return w.answer()
	}
	if job.Header != nil {
		r.Header = job.Header.Clone()
	}
	c, reason := s.jobCallerOf(r)
	s.serveCaller(w, r, c, reason)
	return w.answer()
}

// startedJobs are the jobs of board that Pull has started and not yet handed in the answer of, by id.
type startedJobs struct {
	mu    sync.Mutex
	board string
	byID  map[int64]*startedJob
}

// startedJob is a job's answer, set before done is closed.
type startedJob struct {
	done   chan struct{}
	answer gatewayjobs.Answer
}

// start is job, and true when it was not started before, so the caller carries it out. A job of another board than
// the last forgets the jobs of the last.
func (st *startedJobs) start(job gatewayjobs.Job) (*startedJob, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if job.Board != st.board {
		st.board, st.byID = job.Board, map[int64]*startedJob{}
	}
	if sj, ok := st.byID[job.ID]; ok {
		return sj, false
	}
	sj := &startedJob{done: make(chan struct{})}
	st.byID[job.ID] = sj
	return sj, true
}

func (st *startedJobs) forget(job gatewayjobs.Job) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if job.Board == st.board {
		delete(st.byID, job.ID)
	}
}

// heldResponse is a response kept in memory.
type heldResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (h *heldResponse) Header() http.Header { return h.header }

func (h *heldResponse) WriteHeader(status int) {
	if h.status == 0 {
		h.status = status
	}
}

func (h *heldResponse) Write(b []byte) (int, error) {
	h.WriteHeader(http.StatusOK)
	return h.body.Write(b)
}

func (h *heldResponse) answer() gatewayjobs.Answer {
	h.WriteHeader(http.StatusOK)
	return gatewayjobs.Answer{Status: h.status, Header: h.header, Body: h.body.Bytes()}
}
