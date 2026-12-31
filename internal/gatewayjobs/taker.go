package gatewayjobs

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// DefaultRetryWait is the first wait of Taker before it sends a call again after a transient failure, when its
// RetryWait is zero; each wait after it is twice as long, up to maxRetryWait.
const DefaultRetryWait = 100 * time.Millisecond

// DefaultHeldTimeout is how long one try of a take may take when Taker's HeldTimeout is zero: longer than the board's
// handler holds one.
const DefaultHeldTimeout = 15 * time.Second

// DefaultCallTimeout is how long one try of an answer may take when Taker's CallTimeout is zero.
const DefaultCallTimeout = time.Minute

// ErrCallRefused is the error of a call the engine refused with a 4xx answer, so that sending it again gets the same
// answer; a take that answers 410 is sent again under a new number instead.
var ErrCallRefused = errors.New("the engine refused the call")

// ErrWrongKey is the error of a call the engine refused for its key, which no try again mends.
var ErrWrongKey = errors.New("the engine refused the gateway jobs key")

// ErrJobUnknown is the error of an answer to a job the engine's board does not know, as one of the board of an engine
// that has since started again: no caller waits for it.
var ErrJobUnknown = errors.New("the engine's board does not know the job")

const maxRetryWait = 5 * time.Second

// Taker takes the jobs of a Board served by Handler at BaseURL, holding Key, and hands in their answers. A call that
// fails on the way, by a dropped connection, a timeout or a 5xx answer, is sent again with growing waits until it is
// answered or its ctx ends; a take keeps its number while it is sent again, so a job whose take's answer was lost is
// given again and not lost.
type Taker struct {
	// BaseURL is the engine's server, as http://host:port, without the protocol's path.
	BaseURL string
	Key     string
	// HTTP sends the calls; nil means http.DefaultClient.
	HTTP *http.Client
	// RetryWait is the first wait before a failed call is sent again; zero means DefaultRetryWait.
	RetryWait time.Duration
	// HeldTimeout is how long one try of a take may take; zero means DefaultHeldTimeout.
	HeldTimeout time.Duration
	// CallTimeout is how long one try of an answer may take; zero means DefaultCallTimeout.
	CallTimeout time.Duration
	// Logger receives each failed try that is sent again; nil discards them.
	Logger *slog.Logger

	mu      sync.Mutex
	session string
	takes   int64
	// settings are the last ones Announce sent, sent again when the engine answers a take that it holds none.
	settings *Settings
}

// Take asks for a job again each time the board answers that none came, until one comes or ctx ends, which reports
// false and no error. When the engine answers that it holds no settings of the gateway, or that its board does not know
// the take's session, as after it started again, Take announces the settings Announce last sent again, under a new
// session for the latter, and goes on; with none sent, the first is an error. A refused key is an error wrapping
// ErrWrongKey.
func (t *Taker) Take(ctx context.Context) (Job, bool, error) {
	body := t.nextTake()
	wait := t.retryWait()
	for ctx.Err() == nil {
		var j Job
		status, err := t.call(ctx, http.MethodPost, "take", body, &j, t.heldTimeout())
		switch {
		case status == http.StatusOK:
			return j, true, nil
		case status == http.StatusPreconditionRequired:
			settings := t.announced()
			if settings == nil {
				return Job{}, false, fmt.Errorf("take a gateway job: %w", err)
			}
			if err := t.Announce(ctx, *settings); err != nil && ctx.Err() == nil {
				return Job{}, false, err
			}
		case status == http.StatusNotFound && body.Take > 1:
			body = t.newSession()
			if settings := t.announced(); settings != nil {
				if err := t.Announce(ctx, *settings); err != nil && ctx.Err() == nil {
					return Job{}, false, err
				}
			}
		case status == http.StatusGone:
			if !sleep(ctx, wait) {
				return Job{}, false, nil
			}
			wait = min(2*wait, maxRetryWait)
			body = t.nextTake()
		case err != nil && ctx.Err() == nil:
			return Job{}, false, fmt.Errorf("take a gateway job: %w", err)
		default:
			wait = t.retryWait()
		}
	}
	return Job{}, false, nil
}

// Answer hands in the answer of job, and reports whether its board stored it: false when it held an answer before or
// the job's caller no longer waits. A board that does not know the job, as one the engine started again with, refuses
// it with an error wrapping ErrJobUnknown.
func (t *Taker) Answer(ctx context.Context, job Job, answer Answer) (bool, error) {
	var receipt AnswerReceipt
	path := "jobs/" + strconv.FormatInt(job.ID, 10) + "/answer"
	body := AnswerBody{Board: job.Board, Answer: &answer}
	status, err := t.call(ctx, http.MethodPost, path, body, &receipt, t.callTimeout())
	if status == http.StatusNotFound {
		return false, fmt.Errorf("answer gateway job %d: %w: %w", job.ID, ErrJobUnknown, err)
	}
	if err != nil {
		return false, fmt.Errorf("answer gateway job %d: %w", job.ID, err)
	}
	return receipt.Stored, nil
}

