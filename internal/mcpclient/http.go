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
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
)

// remote is an MCP server reached at a URL over the streamable HTTP transport. Its token must never reach an error or
// a log line, so neither ever carries the URL, a header or anything else the server sent.
type remote struct {
	name   string
	url    *url.URL
	token  string
	access Access
	log    *slog.Logger
	client *http.Client
	// closed is closed by close, which cancels every request under way with ErrClosed.
	closed chan struct{}
	// renewing is held while a new session is started; a channel rather than a mutex, so waiting for it can end.
	renewing chan struct{}

	mu      sync.Mutex
	nextID  int64
	session session
	// sent are the bearer tokens sent so far, also those of the access source renewed since.
	sent []string
}

// session is the state of an MCP session that requests are sent in.
type session struct {
	id string
	// initialized is set once initialize has been answered; later requests carry the protocol version and the id.
	initialized bool
}

func newRemote(log *slog.Logger, s Server) (*remote, error) {
	u, err := url.Parse(s.URL)
	if err != nil {
		// Without the cause, which quotes the URL and so any password in it.
		return nil, fmt.Errorf("server %q: the URL does not parse", s.Name)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("server %q: the URL is neither http nor https", s.Name)
	}
	// A transport of its own: close closes its idle connections, and on http.DefaultTransport that would break requests
	// of other clients in the process whose answers have no body, which Go puts idle before handing them over.
	shared, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, fmt.Errorf("server %q: http.DefaultTransport is a %T, not an *http.Transport", s.Name, http.DefaultTransport)
	}
	client := &http.Client{Transport: shared.Clone(), CheckRedirect: refuseRedirect}
	r := &remote{
		name: s.Name, url: u, log: log, client: client,
		closed: make(chan struct{}), renewing: make(chan struct{}, 1),
	}
	switch {
	case s.TokenEnv != "":
		r.token = os.Getenv(s.TokenEnv)
		if r.token == "" {
			return nil, fmt.Errorf("server %q: the variable %q holding its token is not set", s.Name, s.TokenEnv)
		}
	case s.Access != nil:
		if u.Scheme == "http" && !isLoopback(u.Hostname()) {
			return nil, fmt.Errorf("server %q: its access would go over plain http; use https", s.Name)
		}
		r.access = s.Access
	}
	return r, nil
}

// Exact case: Go's transport bypasses HTTP_PROXY only for lower-case localhost, so other spellings may cross a proxy.
func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// refuseRedirect makes a redirect the answer: following it would send the token, the session id and the tool's
// arguments to an address the operator did not choose, maybe over plain HTTP. It is then refused by its status.
func refuseRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// errSessionExpired is the cause of a 404 to a request carrying a session id: the server no longer knows the session.
var errSessionExpired = errors.New("its session expired")

func (r *remote) current() session {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.session
}

// request sends method in the current session and reads its response. When the server no longer knows the session, a
// new one is started and the request sent once more, as the streamable HTTP transport requires.
func (r *remote) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	ctx, cancel := r.bind(ctx)
	defer cancel()
	s := r.current()
	result, _, err := r.exchange(ctx, s, method, params)
	if errors.Is(err, errSessionExpired) {
		if err := r.renew(ctx, s.id); err != nil {
			return nil, fmt.Errorf("%s: start a new session with server %q: %w", method, r.name, err)
		}
		result, _, err = r.exchange(ctx, r.current(), method, params)
	}
	return result, err
}

// exchange sends method once in s and reads its response, returning the session id the server answered with. The lock
// covers only the remote's state, so a request that hangs does not hold up others.
func (r *remote) exchange(ctx context.Context, s session, method string, params any) (json.RawMessage, string, error) {
	r.mu.Lock()
	r.nextID++
	id := r.nextID
	r.mu.Unlock()
	msg := map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}
	resp, err := r.post(ctx, method, msg, s)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", method, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound && s.initialized && s.id != "" {
		return nil, "", fmt.Errorf("server %q answered %s with status %d: %w", r.name, method, resp.StatusCode, errSessionExpired)
	}
	if err := r.refused(method, resp); err != nil {
		return nil, "", err
	}
	reply, err := r.readResponse(ctx, resp, id, s)
	if err != nil {
		return nil, "", fmt.Errorf("read the answer to %s from server %q: %w", method, r.name, err)
	}
	if reply.Error != nil {
		return nil, "", fmt.Errorf("%s: %w", method, rpcFailure(reply.Error))
	}
	return reply.Result, resp.Header.Get("Mcp-Session-Id"), nil
}

