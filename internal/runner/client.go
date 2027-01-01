package runner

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

	"github.com/schematicx/schematicx/internal/factory"
)

// DefaultRetryWait is the first wait of Client before it sends a call again after a transient failure, when its
// RetryWait is zero; each wait after it is twice as long, up to maxRetryWait.
const DefaultRetryWait = 100 * time.Millisecond

// DefaultCallTimeout is how long one try of a call of Client other than a take or an extension may take when its
// CallTimeout is zero.
const DefaultCallTimeout = time.Minute

// DefaultHeldTimeout is how long one try of a take or an extension may take when Client's HeldTimeout is zero: longer
// than the engine holds either, and short enough that a try whose answer stalls is sent again well inside a job's
// lease of 30 s, which starts when the engine gives the job.
const DefaultHeldTimeout = 15 * time.Second

// ErrCallRefused is the error of a call the engine refused, with a 4xx answer other than 409, so that sending it again
// gets the same answer; a take that answers 410 is sent again under a new number instead.
var ErrCallRefused = errors.New("the engine refused the call")

// ErrWrongKey is the error of a call the engine refused for its key, with a 401 answer of WrongKeyText, which no try
// again mends; it is an ErrCallRefused as well. Any other 401, as a proxy's own, is only an ErrCallRefused.
var ErrWrongKey = errors.New("the engine refused the runner key")

const maxRetryWait = 5 * time.Second

// maxAnswer bounds the answer Client reads; an action's request may carry a design file.
const maxAnswer = 64 << 20

// Client is Jobs over the runner protocol's HTTP endpoints at BaseURL, each call carrying Key and ProtocolVersion.
// A call that fails on the way, by a dropped connection, a timeout or a 5xx answer, is sent again with growing waits
// until it is answered or its ctx ends, so a report is sent with the same number until the engine confirms it. A 409
// answer is an error errors.Is reports as factory.ErrJobRefused; any other refusal is an error at once that it reports
// as ErrCallRefused, and the engine's refusal of Key also as ErrWrongKey. A take carries its client's session and a
// number it keeps while it is sent again, so the engine answers it with the job or action it gave it even when that
// answer was lost, and gives a stale copy nothing.
type Client struct {
	// BaseURL is the engine's server, as http://host:port, without the protocol's path.
	BaseURL string
	Key     string
	// HTTP sends the calls; nil means http.DefaultClient.
	HTTP *http.Client
	// RetryWait is the first wait before a failed call is sent again; zero means DefaultRetryWait.
	RetryWait time.Duration
	// CallTimeout is how long one try of a call may take; zero means DefaultCallTimeout.
	CallTimeout time.Duration
	// HeldTimeout is how long one try of a take or an extension may take; zero means DefaultHeldTimeout.
	HeldTimeout time.Duration
	// Logger receives each failed try that is sent again and each ended take that is sent anew; nil discards them.
	Logger *slog.Logger

	mu      sync.Mutex
	session string
	takes   int64
	// engineVersion is the protocol version the engine's last answer named, 0 for none.
	engineVersion int
}

// Announce sends holder's announcement.
func (c *Client) Announce(ctx context.Context, holder string, a Announcement) error {
	body := AnnounceBody{
		Holder: holder, Places: a.Places, Unavailable: a.Unavailable, Draining: StrictBool(a.Draining), Session: a.Session,
		Protocol: ProtocolVersion,
	}
	if _, err := c.call(ctx, "announce", body, nil, c.callTimeout()); err != nil {
		return fmt.Errorf("announce %s: %w", holder, err)
	}
	return nil
}

// HeldPlaces asks how many runs hold a place on holder.
func (c *Client) HeldPlaces(ctx context.Context, holder string) (int, error) {
	var h HeldPlaces
	if _, err := c.call(ctx, "places", HolderBody{Holder: holder}, &h, c.callTimeout()); err != nil {
		return 0, fmt.Errorf("ask the places held on %s: %w", holder, err)
	}
	return h.Held, nil
}

// TakeJob asks for a job for holder again each time the engine answers that none came, until one comes or ctx ends.
func (c *Client) TakeJob(ctx context.Context, holder string) (int64, TurnRequest, bool, error) {
	var taken TakenJob
	ok, err := c.take(ctx, "jobs/take", holder, &taken)
	if err != nil {
		return 0, TurnRequest{}, false, fmt.Errorf("take a job for %s: %w", holder, err)
	}
	return taken.Job, taken.Request, ok, nil
}

