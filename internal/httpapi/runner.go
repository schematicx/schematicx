package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

// DefaultHoldFor is how long RunnerAPI holds a take open waiting for a job or an action, when its HoldFor is zero. It
// stays below runner.DefaultHeldTimeout, so a runner whose answer stalls sends its take again well inside a job's lease.
const DefaultHoldFor = 10 * time.Second

// DefaultMaxRunnerBody bounds the body of a report or an action's answer, when RunnerAPI's MaxBody is zero; a diff
// or a design file may be large.
const DefaultMaxRunnerBody = 64 << 20

// maxSmallRunnerBody bounds the body of an announcement, a take, an extension and a question of the places held.
const maxSmallRunnerBody = 64 << 10

// Jobs is runner.Jobs with the job or action a runner took given to it again, for a take whose answer was lost.
type Jobs interface {
	runner.Jobs
	// RetakeJob gives holder job jobID again, which it took, with its lease renewed, or false when holder does not hold
	// it, it has ended or its lease has passed.
	RetakeJob(ctx context.Context, holder string, jobID int64) (runner.TurnRequest, bool, error)
	// RetakeAction gives holder action jobID again, which it took, with the time left until its deadline as its
	// TimeLimit, or false when holder did not take it, it has ended or its deadline passed.
	RetakeAction(ctx context.Context, holder string, jobID int64) (runner.ActionRequest, bool, error)
}

// RunnerAPI serves the runner protocol under runner.ProtocolPath: each call carries the key as a bearer token and
// the runner's protocol version in runner.ProtocolHeader, and is decoded, handed to Jobs and its answer encoded, with
// the engine's own version in the same header. Set its fields before it serves.
type RunnerAPI struct {
	jobs   Jobs
	key    string
	logger *slog.Logger
	mux    *http.ServeMux
	takes  takeSequences
	// HoldFor is how long a take waits for a job or an action before it answers 204; zero means DefaultHoldFor.
	HoldFor time.Duration
	// MaxBody bounds the body of a report or an answer; zero means DefaultMaxRunnerBody.
	MaxBody int64
}

// NewRunner serves jobs to the runners that hold key, logging the calls refused for their key to logger.
func NewRunner(jobs Jobs, key string, logger *slog.Logger) *RunnerAPI {
	a := &RunnerAPI{jobs: jobs, key: key, logger: logger, mux: http.NewServeMux()}
	p := runner.ProtocolPath
	a.mux.HandleFunc("POST "+p+"announce", a.announce)
	a.mux.HandleFunc("POST "+p+"places", a.heldPlaces)
	a.mux.HandleFunc("POST "+p+"jobs/take", a.takeJob)
	a.mux.HandleFunc("POST "+p+"jobs/{id}/extend", a.extendJob)
	a.mux.HandleFunc("POST "+p+"jobs/{id}/reports", a.reportJob)
	a.mux.HandleFunc("POST "+p+"actions/take", a.takeAction)
	a.mux.HandleFunc("POST "+p+"actions/{id}/answer", a.answerAction)
	return a
}

// ServeHTTP refuses a call without the key with 401 and one of an older protocol version with 426 before it reaches
// Jobs.
func (a *RunnerAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	given, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || a.key == "" || subtle.ConstantTimeCompare([]byte(given), []byte(a.key)) != 1 {
		a.logger.Warn("refused a runner call without the right key", "method", r.Method, "path", r.URL.Path,
			"remote", r.RemoteAddr)
		writeRunnerError(w, http.StatusUnauthorized, "the runner key is missing or wrong")
		return
	}
	w.Header().Set(runner.ProtocolHeader, strconv.Itoa(runner.ProtocolVersion))
	version, err := strconv.Atoi(r.Header.Get(runner.ProtocolHeader))
	if err != nil || version < runner.OldestProtocolVersion {
		writeRunnerJSON(w, http.StatusUpgradeRequired, runner.VersionRefusal{
			Error:  fmt.Sprintf("runner protocol %d or newer is needed", runner.OldestProtocolVersion),
			Needed: runner.OldestProtocolVersion,
		})
		return
	}
	a.mux.ServeHTTP(w, r)
}

