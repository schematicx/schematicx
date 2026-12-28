package mcpclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
)

// remote is an MCP server reached at a URL over the streamable HTTP transport. Its token must never reach an error or
// a log line, so neither ever carries the URL, a request's headers or an error answer's body.
type remote struct {
	name   string
	url    *url.URL
	token  string
	log    *slog.Logger
	client *http.Client
	redact redactor
	// closed is closed by close, which cancels every request under way with ErrClosed.
	closed chan struct{}
	// renewing is held while a new session is started; a channel rather than a mutex, so waiting for it can end.
	renewing chan struct{}

	mu        sync.Mutex
	nextID    int64
	sessionID string
	// initialized is set once initialize has been answered; later requests carry the protocol version.
	initialized bool
}

func newRemote(log *slog.Logger, s Server) (*remote, error) {
	u, err := url.Parse(s.URL)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, fmt.Errorf("server %q: the URL does not parse: %w", s.Name, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("server %q: the URL is neither http nor https", s.Name)
	}
	r := &remote{
		name: s.Name, url: u, log: log, client: &http.Client{},
		closed: make(chan struct{}), renewing: make(chan struct{}, 1),
	}
	if s.TokenEnv != "" {
		r.token = os.Getenv(s.TokenEnv)
		if r.token == "" {
			return nil, fmt.Errorf("server %q: the variable %q holding its token is not set", s.Name, s.TokenEnv)
		}
	}
	password, _ := u.User.Password()
	r.redact = newRedactor(r.token, password)
	return r, nil
}

// errSessionExpired is the cause of a 404 to a request carrying a session id: the server no longer knows the session.
var errSessionExpired = errors.New("its session expired")

// request sends method and reads its response. When the server no longer knows the session, a new one is started
// and the request sent once more, as the streamable HTTP transport requires.
func (r *remote) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	ctx, cancel := r.bind(ctx)
	defer cancel()
	result, session, err := r.exchange(ctx, method, params)
	if errors.Is(err, errSessionExpired) {
		if err := r.renew(ctx, session); err != nil {
			return nil, fmt.Errorf("%s: start a new session with server %q: %w", method, r.name, err)
		}
		result, _, err = r.exchange(ctx, method, params)
	}
	return result, err
}

// exchange sends method once and reads its response, returning the session id the request carried. The lock covers
// only the session's state, so a request that hangs does not hold up others.
func (r *remote) exchange(ctx context.Context, method string, params any) (json.RawMessage, string, error) {
	r.mu.Lock()
	r.nextID++
	id := r.nextID
	r.mu.Unlock()
	msg := map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}
	resp, session, err := r.post(ctx, msg, method != "initialize")
	if err != nil {
		return nil, session, fmt.Errorf("%s: %w", method, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound && session != "" {
		return nil, session, fmt.Errorf("server %q answered %s with %s: %w", r.name, method, resp.Status, errSessionExpired)
	}
	if err := r.refused(method, resp); err != nil {
		return nil, session, err
	}
	reply, err := r.readResponse(ctx, resp, id)
	if err != nil {
		return nil, session, fmt.Errorf("read the answer to %s from server %q: %w", method, r.name, err)
	}
	if reply.Error != nil {
		reply.Error.Message = r.redact.redact(reply.Error.Message)
		return nil, session, fmt.Errorf("%s: %w", method, reply.Error)
	}
	if method == "initialize" {
		r.mu.Lock()
		r.sessionID = resp.Header.Get("Mcp-Session-Id")
		r.initialized = true
		r.mu.Unlock()
	}
	return reply.Result, session, nil
}

// renew starts a new session in place of stale, the one a request was refused for. When another request has already
// renewed it, the session that one started is kept. The stale session stays until the new one is initialized, so a
// failed renewal is tried again by the next request.
func (r *remote) renew(ctx context.Context, stale string) error {
	select {
	case r.renewing <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-r.renewing }()
	r.mu.Lock()
	current := r.sessionID
	r.mu.Unlock()
	if current != stale {
		return nil
	}
	r.log.Info("mcp server: its session expired, starting a new one", "server", r.name)
	return initialize(ctx, r)
}

func (r *remote) notify(ctx context.Context, method string) error {
	ctx, cancel := r.bind(ctx)
	defer cancel()
	resp, _, err := r.post(ctx, map[string]any{"jsonrpc": "2.0", "method": method}, true)
	if err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if err := r.refused(method, resp); err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

// bind returns ctx, also cancelled with ErrClosed when the remote is closed.
func (r *remote) bind(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(ctx)
	select {
	case <-r.closed:
		cancel(ErrClosed)
	default:
		go func() {
			select {
			case <-r.closed:
				cancel(ErrClosed)
			case <-ctx.Done():
			}
		}()
	}
	return ctx, func() { cancel(context.Canceled) }
}

// post sends msg, with the session's id and protocol version when inSession and the session is initialized, and
// returns the session id it carried.
func (r *remote) post(ctx context.Context, msg any, inSession bool) (*http.Response, string, error) {
	body, err := json.Marshal(msg)
	if err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url.String(), bytes.NewReader(body))
	if err != nil {
		return nil, "", fmt.Errorf("server %q: %w", r.name, unwrapURLError(err))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if r.token != "" {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}
	r.mu.Lock()
	initialized, sessionID := r.initialized, r.sessionID
	r.mu.Unlock()
	if !initialized || !inSession {
		sessionID = ""
	} else {
		req.Header.Set("MCP-Protocol-Version", protocolVersion)
		if sessionID != "" {
			req.Header.Set("Mcp-Session-Id", sessionID)
		}
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, sessionID, fmt.Errorf("server %q: %w", r.name, unwrapURLError(err))
	}
	return resp, sessionID, nil
}

// unwrapURLError drops the *url.Error around err, whose message holds the URL and so any credentials in it.
func unwrapURLError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err
	}
	return err
}

