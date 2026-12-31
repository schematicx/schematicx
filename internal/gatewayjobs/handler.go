package gatewayjobs

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// ProtocolPath is the path under which the protocol's endpoints are served: PUT settings, POST take, POST
// jobs/{id}/wanted and POST jobs/{id}/answer.
const ProtocolPath = "/gateway-jobs/v1/"

// DefaultHoldFor is how long Handler holds a take open waiting for a job, when its HoldFor is zero. It stays below
// DefaultHeldTimeout, so the Taker's try is answered before it gives up on it.
const DefaultHoldFor = 10 * time.Second

// maxAnswerBody bounds an answer's body; a diff or a file of a repo may be large.
const maxAnswerBody = 64 << 20

const maxTakeBody = 64 << 10

const maxSettingsBody = 1 << 20

// Settings are what a gateway announces with PUT settings before it takes jobs: the names of the identities it holds a
// token for, in the order its settings write them, the repos whose pull requests it merges, and the repos it serves.
type Settings struct {
	Identities []string `json:"identities"`
	MayMerge   []string `json:"mayMerge"`
	Repos      []string `json:"repos"`
}

// TakeBody is the body of POST take. Session names the Taker, a new one each time it starts, and Take numbers its
// takes from 1, growing with each new take and the same each time one is sent again: a take that was given a job is
// answered with that job again until the gateway answers it, with 1 ms left once its caller gave up, and a take
// numbered below one seen of the same session, or of a session that has ended, is a stale copy answered 410. A take
// numbered above 1 of a session the board never saw, as one begun with an engine before this one, is answered 404, so
// the Taker begins a new session.
type TakeBody struct {
	Session string `json:"session"`
	Take    int64  `json:"take"`
}

// AnswerBody is the body of POST jobs/{id}/answer. Board is the Job's; an answer to a job of another board is
// answered 404, as the board never held it.
type AnswerBody struct {
	Board  string  `json:"board"`
	Answer *Answer `json:"answer"`
}

// WantedBody is the body of POST jobs/{id}/wanted: the Job's board. A job of another board is not wanted.
type WantedBody struct {
	Board string `json:"board"`
}

// AnswerReceipt answers POST jobs/{id}/answer: Stored is false when an answer to the job was stored before, or its
// caller no longer waits, so the answer is not needed and the job must not be carried out again.
type AnswerReceipt struct {
	Stored bool `json:"stored"`
}

// WantedReceipt answers POST jobs/{id}/wanted, which is held until the job's caller no longer waits for it, or the job
// is no longer on the board, or the hold ends: Wanted is false in the first two cases, so the gateway stops carrying the
// job out and answers it.
type WantedReceipt struct {
	Wanted bool `json:"wanted"`
}

// ProtocolError is the body of every refusal: what was wrong.
type ProtocolError struct {
	Error string `json:"error"`
}

// Handler serves a Board's jobs under ProtocolPath to the callers that hold its key as a bearer token. Set its
// fields before it serves.
type Handler struct {
	board  *Board
	key    string
	logger *slog.Logger
	mux    *http.ServeMux
	takes  takeSequence
	// HoldFor is how long a take waits for a job before it answers 204; zero means DefaultHoldFor.
	HoldFor time.Duration
	// OnSettings is handed each announcement of the gateway's settings. While it is set and none came, a take answers
	// 428, so a gateway that announced to an engine before it started again announces again. Nil drops them.
	OnSettings func(Settings)
	announced  atomic.Bool
}

// NewHandler serves board's jobs to the holders of key, logging the calls refused for their key to logger.
func NewHandler(board *Board, key string, logger *slog.Logger) *Handler {
	h := &Handler{board: board, key: key, logger: logger, mux: http.NewServeMux(), takes: newTakeSequence()}
	h.mux.HandleFunc("PUT "+ProtocolPath+"settings", h.settings)
	h.mux.HandleFunc("POST "+ProtocolPath+"take", h.take)
	h.mux.HandleFunc("POST "+ProtocolPath+"jobs/{id}/wanted", h.wanted)
	h.mux.HandleFunc("POST "+ProtocolPath+"jobs/{id}/answer", h.answer)
	return h
}

// ServeHTTP refuses a call without the key with 401 before it reaches the board.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	given, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || h.key == "" || subtle.ConstantTimeCompare([]byte(given), []byte(h.key)) != 1 {
		h.logger.Warn("refused a gateway jobs call without the right key", "method", r.Method, "path", r.URL.Path,
			"remote", r.RemoteAddr)
		writeError(w, http.StatusUnauthorized, "the gateway jobs key is missing or wrong")
		return
	}
	h.mux.ServeHTTP(w, r)
}

// settings hands the gateway's announced settings to OnSettings and answers 204.
func (h *Handler) settings(w http.ResponseWriter, r *http.Request) {
	var body Settings
	if !decode(w, r, maxSettingsBody, &body) {
		return
	}
	if h.OnSettings != nil {
		h.OnSettings(body)
		h.announced.Store(true)
	}
	w.WriteHeader(http.StatusNoContent)
}