func (a *RunnerAPI) announce(w http.ResponseWriter, r *http.Request) {
	var body runner.AnnounceBody
	if !decodeRunnerBody(w, r, maxSmallRunnerBody, &body) {
		return
	}
	if body.Places < 1 {
		writeRunnerError(w, http.StatusBadRequest, "invalid body: places below 1")
		return
	}
	err := a.jobs.Announce(r.Context(), body.Holder, runner.Announcement{
		Places: body.Places, Unavailable: body.Unavailable, Draining: bool(body.Draining), Session: body.Session,
	})
	if a.failed(w, r, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *RunnerAPI) heldPlaces(w http.ResponseWriter, r *http.Request) {
	var body runner.HolderBody
	if !decodeRunnerBody(w, r, maxSmallRunnerBody, &body) {
		return
	}
	held, err := a.jobs.HeldPlaces(r.Context(), body.Holder)
	if a.failed(w, r, err) {
		return
	}
	writeRunnerJSON(w, http.StatusOK, runner.HeldPlaces{Held: held})
}

func (a *RunnerAPI) takeJob(w http.ResponseWriter, r *http.Request) {
	a.take(w, r, "jobs", func(ctx context.Context, holder string) (int64, any, bool, error) {
		id, req, ok, err := a.jobs.TakeJob(ctx, holder)
		return id, runner.TakenJob{Job: id, Request: req}, ok, err
	}, func(ctx context.Context, holder string, id int64) (any, bool, error) {
		req, ok, err := a.jobs.RetakeJob(ctx, holder, id)
		return runner.TakenJob{Job: id, Request: req}, ok, err
	})
}

func (a *RunnerAPI) takeAction(w http.ResponseWriter, r *http.Request) {
	a.take(w, r, "actions", func(ctx context.Context, holder string) (int64, any, bool, error) {
		id, req, ok, err := a.jobs.TakeAction(ctx, holder)
		return id, runner.TakenAction{Job: id, Request: req}, ok, err
	}, func(ctx context.Context, holder string, id int64) (any, bool, error) {
		req, ok, err := a.jobs.RetakeAction(ctx, holder, id)
		return runner.TakenAction{Job: id, Request: req}, ok, err
	})
}

// take holds a take of kind for up to HoldFor, answering what take gives or 204 when it gives nothing. A take sent
// again with the number of one that was given something is answered with what retake gives again, so a job or an
// action whose answer was lost on the way is not lost; that number stays bound to what it was given, so when retake
// gives nothing, because it ended, the take answers 410 and claims nothing. A take numbered below the highest of its
// runner's session, or of a session that has ended, is a stale copy no runner waits on and answers 410 too. The takes
// of one holder and kind run one at a time, so a take sent again while the first is still held waits for it.
func (a *RunnerAPI) take(w http.ResponseWriter, r *http.Request, kind string,
	take func(ctx context.Context, holder string) (int64, any, bool, error),
	retake func(ctx context.Context, holder string, id int64) (any, bool, error),
) {
	var body runner.TakeBody
	if !decodeRunnerBody(w, r, maxSmallRunnerBody, &body) {
		return
	}
	if body.Session == "" || body.Take < 1 {
		writeRunnerError(w, http.StatusBadRequest, "invalid body: no session or a take numbered below 1")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), a.holdFor())
	defer cancel()
	answer, got, err := a.takes.of(kind, body.Holder).serve(ctx, body, take, retake)
	if a.failed(w, r, err) {
		return
	}
	switch got {
	case takeEnded:
		writeRunnerError(w, http.StatusGone, "the take has ended: send a new one")
	case takeGiven:
		writeRunnerJSON(w, http.StatusOK, answer)
	case takeNothing:
		w.WriteHeader(http.StatusNoContent)
	}
}

// takeSequences holds, by kind of take and holder, the takes seen and given. Its zero value is ready.
type takeSequences struct {
	mu   sync.Mutex
	byID map[[2]string]*takeSequence
}

func (t *takeSequences) of(kind, holder string) *takeSequence {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.byID == nil {
		t.byID = map[[2]string]*takeSequence{}
	}
	key := [2]string{kind, holder}
	if t.byID[key] == nil {
		t.byID[key] = &takeSequence{turn: make(chan struct{}, 1)}
	}
	return t.byID[key]
}

// takeSequence is the takes of one holder and kind: its runner's session, the highest take number seen in it and the
// last one given something, with the job's id. Its fields are read and set only while turn holds a token.
type takeSequence struct {
	turn    chan struct{}
	session string
	// ended keeps every session of the program's life, one per runner start: a late take of a forgotten one would end
	// the current session for good.
	ended   map[string]bool
	highest int64
	given   int64
	job     int64
}

// takeOutcome is what a take got: nothing yet, an assignment, or an end, for a take that will never get one.
type takeOutcome int

const (
	takeNothing takeOutcome = iota
	takeGiven
	takeEnded
)

func (s *takeSequence) serve(ctx context.Context, body runner.TakeBody,
	take func(ctx context.Context, holder string) (int64, any, bool, error),
	retake func(ctx context.Context, holder string, id int64) (any, bool, error),
) (any, takeOutcome, error) {
	select {
	case s.turn <- struct{}{}:
	case <-ctx.Done():
		return nil, takeNothing, nil
	}
	defer func() { <-s.turn }()
	if !s.admit(body.Session, body.Take) {
		return nil, takeEnded, nil
	}
	if body.Take == s.given {
		answer, ok, err := retake(ctx, body.Holder, s.job)
		if err != nil {
			return nil, takeNothing, err
		}
		if !ok {
			return nil, takeEnded, nil
		}
		return answer, takeGiven, nil
	}
	id, answer, ok, err := take(ctx, body.Holder)
	if err != nil || !ok {
		return nil, takeNothing, err
	}
	s.given, s.job = body.Take, id
	return answer, takeGiven, nil
}