// refused is an error for a non-2xx answer. The body is left out: a server or proxy may echo the request's headers.
func (r *remote) refused(method string, resp *http.Response) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	r.log.Warn("mcp server refused a request", "server", r.name, "method", method, "status", resp.StatusCode)
	return fmt.Errorf("server %q answered %s with %s", r.name, method, resp.Status)
}

// readResponse reads the JSON-RPC response with id from a JSON body or from a text/event-stream body.
func (r *remote) readResponse(ctx context.Context, resp *http.Response, id int64) (rpcMessage, error) {
	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil {
		return rpcMessage{}, fmt.Errorf("content type: %w", err)
	}
	switch mediaType {
	case "application/json":
		var msg rpcMessage
		if err := json.NewDecoder(resp.Body).Decode(&msg); err != nil {
			return rpcMessage{}, err
		}
		if got, ok := msg.responseID(); !ok || got != id {
			return rpcMessage{}, fmt.Errorf("the answer is not the response to request %d", id)
		}
		return msg, nil
	case "text/event-stream":
		return r.readEventStream(ctx, resp.Body, id)
	default:
		return rpcMessage{}, fmt.Errorf("unexpected content type %q", mediaType)
	}
}

// readEventStream reads events until one carries the response with id. The server's requests on the stream are
// answered as they come, as it may wait for the answer before it sends the response; its notifications are skipped.
func (r *remote) readEventStream(ctx context.Context, body io.Reader, id int64) (rpcMessage, error) {
	lines := bufio.NewScanner(body)
	lines.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	var data []string
	for {
		more := lines.Scan()
		line := lines.Text()
		if !more || line == "" {
			if len(data) > 0 {
				var msg rpcMessage
				if err := json.Unmarshal([]byte(strings.Join(data, "\n")), &msg); err != nil {
					return rpcMessage{}, err
				}
				if got, ok := msg.responseID(); ok && got == id {
					return msg, nil
				}
				if msg.isRequest() {
					r.answer(ctx, msg)
				}
				data = nil
			}
			if !more {
				break
			}
			continue
		}
		if value, ok := strings.CutPrefix(line, "data:"); ok {
			data = append(data, strings.TrimPrefix(value, " "))
		}
	}
	if err := lines.Err(); err != nil {
		return rpcMessage{}, err
	}
	return rpcMessage{}, fmt.Errorf("the stream ended without the response to request %d", id)
}

// answer posts this client's answer to a server's request; a failure is logged, as the request it came with goes on.
func (r *remote) answer(ctx context.Context, request rpcMessage) {
	resp, _, err := r.post(ctx, answer(request), true)
	if err != nil {
		r.log.Warn("mcp server: answer its request", "server", r.name, "method", request.Method, "error", err)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if r.refused(request.Method, resp) == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
	}
}

func (r *remote) close() error {
	close(r.closed)
	r.client.CloseIdleConnections()
	return nil
}
