package gateway

import (
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	pathpkg "path"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gatewayjobs"
)

// engineAPIPrefix is where the engine's own calls to the gateway are served, which come only as jobs Pull takes.
const engineAPIPrefix = "/gateway/v1/"

// PassThrough passes each request under one of prefixes on to engine through transport, with its path, query, body
// and headers, the caller's Authorization among them, unchanged, so runners and their agents reach the engine only
// through the gateway. Any other path answers 404 without reaching the engine, and so does a path under the gateway's
// API or the engine's board of gateway jobs, whatever prefixes holds. A request the engine could not even be dialled
// for answers 503 with factory.NotTakenHeader, as nothing of it reached the engine; any other failure answers 502.
func PassThrough(engine *url.URL, prefixes []string, transport http.RoundTripper, logger *slog.Logger) http.Handler {
	proxy := &httputil.ReverseProxy{
		Rewrite:   func(r *httputil.ProxyRequest) { r.SetURL(engine) },
		Transport: transport,
		// Each answer goes to the caller as it comes, as the event streams of the agents' MCP calls need.
		FlushInterval: -1,
		ErrorLog:      slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			logger.Warn("pass a request on to the engine", "method", r.Method, "path", r.URL.Path, "err", err)
			var op *net.OpError
			if errors.As(err, &op) && op.Op == "dial" {
				w.Header().Set(factory.NotTakenHeader, "unreachable")
				http.Error(w, "the engine cannot be reached; nothing of the call reached it", http.StatusServiceUnavailable)
				return
			}
			http.Error(w, "the engine's answer was lost", http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		passed := slices.ContainsFunc(prefixes, func(prefix string) bool { return strings.HasPrefix(path, prefix) })
		// A dot segment would let a path under a prefix name one outside it once the engine's mux cleans it.
		clean := pathpkg.Clean(path) == strings.TrimSuffix(path, "/") || pathpkg.Clean(path) == path
		kept := strings.HasPrefix(path, engineAPIPrefix) || strings.HasPrefix(path, gatewayjobs.ProtocolPath)
		if !passed || !clean || kept {
			logger.Warn("gateway refused a request", "method", r.Method, "path", path, "reason", "not passed on")
			http.NotFound(w, r)
			return
		}
		proxy.ServeHTTP(w, r)
	})
}