// admit records take of session and reports whether it is current: not below the highest take of session seen, and
// of no session that ended. A new session ends the one before it.
func (s *takeSequence) admit(session string, take int64) bool {
	if session != s.session {
		if s.ended[session] {
			return false
		}
		if s.session != "" {
			if s.ended == nil {
				s.ended = map[string]bool{}
			}
			s.ended[s.session] = true
		}
		s.session, s.highest, s.given, s.job = session, 0, 0, 0
	}
	if take < s.highest {
		return false
	}
	s.highest = take
	return true
}

func (a *RunnerAPI) extendJob(w http.ResponseWriter, r *http.Request) {
	id, ok := jobID(w, r)
	var body runner.HolderBody
	if !ok || !decodeRunnerBody(w, r, maxSmallRunnerBody, &body) {
		return
	}
	until, extended, stop, err := a.jobs.ExtendJob(r.Context(), body.Holder, id)
	if a.failed(w, r, err) {
		return
	}
	writeRunnerJSON(w, http.StatusOK, runner.Extension{Extended: extended, Until: until, Stop: stop})
}

func (a *RunnerAPI) reportJob(w http.ResponseWriter, r *http.Request) {
	id, ok := jobID(w, r)
	var body runner.ReportBody
	if !ok || !decodeRunnerBody(w, r, a.maxBody(), &body) {
		return
	}
	if body.Number < 1 {
		writeRunnerError(w, http.StatusBadRequest, "invalid body: report number below 1")
		return
	}
	// A report read whole is stored even when its runner hangs up, so the copy it sends again is confirmed.
	stored, expected, stop, err := a.jobs.ReportJob(context.WithoutCancel(r.Context()), body.Holder, id, body.Number,
		body.Outputs, body.Session, body.End)
	if a.failed(w, r, err) {
		return
	}
	writeRunnerJSON(w, http.StatusOK, runner.ReportReceipt{Stored: stored, Expected: expected, Stop: stop})
}

func (a *RunnerAPI) answerAction(w http.ResponseWriter, r *http.Request) {
	id, ok := jobID(w, r)
	var body runner.AnswerBody
	if !ok || !decodeRunnerBody(w, r, a.maxBody(), &body) {
		return
	}
	if body.Answer == nil {
		writeRunnerError(w, http.StatusBadRequest, "invalid body: no answer")
		return
	}
	if a.failed(w, r, a.jobs.AnswerAction(context.WithoutCancel(r.Context()), body.Holder, id, *body.Answer)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// decode reads r's body of at most limit bytes into into, a pointer to a body with a holder, and answers whether it
// did; a body too large answers 413, one that is not exactly one such JSON object or names no holder 400.
func decodeRunnerBody(w http.ResponseWriter, r *http.Request, limit int64, into any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	err := dec.Decode(into)
	if err == nil {
		if rest := dec.Decode(&struct{}{}); rest != io.EOF {
			err = errors.New("more than one JSON value")
			if maxErr := (*http.MaxBytesError)(nil); errors.As(rest, &maxErr) {
				err = rest
			}
		}
	}
	if maxErr := (*http.MaxBytesError)(nil); errors.As(err, &maxErr) {
		writeRunnerError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("the body is over %d bytes", limit))
		return false
	}
	if err != nil {
		writeRunnerError(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return false
	}
	if holderOf(into) == "" {
		writeRunnerError(w, http.StatusBadRequest, "invalid body: no holder")
		return false
	}
	return true
}

func holderOf(body any) string {
	switch b := body.(type) {
	case *runner.AnnounceBody:
		return b.Holder
	case *runner.HolderBody:
		return b.Holder
	case *runner.TakeBody:
		return b.Holder
	case *runner.ReportBody:
		return b.Holder
	case *runner.AnswerBody:
		return b.Holder
	}
	return ""
}

// failed answers err, when there is one: 409 with its text for a refusal of the job, WriteStopping for a detached job,
// else 500.
func (a *RunnerAPI) failed(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, factory.ErrJobRefused):
		writeRunnerError(w, http.StatusConflict, err.Error())
	case errors.Is(err, factory.ErrJobDetached):
		WriteStopping(w)
	default:
		a.logger.Error("answer a runner call", "method", r.Method, "path", r.URL.Path, "err", err)
		writeRunnerError(w, http.StatusInternalServerError, err.Error())
	}
	return true
}

func jobID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeRunnerError(w, http.StatusBadRequest, "invalid job id")
		return 0, false
	}
	return id, true
}

func (a *RunnerAPI) holdFor() time.Duration {
	if a.HoldFor <= 0 {
		return DefaultHoldFor
	}
	return a.HoldFor
}

func (a *RunnerAPI) maxBody() int64 {
	if a.MaxBody <= 0 {
		return DefaultMaxRunnerBody
	}
	return a.MaxBody
}

func writeRunnerError(w http.ResponseWriter, status int, text string) {
	writeRunnerJSON(w, status, runner.ProtocolError{Error: text})
}

func writeRunnerJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
