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
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

// DefaultHoldFor is how long RunnerAPI holds a take open waiting for a job or an action, when its HoldFor is zero.
const DefaultHoldFor = 25 * time.Second

// DefaultMaxRunnerBody bounds the body of a report or an action's answer, when RunnerAPI's MaxBody is zero; a diff
// or a design file may be large.
const DefaultMaxRunnerBody = 64 << 20

// maxSmallRunnerBody bounds the body of an announcement, a take and an extension.
const maxSmallRunnerBody = 64 << 10

// RunnerAPI serves the runner protocol under runner.ProtocolPath: each call carries the key as a bearer token and
// the runner's protocol version in runner.ProtocolHeader, and is decoded, handed to Jobs and its answer encoded.
// Set its fields before it serves.
type RunnerAPI struct {
	jobs   runner.Jobs
	key    string
	logger *slog.Logger
	mux    *http.ServeMux
	// HoldFor is how long a take waits for a job or an action before it answers 204; zero means DefaultHoldFor.
	HoldFor time.Duration
	// MaxBody bounds the body of a report or an answer; zero means DefaultMaxRunnerBody.
	MaxBody int64
}

// NewRunner serves jobs to the runners that hold key, logging the calls refused for their key to logger.
func NewRunner(jobs runner.Jobs, key string, logger *slog.Logger) *RunnerAPI {
	a := &RunnerAPI{jobs: jobs, key: key, logger: logger, mux: http.NewServeMux()}
	p := runner.ProtocolPath
	a.mux.HandleFunc("POST "+p+"announce", a.announce)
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
	err := a.jobs.Announce(r.Context(), body.Holder, runner.Announcement{
		Places: body.Places, Unavailable: body.Unavailable,
	})
	if a.failed(w, r, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *RunnerAPI) takeJob(w http.ResponseWriter, r *http.Request) {
	var body runner.HolderBody
	if !decodeRunnerBody(w, r, maxSmallRunnerBody, &body) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), a.holdFor())
	defer cancel()
	id, req, ok, err := a.jobs.TakeJob(ctx, body.Holder)
	if a.failed(w, r, err) {
		return
	}
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeRunnerJSON(w, http.StatusOK, runner.TakenJob{Job: id, Request: req})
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
	// A report read whole is stored even when its runner hangs up, so the copy it sends again is confirmed.
	stored, expected, stop, err := a.jobs.ReportJob(context.WithoutCancel(r.Context()), body.Holder, id, body.Number,
		body.Outputs, body.Session, body.End)
	if a.failed(w, r, err) {
		return
	}
	writeRunnerJSON(w, http.StatusOK, runner.ReportReceipt{Stored: stored, Expected: expected, Stop: stop})
}

func (a *RunnerAPI) takeAction(w http.ResponseWriter, r *http.Request) {
	var body runner.HolderBody
	if !decodeRunnerBody(w, r, maxSmallRunnerBody, &body) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), a.holdFor())
	defer cancel()
	id, req, ok, err := a.jobs.TakeAction(ctx, body.Holder)
	if a.failed(w, r, err) {
		return
	}
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeRunnerJSON(w, http.StatusOK, runner.TakenAction{Job: id, Request: req})
}

func (a *RunnerAPI) answerAction(w http.ResponseWriter, r *http.Request) {
	id, ok := jobID(w, r)
	var body runner.AnswerBody
	if !ok || !decodeRunnerBody(w, r, a.maxBody(), &body) {
		return
	}
	if a.failed(w, r, a.jobs.AnswerAction(context.WithoutCancel(r.Context()), body.Holder, id, body.Answer)) {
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
	if err == nil && dec.Decode(&struct{}{}) != io.EOF {
		err = errors.New("more than one JSON value")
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
	case *runner.ReportBody:
		return b.Holder
	case *runner.AnswerBody:
		return b.Holder
	}
	return ""
}

// failed answers err, when there is one: 409 with its text for a refusal of the job, else 500.
func (a *RunnerAPI) failed(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, factory.ErrJobRefused):
		writeRunnerError(w, http.StatusConflict, err.Error())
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
