package runner

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"
)

// relayGitPrefix is where git reaches the repos at the relay, and at the engine it forwards to.
const relayGitPrefix = "/git/"

const relayMCPPrefix = "/mcp/"

// Relay is the runner's address on this machine for its agents, so that none of them learns the engine's address: each
// turn's MCP calls go to a path of the relay's own, forwarded to the turn's MCP URL's path at Engine (or to the URL
// itself without Engine), and git's requests under /git/ are forwarded to Engine. It passes on each caller's own Authorization and adds none. A call the engine refuses or drops
// answers 502 at once, and an MCP call is cut at its turn's time limit and when its turn ends.
type Relay struct {
	// Engine is the engine's address, such as http://engine:8080, that git's requests and MCP calls are forwarded to;
	// "" answers git 404 and sends MCP calls to the turn's MCP URL as it is.
	Engine string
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
	transport := &http.Transport{
		DialContext:  (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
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

func (r *Relay) serveMCP(w http.ResponseWriter, req *http.Request) {
	id, rest, _ := strings.Cut(strings.TrimPrefix(req.URL.Path, relayMCPPrefix), "/")
	r.mu.Lock()
	turn, ok := r.turns[id]
	r.mu.Unlock()
	if !ok {
		http.NotFound(w, req)
		return
	}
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
	r.forward(w, req.WithContext(ctx), &target, "")
}

// forward sends req to target, with req's query and with host as its Host ("" means target's), answering 502 when the engine cannot be reached or drops the call and
// 504 when req's context ended first.
func (r *Relay) forward(w http.ResponseWriter, req *http.Request, target *url.URL, host string) {
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			out := *target
			out.RawQuery = pr.In.URL.RawQuery
			pr.Out.URL = &out
			pr.Out.Host = host
		},
		Transport:     r.transport,
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, req *http.Request, err error) {
			status := http.StatusBadGateway
			if errors.Is(req.Context().Err(), context.DeadlineExceeded) {
				status = http.StatusGatewayTimeout
			}
			r.logger().Warn("forward a call to the engine", "err", err)
			http.Error(w, "the engine did not answer: "+http.StatusText(status), status)
		},
		ErrorLog: slog.NewLogLogger(r.logger().Handler(), slog.LevelWarn),
	}
	proxy.ServeHTTP(w, req)
}

func (r *Relay) logger() *slog.Logger {
	if r.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return r.Logger
}