// Wanted waits up to the board's hold for job's caller to stop waiting for it, and reports false once it has or the
// board no longer holds the job, true when the hold ended first.
func (t *Taker) Wanted(ctx context.Context, job Job) (bool, error) {
	var receipt WantedReceipt
	path := "jobs/" + strconv.FormatInt(job.ID, 10) + "/wanted"
	if _, err := t.call(ctx, http.MethodPost, path, WantedBody{Board: job.Board}, &receipt, t.heldTimeout()); err != nil {
		return false, fmt.Errorf("ask whether gateway job %d is wanted: %w", job.ID, err)
	}
	return receipt.Wanted, nil
}

// Announce sends the gateway's settings to the engine, which a gateway does before it takes jobs, and keeps them for
// Take to send again.
func (t *Taker) Announce(ctx context.Context, settings Settings) error {
	t.mu.Lock()
	t.settings = &settings
	t.mu.Unlock()
	if _, err := t.call(ctx, http.MethodPut, "settings", settings, nil, t.callTimeout()); err != nil {
		return fmt.Errorf("announce the gateway's settings: %w", err)
	}
	return nil
}

func (t *Taker) announced() *Settings {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.settings
}

func (t *Taker) nextTake() TakeBody {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.session == "" {
		t.session = rand.Text()
	}
	t.takes++
	return TakeBody{Session: t.session, Take: t.takes}
}

// newSession begins a new session and is its first take.
func (t *Taker) newSession() TakeBody {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.session, t.takes = rand.Text(), 1
	return TakeBody{Session: t.session, Take: t.takes}
}

// call sends body with method to path under the protocol's path, sending it again after each transient failure until it is
// answered or ctx ends, each try within timeout, and decodes a 200 answer into answer. It answers the status; a 2xx
// other than 200 and a 410 are no error.
func (t *Taker) call(ctx context.Context, method, path string, body, answer any, timeout time.Duration) (int,
	error,
) {
	payload, err := json.Marshal(body)
	if err != nil {
		return 0, fmt.Errorf("encode %s: %w", path, err)
	}
	wait := t.retryWait()
	for try := 1; ; try++ {
		status, data, err := t.try(ctx, method, path, payload, timeout)
		// An answer that came is read even when ctx ended meanwhile: a take's job is otherwise held for no one.
		if err == nil && status == http.StatusOK {
			if err := json.Unmarshal(data, answer); err != nil {
				return 0, fmt.Errorf("read the answer to %s: %w", path, err)
			}
			return status, nil
		}
		if ctx.Err() != nil {
			return 0, fmt.Errorf("%s: %w", path, ctx.Err())
		}
		if err == nil {
			switch {
			case status >= 200 && status < 300, status == http.StatusGone:
				return status, nil
			case status == http.StatusUnauthorized:
				return status, fmt.Errorf("%w: %w: %s answered %d: %s", ErrCallRefused, ErrWrongKey, path, status,
					refusalText(data))
			case status < 500:
				return status, fmt.Errorf("%w: %s answered %d: %s", ErrCallRefused, path, status, refusalText(data))
			}
		}
		if t.Logger != nil {
			t.Logger.Warn("a gateway jobs call failed; sending it again", "path", path, "try", try, "status", status,
				"err", err)
		}
		if !sleep(ctx, wait) {
			return 0, fmt.Errorf("%s: %w", path, ctx.Err())
		}
		wait = min(2*wait, maxRetryWait)
	}
}

func (t *Taker) try(ctx context.Context, method, path string, payload []byte, timeout time.Duration) (int, []byte,
	error,
) {
	tryCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(tryCtx, method, t.BaseURL+ProtocolPath+path,
		bytes.NewReader(payload))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+t.Key)
	req.Header.Set("Content-Type", "application/json")
	client := t.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswerBody+maxTakeBody))
	if err != nil {
		return 0, nil, err
	}
	return resp.StatusCode, data, nil
}

func refusalText(data []byte) string {
	var e ProtocolError
	if err := json.Unmarshal(data, &e); err == nil && e.Error != "" {
		return e.Error
	}
	return string(bytes.TrimSpace(data))
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (t *Taker) retryWait() time.Duration {
	if t.RetryWait <= 0 {
		return DefaultRetryWait
	}
	return t.RetryWait
}

func (t *Taker) heldTimeout() time.Duration {
	if t.HeldTimeout <= 0 {
		return DefaultHeldTimeout
	}
	return t.HeldTimeout
}

func (t *Taker) callTimeout() time.Duration {
	if t.CallTimeout <= 0 {
		return DefaultCallTimeout
	}
	return t.CallTimeout
}