// ExtendJob extends holder's lease on job jobID.
func (c *Client) ExtendJob(ctx context.Context, holder string, jobID int64) (time.Time, bool, *TurnStop, error) {
	var e Extension
	if _, err := c.call(ctx, jobPath(jobID, "extend"), HolderBody{Holder: holder}, &e, c.heldTimeout()); err != nil {
		return time.Time{}, false, nil, fmt.Errorf("extend job %d: %w", jobID, err)
	}
	return e.Until, e.Extended, e.Stop, nil
}

// ReportJob sends report number of job jobID, without what an engine of an older protocol version would refuse.
func (c *Client) ReportJob(ctx context.Context, holder string, jobID, number int64, outputs []Output, session string,
	end *TurnEnd,
) (bool, int64, *TurnStop, error) {
	if !c.engineReadsAnswers() {
		outputs = withoutAnswers(outputs)
	}
	body := ReportBody{Holder: holder, Number: number, Outputs: outputs, Session: session, End: end}
	var r ReportReceipt
	if _, err := c.call(ctx, jobPath(jobID, "reports"), body, &r, c.callTimeout()); err != nil {
		return false, 0, nil, fmt.Errorf("report %d of job %d: %w", number, jobID, err)
	}
	return r.Stored, r.Expected, r.Stop, nil
}

// noteEngineVersion keeps the protocol version named in the engine's answer; one that is no number counts as none.
func (c *Client) noteEngineVersion(named string) {
	version, err := strconv.Atoi(named)
	if err != nil {
		version = 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.engineVersion = version
}

func (c *Client) engineReadsAnswers() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.engineVersion >= answerProtocolVersion
}

// withoutAnswers is outputs as an engine older than answerProtocolVersion reads them: each call by its name, arg, detail
// and state, and no Answer outputs.
func withoutAnswers(outputs []Output) []Output {
	var old []Output
	for _, o := range outputs {
		if o.Kind == Answer {
			continue
		}
		var tools []ToolCall
		for _, call := range o.Tools {
			tools = append(tools, ToolCall{Name: call.Name, Arg: call.Arg, Detail: call.Detail, State: call.State})
		}
		o.Tools = tools
		old = append(old, o)
	}
	return old
}

// TakeAction asks for an action for holder again each time the engine answers that none came, until one comes or ctx
// ends.
func (c *Client) TakeAction(ctx context.Context, holder string) (int64, ActionRequest, bool, error) {
	var taken TakenAction
	ok, err := c.take(ctx, "actions/take", holder, &taken)
	if err != nil {
		return 0, ActionRequest{}, false, fmt.Errorf("take an action for %s: %w", holder, err)
	}
	return taken.Job, taken.Request, ok, nil
}

// AnswerAction sends the answer of action jobID.
func (c *Client) AnswerAction(ctx context.Context, holder string, jobID int64, answer ActionAnswer) error {
	path := "actions/" + strconv.FormatInt(jobID, 10) + "/answer"
	if _, err := c.call(ctx, path, AnswerBody{Holder: holder, Answer: &answer}, nil, c.callTimeout()); err != nil {
		return fmt.Errorf("answer action %d: %w", jobID, err)
	}
	return nil
}

// take posts a take for holder to path, under one new take number, again each time it answers 204, until it answers
// 200, decoded into taken, or ctx ends, which is no error. A take that answers 410 has ended: it is sent again under a
// new number after a wait that grows with each 410 in a row.
func (c *Client) take(ctx context.Context, path, holder string, taken any) (bool, error) {
	body := c.nextTake(holder)
	wait := c.retryWait()
	for ctx.Err() == nil {
		status, err := c.call(ctx, path, body, taken, c.heldTimeout())
		switch {
		case status == http.StatusOK:
			return true, nil
		case status == http.StatusGone:
			if c.Logger != nil {
				c.Logger.Warn("a runner's take has ended; sending a new one", "path", path, "status", status, "err", err)
			}
			if !sleep(ctx, wait) {
				return false, nil
			}
			wait = min(2*wait, maxRetryWait)
			body = c.nextTake(holder)
		case err != nil && ctx.Err() == nil:
			return false, err
		default:
			wait = c.retryWait()
		}
	}
	return false, nil
}

// nextTake is a new take for holder: of the client's session, made at its first take, and numbered one above the last.
func (c *Client) nextTake(holder string) TakeBody {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.session == "" {
		c.session = rand.Text()
	}
	c.takes++
	return TakeBody{Holder: holder, Session: c.session, Take: c.takes}
}

func jobPath(jobID int64, action string) string {
	return "jobs/" + strconv.FormatInt(jobID, 10) + "/" + action
}

