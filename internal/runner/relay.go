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
	"net"
	"net/http"
	"net/http/httptrace"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// relayGitPrefix is where git reaches the repos at the relay, and at the engine it forwards to.
const relayGitPrefix = "/git/"

const relayMCPPrefix = "/mcp/"

// Relay is the runner's address on this machine for its agents, so that none of them learns the engine's address: each
// turn's MCP calls go to a path of the relay's own, forwarded to the turn's MCP URL's path at Engine (or to the URL
// itself without Engine), and git's requests under /git/ are forwarded to Engine. It passes on each caller's own
// Authorization and adds none. A git request the engine refuses or drops answers 502 at once. An MCP call is held while
// the engine cannot be reached and sent when it can, but never sent twice: one that fails after it may have reached the
// engine answers a JSON-RPC error saying so. An MCP call is cut at its turn's time limit and when its turn ends.
type Relay struct {
	// Engine is the engine's address, such as http://engine:8080, that git's requests and MCP calls are forwarded to;
	// "" answers git 404 and sends MCP calls to the turn's MCP URL as it is.
	Engine string
	// Dial opens the connections the relay forwards over; nil dials directly.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// Logger receives the calls that could not be forwarded; nil discards them.
	Logger *slog.Logger

	mu        sync.Mutex
	engine    *url.URL
	listener  net.Listener
	server    *http.Server
	transport *http.Transport
	turns     map[string]relayTurn
}

type relayTurn struct {
	target *url.URL
	limit  time.Duration
	ended  context.Context
}

// Start listens on 127.0.0.1 at a free port and serves until Stop.
func (r *Relay) Start(ctx context.Context) error {
	var engine *url.URL
	if r.Engine != "" {
		u, err := url.Parse(r.Engine)
		if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
			return fmt.Errorf("the engine's address %q is not an http or https URL", r.Engine)
		}
		engine = u
	}
	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listen for the relay: %w", err)
	}
	// The engine is reached directly, as the runner's own calls to it are.
	dial := r.Dial
	if dial == nil {
		dial = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	transport := &http.Transport{
		DialContext:  dial,
		MaxIdleConns: 100, MaxIdleConnsPerHost: 100, IdleConnTimeout: 90 * time.Second,
	}
	mux := http.NewServeMux()
	mux.HandleFunc(relayMCPPrefix, r.serveMCP)
	mux.HandleFunc(relayGitPrefix, func(w http.ResponseWriter, req *http.Request) {
		if engine == nil {
			http.NotFound(w, req)
			return
		}
		target := *engine
		target.Path = strings.TrimSuffix(engine.Path, "/") + req.URL.Path
		// The gateway behind the engine answers only a Host of localhost, against pages that rebind their name to it;
		// the run's key still decides what git may do.
		r.forward(w, req, &target, "localhost")
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	r.mu.Lock()
	r.engine, r.listener, r.server, r.transport, r.turns = engine, listener, server, transport, map[string]relayTurn{}
	r.mu.Unlock()
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			r.logger().Error("serve the relay", "err", err)
		}
	}()
	return nil
}

// Stop ends every call under way and stops serving.
func (r *Relay) Stop() {
	r.mu.Lock()
	server, transport := r.server, r.transport
	r.mu.Unlock()
	if server == nil {
		return
	}
	_ = server.Close()
	transport.CloseIdleConnections()
}

// URL is the relay's address, such as http://127.0.0.1:41234, once started.
func (r *Relay) URL() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return "http://" + r.listener.Addr().String()
}

// Register gives a turn whose MCP endpoint is at mcpURL a local endpoint of its own, answered until unregister or until
// ended ends, each call within limit when it is positive.
func (r *Relay) Register(ended context.Context, mcpURL string, limit time.Duration) (local string, unregister func(),
	err error,
) {
	target, err := url.Parse(mcpURL)
	if err != nil || target.Host == "" {
		return "", nil, fmt.Errorf("the turn's MCP URL is not a URL: %q", mcpURL)
	}
	id := rand.Text()
	r.mu.Lock()
	// The engine builds the URL from its own listen address, which names its own machine, not the one the runner reaches.
	if r.engine != nil {
		path := target.Path
		target = &url.URL{
			Scheme: r.engine.Scheme, Host: r.engine.Host, User: r.engine.User,
			Path: strings.TrimSuffix(r.engine.Path, "/") + path, RawQuery: target.RawQuery,
		}
	}
	r.turns[id] = relayTurn{target: target, limit: limit, ended: ended}
	base := "http://" + r.listener.Addr().String()
	r.mu.Unlock()
	return base + relayMCPPrefix + id, func() {
		r.mu.Lock()
		delete(r.turns, id)
		r.mu.Unlock()
	}, nil
}

// relayMaxMCPBody bounds an MCP call's body, which the relay holds whole so that it can send it again.
const relayMaxMCPBody = 16 << 20