func (r *remote) initialize(ctx context.Context) error {
	ctx, cancel := r.bind(ctx)
	defer cancel()
	h := &handshaking{remote: r}
	if err := handshake(ctx, h); err != nil {
		return err
	}
	r.mu.Lock()
	r.session = h.session
	r.mu.Unlock()
	return nil
}

// handshaking is a session being started. Its messages carry its own state, which the remote takes on only once the
// handshake is done, so that no other request is sent in a session that is not yet initialized.
type handshaking struct {
	remote  *remote
	session session
}

func (h *handshaking) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	result, id, err := h.remote.exchange(ctx, h.session, method, params)
	if err == nil && method == "initialize" {
		h.session = session{id: id, initialized: true}
	}
	return result, err
}

func (h *handshaking) notify(ctx context.Context, method string) error {
	return h.remote.send(ctx, h.session, method)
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
	if r.current().id != stale {
		return nil
	}
	r.log.Info("mcp server: its session expired, starting a new one", "server", r.name)
	return r.initialize(ctx)
}

func (r *remote) notify(ctx context.Context, method string) error {
	ctx, cancel := r.bind(ctx)
	defer cancel()
	return r.send(ctx, r.current(), method)
}

// send sends the notification method in s.
func (r *remote) send(ctx context.Context, s session, method string) error {
	resp, err := r.post(ctx, method, map[string]any{"jsonrpc": "2.0", "method": method}, s)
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

// post sends msg, what in this client's own words, with the session's id and protocol version once s is initialized.
// When the server refuses the access source's token, the access is renewed and msg sent once more.
func (r *remote) post(ctx context.Context, what string, msg any, s session) (*http.Response, error) {
	body, err := json.Marshal(msg)
	if err != nil {
		return nil, err
	}
	token, err := r.bearer(ctx)
	if err != nil {
		return nil, err
	}
	resp, err := r.postOnce(ctx, body, s, token)
	if err != nil || resp.StatusCode != http.StatusUnauthorized || r.token != "" {
		return resp, err
	}
	if r.access == nil {
		_ = resp.Body.Close()
		return nil, r.signInNeeded(fmt.Errorf("server %q refused a request without access: %w", r.name, ErrSignInNeeded))
	}
	_ = resp.Body.Close()
	r.log.Info("mcp server refused its access, renewing it", "server", r.name)
	if token, err = r.access.Renew(ctx, token); err != nil {
		return nil, r.accessError("renew its access", ctx, err)
	}
	if resp, err = r.postOnce(ctx, body, s, token); err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		_ = resp.Body.Close()
		r.log.Warn("mcp server refused its renewed access", "server", r.name, "request", what)
		if err := r.access.Refuse(ctx, token); err != nil {
			r.log.Error("mcp server refused its renewed access, which could not be ended", "server", r.name, "err", err)
		}
		return nil, r.signInNeeded(fmt.Errorf("server %q refused its renewed access: %w", r.name, ErrSignInNeeded))
	}
	return resp, nil
}

// bearer is the token to send: the one from TokenEnv, the access source's, or none.
func (r *remote) bearer(ctx context.Context) (string, error) {
	if r.token != "" || r.access == nil {
		return r.token, nil
	}
	token, err := r.access.Token(ctx)
	if err != nil {
		return "", r.accessError("read its access", ctx, err)
	}
	return token, nil
}

// accessError is err of the access source: ErrSignInNeeded when err says only a sign-in ends it, else err itself, as a
// token endpoint that cannot be reached may answer again.
func (r *remote) accessError(what string, ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("server %q: %s: %w", r.name, what, context.Cause(ctx))
	}
	if needed, ok := errors.AsType[signInNeeder](err); ok && needed.SignInNeeded() {
		return r.signInNeeded(fmt.Errorf("server %q: %s: %w: %w", r.name, what, ErrSignInNeeded, err))
	}
	return fmt.Errorf("server %q: %s: %w", r.name, what, err)
}

// signInNeeded is err as the SignInNeededError of r's server.
func (r *remote) signInNeeded(err error) error {
	return &SignInNeededError{Server: r.name, err: err}
}

// postOnce posts body once with token as its bearer token.
func (r *remote) postOnce(ctx context.Context, body []byte, s session, token string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url.String(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("server %q: %w", r.name, malformed("the request could not be made", err))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
		r.mu.Lock()
		if !slices.Contains(r.sent, token) {
			r.sent = append(r.sent, token)
		}
		r.mu.Unlock()
	}
	if s.initialized {
		req.Header.Set("MCP-Protocol-Version", protocolVersion)
		if s.id != "" {
			req.Header.Set("Mcp-Session-Id", s.id)
		}
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("server %q: %w", r.name, malformed("the request failed", err))
	}
	return resp, nil
}

