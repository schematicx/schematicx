// Package httpapi answers HTTP: the embedded client at / and the JSON API under /api/. It holds no business rules.
package httpapi

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/schematicx/schematicx/web"
)

type api struct {
	logger *slog.Logger
	now    func() time.Time
}

// New returns the router: the built client's files at / and the API under /api/, where every path answers 401 until
// sessions exist. now is the clock the API reads, so tests can move it.
func New(logger *slog.Logger, now func() time.Time) http.Handler {
	client, err := fs.Sub(web.FS, "dist")
	if err != nil {
		panic(fmt.Sprintf("the embedded client has no dist folder: %v", err))
	}
	a := &api{logger: logger, now: now}
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServerFS(client))
	mux.HandleFunc("GET /api/session", a.session)
	mux.HandleFunc("/api/", a.unauthorized)
	return mux
}

// session reports the caller's session; with no sessions yet, it always answers 401.
func (a *api) session(w http.ResponseWriter, r *http.Request) {
	a.unauthorized(w, r)
}

func (a *api) unauthorized(w http.ResponseWriter, r *http.Request) {
	a.writeError(w, r, http.StatusUnauthorized, "sign in first")
}

func (a *api) writeError(w http.ResponseWriter, r *http.Request, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(map[string]string{"error": message}); err != nil {
		a.logger.Debug("write error response", "path", r.URL.Path, "err", err)
	}
}
