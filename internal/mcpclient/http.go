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
	// closed is closed by close, which cancels every request under way with ErrClosed.
	closed chan struct{}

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
	r := &remote{name: s.Name, url: u, log: log, client: &http.Client{}, closed: make(chan struct{})}
	if s.TokenEnv != "" {
		r.token = os.Getenv(s.TokenEnv)
		if r.token == "" {
			return nil, fmt.Errorf("server %q: the variable %q holding its token is not set", s.Name, s.TokenEnv)
		}
	}
	return r, nil
}

// request sends method and reads its response. The lock covers only the session's state, so a request that hangs
// does not hold up others.
func (r *remote) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	ctx, cancel := r.bind(ctx)
	defer cancel()
	r.mu.Lock()
	r.nextID++
	id := r.nextID
	r.mu.Unlock()
	resp, err := r.post(ctx, map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if err := r.refused(method, resp); err != nil {
		return nil, err
	}
	msg, err := readResponse(resp, id)
	if err != nil {
		return nil, fmt.Errorf("read the answer to %s from server %q: %w", method, r.name, err)
	}
	if msg.Error != nil {
		return nil, fmt.Errorf("%s: %w", method, msg.Error)
	}
	if method == "initialize" {
		r.mu.Lock()
		r.sessionID = resp.Header.Get("Mcp-Session-Id")
		r.initialized = true
		r.mu.Unlock()
	}
	return msg.Result, nil
}

func (r *remote) notify(ctx context.Context, method string) error {
	ctx, cancel := r.bind(ctx)
	defer cancel()
	resp, err := r.post(ctx, map[string]any{"jsonrpc": "2.0", "method": method})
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

func (r *remote) post(ctx context.Context, msg any) (*http.Response, error) {
	body, err := json.Marshal(msg)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url.String(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("server %q: %w", r.name, unwrapURLError(err))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if r.token != "" {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}
	r.mu.Lock()
	initialized, sessionID := r.initialized, r.sessionID
	r.mu.Unlock()
	if initialized {
		req.Header.Set("MCP-Protocol-Version", protocolVersion)
		if sessionID != "" {
			req.Header.Set("Mcp-Session-Id", sessionID)
		}
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("server %q: %w", r.name, unwrapURLError(err))
	}
	return resp, nil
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

type rpcMessage struct {
	ID     *int64          `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

// readResponse reads the JSON-RPC response with id from a JSON body or from a text/event-stream body.
func readResponse(resp *http.Response, id int64) (rpcMessage, error) {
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
		if msg.ID == nil || *msg.ID != id {
			return rpcMessage{}, fmt.Errorf("the answer is not the response to request %d", id)
		}
		return msg, nil
	case "text/event-stream":
		return readEventStream(resp.Body, id)
	default:
		return rpcMessage{}, fmt.Errorf("unexpected content type %q", mediaType)
	}
}

// readEventStream reads events until one carries the response with id. Server requests and notifications on the
// stream are skipped: this client offers no capabilities for a server to use.
func readEventStream(body io.Reader, id int64) (rpcMessage, error) {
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
				if msg.Method == "" && msg.ID != nil && *msg.ID == id {
					return msg, nil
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

func (r *remote) close() error {
	close(r.closed)
	r.client.CloseIdleConnections()
	return nil
}