// take holds a take for up to HoldFor and answers the job the board gives, or 204 when none came. The hold ends
// with the request's context, so a gateway that is gone takes no job: serve it with contexts that do not end at the
// server's shutdown, or takes are answered at once, over and over. Board.Close ends it too.
func (h *Handler) take(w http.ResponseWriter, r *http.Request) {
	var body TakeBody
	if !decode(w, r, maxTakeBody, &body) {
		return
	}
	if body.Session == "" || body.Take < 1 {
		writeError(w, http.StatusBadRequest, "invalid body: no session or a take numbered below 1")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.holdFor())
	defer cancel()
	unannounced := func() bool { return h.OnSettings != nil && !h.announced.Load() }
	j, got := h.takes.serve(ctx, body, h.board, unannounced)
	switch got {
	case takeUnannounced:
		writeError(w, http.StatusPreconditionRequired, "the engine has no settings of the gateway: announce them first")
	case takeEnded:
		writeError(w, http.StatusGone, "the take has ended: send a new one")
	case takeUnknownSession:
		writeError(w, http.StatusNotFound, "the board does not know the take's session: begin a new one")
	case takeGiven:
		writeJSON(w, http.StatusOK, j)
	case takeNothing:
		if h.board.isClosed() {
			writeError(w, http.StatusServiceUnavailable, errClosed.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// wanted holds for up to HoldFor, as take does, and answers whether the job's caller still waits for it.
func (h *Handler) wanted(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, "invalid job id")
		return
	}
	var body WantedBody
	if !decode(w, r, maxTakeBody, &body) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.holdFor())
	defer cancel()
	writeJSON(w, http.StatusOK, WantedReceipt{Wanted: h.board.wanted(ctx, body.Board, id)})
}

func (h *Handler) answer(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, "invalid job id")
		return
	}
	var body AnswerBody
	if !decode(w, r, maxAnswerBody, &body) {
		return
	}
	if body.Answer == nil {
		writeError(w, http.StatusBadRequest, "invalid body: no answer")
		return
	}
	stored, err := h.board.answer(body.Board, id, *body.Answer)
	switch {
	case errors.Is(err, errUnknownJob):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, errNotTaken):
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeJSON(w, http.StatusOK, AnswerReceipt{Stored: stored})
	}
}

func (h *Handler) holdFor() time.Duration {
	if h.HoldFor <= 0 {
		return DefaultHoldFor
	}
	return h.HoldFor
}

// takeSequence is the takes of the gateway: its session, the highest take number seen in it and the last one given a
// job, with the job's id. Its fields are read and set only while turn holds a token, so takes run one at a time.
type takeSequence struct {
	turn    chan struct{}
	session string
	// ended keeps every session of the program's life: a late take of a forgotten one would end the current one.
	ended   map[string]bool
	highest int64
	given   int64
	job     int64
}

type takeOutcome int

const (
	takeNothing takeOutcome = iota
	takeGiven
	takeEnded
	takeUnknownSession
	takeUnannounced
)

func newTakeSequence() takeSequence {
	return takeSequence{turn: make(chan struct{}, 1), ended: map[string]bool{}}
}

// serve admits the take, then answers takeUnannounced while unannounced holds, then gives its job.
func (s *takeSequence) serve(ctx context.Context, body TakeBody, board *Board, unannounced func() bool) (Job,
	takeOutcome,
) {
	select {
	case s.turn <- struct{}{}:
	case <-ctx.Done():
		return Job{}, takeNothing
	}
	defer func() { <-s.turn }()
	before := s.session
	if refused, ok := s.admit(body.Session, body.Take); !ok {
		return Job{}, refused
	}
	if before != "" && before != s.session {
		board.loseTaken()
	}
	if unannounced() {
		return Job{}, takeUnannounced
	}
	if body.Take == s.given {
		j, ok := board.retake(s.job)
		if !ok {
			return Job{}, takeEnded
		}
		return j, takeGiven
	}
	for {
		if ctx.Err() != nil {
			return Job{}, takeNothing
		}
		j, changed, ok := board.next()
		if ok {
			s.given, s.job = body.Take, j.ID
			return j, takeGiven
		}
		if board.isClosed() {
			return Job{}, takeNothing
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return Job{}, takeNothing
		}
	}
}

// admit records take of session and reports whether it is current: not below the highest take of session seen, and
// of no session that ended, else it is refused as takeEnded; a session not seen before begins at take 1, else it is
// refused as takeUnknownSession. A new session ends the one before it.
func (s *takeSequence) admit(session string, take int64) (refused takeOutcome, ok bool) {
	if session != s.session {
		if s.ended[session] {
			return takeEnded, false
		}
		if take > 1 {
			return takeUnknownSession, false
		}
		if s.session != "" {
			s.ended[s.session] = true
		}
		s.session, s.highest, s.given, s.job = session, 0, 0, 0
	}
	if take < s.highest {
		return takeEnded, false
	}
	s.highest = take
	return takeNothing, true
}

// decode reads r's body of at most limit bytes into into, and answers whether it did; a body too large answers 413,
// one that is not such a JSON object 400.
func decode(w http.ResponseWriter, r *http.Request, limit int64, into any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	err := dec.Decode(into)
	if maxErr := (*http.MaxBytesError)(nil); errors.As(err, &maxErr) {
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("the body is over %d bytes", limit))
		return false
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return false
	}
	return true
}

func writeError(w http.ResponseWriter, status int, text string) {
	writeJSON(w, status, ProtocolError{Error: text})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