func (r *remote) bearers() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.sent)
}

// refused is an error for a non-2xx answer to what, this client's own words for what it sent. It has the status code
// only: a server or proxy chooses its reason phrase and may echo the request's headers in its body.
func (r *remote) refused(what string, resp *http.Response) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	r.log.Warn("mcp server refused a request", "server", r.name, "request", what, "status", resp.StatusCode)
	return fmt.Errorf("server %q answered %s with status %d", r.name, what, resp.StatusCode)
}

// readResponse reads the JSON-RPC response with id from a JSON body or from a text/event-stream body, answering the
// server's requests on a stream in s.
func (r *remote) readResponse(ctx context.Context, resp *http.Response, id int64, s session) (rpcMessage, error) {
	contentType := resp.Header.Get("Content-Type")
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return rpcMessage{}, serverError("the content type does not parse", contentType)
	}
	switch mediaType {
	case "application/json":
		var msg rpcMessage
		if err := json.NewDecoder(io.LimitReader(resp.Body, maxMessage)).Decode(&msg); err != nil {
			return rpcMessage{}, malformed("the answer is not JSON-RPC", err)
		}
		if got, ok := msg.responseID(); !ok || got != id {
			return rpcMessage{}, fmt.Errorf("the answer is not the response to request %d", id)
		}
		return msg, nil
	case "text/event-stream":
		return r.readEventStream(ctx, resp.Body, id, s)
	default:
		return rpcMessage{}, serverError("unexpected content type", contentType)
	}
}

// readEventStream reads events until one carries the response with id. The server's requests on the stream are
// answered as they come, as it may wait for the answer before it sends the response; its notifications are skipped.
func (r *remote) readEventStream(ctx context.Context, body io.Reader, id int64, s session) (rpcMessage, error) {
	lines := bufio.NewScanner(body)
	lines.Buffer(make([]byte, 0, 64*1024), maxMessage)
	lines.Split((&eventLines{}).split)
	var data []byte
	hasData := false
	for {
		more := lines.Scan()
		if !more {
			if err := lines.Err(); err != nil {
				return rpcMessage{}, malformed("the event stream could not be read", err)
			}
		}
		line := lines.Text()
		if !more || line == "" {
			if hasData {
				var msg rpcMessage
				if err := json.Unmarshal(data, &msg); err != nil {
					return rpcMessage{}, malformed("an event is not JSON-RPC", err)
				}
				if got, ok := msg.responseID(); ok && got == id {
					return msg, nil
				}
				if msg.isRequest() {
					r.answer(ctx, msg, s)
				}
				data, hasData = data[:0], false
			}
			if !more {
				break
			}
			continue
		}
		if value, ok := strings.CutPrefix(line, "data:"); ok {
			value = strings.TrimPrefix(value, " ")
			if hasData {
				data = append(data, '\n')
			}
			if len(data)+len(value) > maxMessage {
				return rpcMessage{}, fmt.Errorf("an event is larger than %d bytes", maxMessage)
			}
			data = append(data, value...)
			hasData = true
		}
	}
	return rpcMessage{}, fmt.Errorf("the stream ended without the response to request %d", id)
}

// eventLines splits an event stream into lines ended by CRLF, LF or CR, as the SSE standard allows. A CR ends its line
// at once, so that an event a server sends before waiting for an answer is not held back; an LF right after it is skipped.
type eventLines struct {
	afterCR bool
}

func (e *eventLines) split(data []byte, atEOF bool) (advance int, token []byte, err error) {
	skip := 0
	if e.afterCR && len(data) > 0 {
		e.afterCR = false
		if data[0] == '\n' {
			skip = 1
		}
	}
	rest := data[skip:]
	if i := bytes.IndexAny(rest, "\r\n"); i >= 0 {
		e.afterCR = rest[i] == '\r'
		return skip + i + 1, rest[:i], nil
	}
	if atEOF && len(rest) > 0 {
		return len(data), rest, nil
	}
	// The skipped LF is consumed even when no line follows yet, as afterCR no longer remembers it.
	return skip, nil, nil
}

// answer posts this client's answer to a server's request in s; a failure is logged, as the request it came with goes
// on.
func (r *remote) answer(ctx context.Context, request rpcMessage, s session) {
	resp, err := r.post(ctx, "an answer to a request of the server", answer(request), s)
	if err != nil {
		r.log.Warn("mcp server: answer its request", "server", r.name, "error", err)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if r.refused("the answer to its request", resp) == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
	}
}

func (r *remote) close() error {
	close(r.closed)
	r.client.CloseIdleConnections()
	return nil
}
