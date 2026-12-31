package gateway

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptrace"
	"net/http/httputil"
	"net/url"
	pathpkg "path"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gatewayjobs"
)

// engineAPIPrefix is where the engine's own calls to the gateway are served, which come only as jobs Pull takes.
const engineAPIPrefix = "/gateway/v1/"

// PassThrough passes each request under one of prefixes on to engine through transport, with its path, query, body
// and headers, the caller's Authorization among them, unchanged apart from hop-by-hop headers, so runners and their
// agents reach the engine only through the gateway. Answers stream back as they come, however long or slow. Any other
// path answers 404 without reaching the engine, and so does a path under the gateway's API or the engine's board of
// gateway jobs, whatever prefixes holds. A request of which nothing was written to the engine answers 503 with
// factory.NotTakenHeader, so it is safe to send again; any other failure answers 502 without it. It logs only a
// failed call's method, the prefix its path is under, its status and its error, never a path, header or body.
func PassThrough(engine *url.URL, prefixes []string, transport http.RoundTripper, logger *slog.Logger) http.Handler {
	proxy := &httputil.ReverseProxy{
		Rewrite:   func(r *httputil.ProxyRequest) { r.SetURL(engine) },
		Transport: unsentTransport{base: transport},
		// Each answer goes to the caller as it comes, as held takes and the event streams of MCP calls need.
		FlushInterval: -1,
		ErrorLog:      slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			status := http.StatusBadGateway
			if errors.Is(err, errNotSent) {
				status = http.StatusServiceUnavailable
			}
			logger.Warn("pass a request on to the engine", "method", r.Method, "route", route(prefixes, r.URL.Path),
				"status", status, "err", err)
			if status == http.StatusServiceUnavailable {
				w.Header().Set(factory.NotTakenHeader, "unreachable")
				http.Error(w, "the engine cannot be reached; nothing of the call reached it", status)
				return
			}
			http.Error(w, "the engine's answer was lost", status)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		passed := slices.ContainsFunc(prefixes, func(prefix string) bool { return strings.HasPrefix(path, prefix) })
		// A dot segment would let a path under a prefix name one outside it once the engine's mux cleans it.
		clean := pathpkg.Clean(path) == strings.TrimSuffix(path, "/") || pathpkg.Clean(path) == path
		kept := strings.HasPrefix(path, engineAPIPrefix) || strings.HasPrefix(path, gatewayjobs.ProtocolPath)
		if !passed || !clean || kept {
			logger.Warn("gateway refused a request", "method", r.Method, "route", route(prefixes, path),
				"status", http.StatusNotFound)
			http.NotFound(w, r)
			return
		}
		// The HTTP/1 server closes the request body once the answer begins, which makes the proxy's transport drop the
		// engine's connection mid-answer while it is still copying the body. HTTP/2 is full duplex already.
		if err := http.NewResponseController(w).EnableFullDuplex(); err != nil && !errors.Is(err, http.ErrNotSupported) {
			logger.Warn("enable full duplex", "method", r.Method, "route", route(prefixes, path), "err", err)
		}
		proxy.ServeHTTP(w, r)
	})
}

// route is the prefix of prefixes path is under, or "other": a path past it may hold a key, such as an MCP token.
func route(prefixes []string, path string) string {
	for _, prefix := range prefixes {
		if strings.HasPrefix(path, prefix) {
			return prefix
		}
	}
	return "other"
}

// errNotSent marks a request that failed before any of it was written to the engine.
var errNotSent = errors.New("nothing of the request was sent")

// unsentTransport marks a failed round trip with errNotSent when not even the request's headers were written.
type unsentTransport struct {
	base http.RoundTripper
}

func (t unsentTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var wrote atomic.Bool
	trace := &httptrace.ClientTrace{
		// The transport itself tries again on a fresh connection when nothing was written to a reused one.
		GetConn:      func(string) { wrote.Store(false) },
		WroteHeaders: func() { wrote.Store(true) },
	}
	resp, err := t.base.RoundTrip(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	if err != nil && !wrote.Load() {
		return nil, fmt.Errorf("%w: %w", errNotSent, err)
	}
	return resp, err
}