func (r *Relay) serveMCP(w http.ResponseWriter, req *http.Request) {
	id, rest, _ := strings.Cut(strings.TrimPrefix(req.URL.Path, relayMCPPrefix), "/")
	r.mu.Lock()
	turn, ok := r.turns[id]
	r.mu.Unlock()
	if !ok {
		http.NotFound(w, req)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, relayMaxMCPBody))
	if err != nil {
		http.Error(w, "read the call: "+err.Error(), http.StatusBadRequest)
		return
	}
	req.Body, req.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	ctx, cancel := context.WithCancel(req.Context())
	if turn.limit > 0 {
		ctx, cancel = context.WithTimeout(req.Context(), turn.limit)
	}
	defer cancel()
	//nolint:contextcheck // a call also ends with its turn, not only with its request
	defer context.AfterFunc(turn.ended, cancel)()
	target := *turn.target
	if rest != "" {
		target.Path = strings.TrimSuffix(target.Path, "/") + "/" + rest
	}
	holding := &holdingTransport{base: r.transport, body: body}
	proxy := r.proxy(&target, "", holding)
	proxy.ErrorHandler = func(w http.ResponseWriter, out *http.Request, err error) {
		r.logger().Warn("forward a call to the engine", "err", err)
		switch {
		case errors.Is(err, errMaybeDelivered):
			writeMaybeDelivered(w, body)
		case turn.ended.Err() != nil:
			http.Error(w, "the turn ended during the call", http.StatusBadGateway)
		case errors.Is(out.Context().Err(), context.DeadlineExceeded):
			http.Error(w, "the engine did not answer within the call's time limit", http.StatusGatewayTimeout)
		default:
			http.Error(w, "the engine did not answer: "+err.Error(), http.StatusBadGateway)
		}
	}
	proxy.ServeHTTP(w, req.WithContext(ctx))
}

// errMaybeDelivered marks a call that failed after some of it was sent, which the engine may have carried out.
var errMaybeDelivered = errors.New("the call may have reached the engine")

// holdingTransport sends one MCP call, whose body it holds, again and again while the engine cannot be reached, until it
// answers or the call's context ends, also while the engine answers that it is stopping and did not take the call. It
// never sends the call again once any of it may have reached the engine.
type holdingTransport struct {
	base *http.Transport
	body []byte
}

func (t *holdingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		_ = req.Body.Close()
	}
	ctx := req.Context()
	wait := 50 * time.Millisecond
	for {
		var wrote atomic.Bool
		trace := &httptrace.ClientTrace{
			// The transport itself tries again on a fresh connection when nothing was written to a reused one.
			GetConn:      func(string) { wrote.Store(false) },
			WroteHeaders: func() { wrote.Store(true) },
		}
		out := req.Clone(httptrace.WithClientTrace(ctx, trace))
		out.Body, out.ContentLength = io.NopCloser(bytes.NewReader(t.body)), int64(len(t.body))
		out.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(t.body)), nil }
		resp, err := t.base.RoundTrip(out)
		switch {
		case err != nil && wrote.Load():
			return nil, fmt.Errorf("%w: %w", errMaybeDelivered, err)
		case err != nil:
		case resp.StatusCode == http.StatusServiceUnavailable && resp.Header.Get(factory.NotTakenHeader) != "":
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
			err = fmt.Errorf("the engine answered %s: it is stopping and did not take the call", resp.Status)
		case resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable:
			// Something in front of the engine answers for it, also when the engine carried the call out and died
			// before its answer.
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
			return nil, fmt.Errorf("%w: the engine answered %s", errMaybeDelivered, resp.Status)
		default:
			return resp, nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("hold the call until the engine answers: %w (last: %w)", ctx.Err(), err)
		case <-time.After(wait):
		}
		wait = min(2*wait, time.Second)
	}
}

// writeMaybeDelivered answers the call in body with a JSON-RPC error that says it may have been carried out.
func writeMaybeDelivered(w http.ResponseWriter, body []byte) {
	var call struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal(body, &call) != nil || len(call.ID) == 0 {
		call.ID = json.RawMessage("null")
	}
	answer, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      call.ID,
		"error": map[string]any{
			"code": -32000,
			"message": "The engine restarted or stopped answering during this call, so it may have been carried out. " +
				"Check whether it was before calling the tool again.",
		},
	})
	if err != nil {
		http.Error(w, "answer the call: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(answer)
}

// forward sends req to target, with req's query and with host as its Host ("" means target's), answering 502 when the
// engine cannot be reached or drops the call and 504 when req's context ended first.
func (r *Relay) forward(w http.ResponseWriter, req *http.Request, target *url.URL, host string) {
	proxy := r.proxy(target, host, r.transport)
	proxy.ErrorHandler = func(w http.ResponseWriter, req *http.Request, err error) {
		status := http.StatusBadGateway
		if errors.Is(req.Context().Err(), context.DeadlineExceeded) {
			status = http.StatusGatewayTimeout
		}
		r.logger().Warn("forward a call to the engine", "err", err)
		http.Error(w, "the engine did not answer: "+http.StatusText(status), status)
	}
	// The HTTP/1 server closes the request's body once the answer begins, while the proxy may still be copying it to
	// the engine, which drops the connection the answer comes on.
	if err := http.NewResponseController(w).EnableFullDuplex(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		r.logger().Warn("let a git request's body be read during its answer", "err", err)
	}
	proxy.ServeHTTP(w, req)
}

// proxy sends each request to target through transport, with the request's query and with host as its Host ("" means
// target's).
func (r *Relay) proxy(target *url.URL, host string, transport http.RoundTripper) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			out := *target
			out.RawQuery = pr.In.URL.RawQuery
			pr.Out.URL = &out
			pr.Out.Host = host
		},
		Transport:     transport,
		FlushInterval: -1,
		ErrorLog:      slog.NewLogLogger(r.logger().Handler(), slog.LevelWarn),
	}
}

func (r *Relay) logger() *slog.Logger {
	if r.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return r.Logger
}