// call posts body to path under the protocol's path, sending it again after each transient failure until it is
// answered or ctx ends, each try within timeout, and decodes a 200 answer into answer unless that is nil. It answers
// the status.
func (c *Client) call(ctx context.Context, path string, body, answer any, timeout time.Duration) (int, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return 0, fmt.Errorf("encode %s: %w", path, err)
	}
	wait := c.retryWait()
	for try := 1; ; try++ {
		status, data, err := c.try(ctx, path, payload, timeout)
		// An answer that came is read even when ctx ended meanwhile: the engine acted on the call, and a take's job or
		// action is otherwise held for no one until its lease or deadline passes.
		if err == nil && status == http.StatusOK {
			if answer == nil {
				return status, nil
			}
			if err := json.Unmarshal(data, answer); err != nil {
				return 0, fmt.Errorf("read the answer to %s: %w", path, err)
			}
			return status, nil
		}
		// Kept as well when ctx ended meanwhile: a runner told to stop learns from it that its key is refused.
		if err == nil && status == http.StatusUnauthorized && refusalText(data) == WrongKeyText {
			return status, fmt.Errorf("%w: %w: %s answered %d: %s", ErrCallRefused, ErrWrongKey, path, status, WrongKeyText)
		}
		if ctx.Err() != nil {
			return 0, fmt.Errorf("%s: %w", path, ctx.Err())
		}
		if err == nil {
			switch {
			case status >= 200 && status < 300:
				return status, nil
			case status == http.StatusConflict:
				return status, fmt.Errorf("%w: %s", factory.ErrJobRefused, refusalText(data))
			case status < 500:
				return status, fmt.Errorf("%w: %s answered %d: %s", ErrCallRefused, path, status, refusalText(data))
			}
		}
		c.logFailedTry(path, try, status, err, data)
		if !sleep(ctx, wait) {
			return 0, fmt.Errorf("%s: %w", path, ctx.Err())
		}
		wait = min(2*wait, maxRetryWait)
	}
}

// logFailedTry logs try of a call to path that failed with err, or else answered status with data, and is sent again.
func (c *Client) logFailedTry(path string, try, status int, err error, data []byte) {
	if c.Logger == nil {
		return
	}
	if err != nil {
		c.Logger.Warn("a runner call failed; sending it again", "path", path, "try", try, "err", err)
		return
	}
	c.Logger.Warn("a runner call failed; sending it again", "path", path, "try", try, "status", status,
		"answer", refusalText(data))
}

// sleep waits for d and reports true, or false once ctx ends first.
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

func (c *Client) retryWait() time.Duration {
	if c.RetryWait <= 0 {
		return DefaultRetryWait
	}
	return c.RetryWait
}

func (c *Client) heldTimeout() time.Duration {
	if c.HeldTimeout <= 0 {
		return DefaultHeldTimeout
	}
	return c.HeldTimeout
}

func (c *Client) callTimeout() time.Duration {
	if c.CallTimeout <= 0 {
		return DefaultCallTimeout
	}
	return c.CallTimeout
}

// refusalReadLimit is how long the body of a 401 may still take to arrive once the call's context ended.
const refusalReadLimit = time.Second

// try sends one try of a call, within timeout, and answers its status and body; its error is a failure on the way. Once
// a 401 arrived, its body is read for refusalReadLimit after ctx ended, since only the body tells a refused key.
func (c *Client) try(ctx context.Context, path string, payload []byte, timeout time.Duration) (int, []byte, error) {
	// AfterFunc below cancels in its own goroutine, so a request could still go out after ctx ended.
	if err := ctx.Err(); err != nil {
		return 0, nil, err
	}
	tryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	stopCancel := context.AfterFunc(ctx, cancel)
	defer stopCancel()
	req, err := http.NewRequestWithContext(tryCtx, http.MethodPost, c.BaseURL+ProtocolPath+path,
		bytes.NewReader(payload))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Key)
	req.Header.Set(ProtocolHeader, strconv.Itoa(ProtocolVersion))
	req.Header.Set("Content-Type", "application/json")
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized && stopCancel() {
		stopLateCancel := context.AfterFunc(ctx, func() { time.AfterFunc(refusalReadLimit, cancel) })
		defer stopLateCancel()
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return 0, nil, err
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		c.noteEngineVersion(resp.Header.Get(ProtocolHeader))
	}
	return resp.StatusCode, data, nil
}

// refusalText is the error a refusal's body names, or the body itself when it names none.
func refusalText(data []byte) string {
	var e ProtocolError
	if err := json.Unmarshal(data, &e); err == nil && e.Error != "" {
		return e.Error
	}
	return string(bytes.TrimSpace(data))
}

var _ Jobs = (*Client)(nil)
