// Package httpapi answers HTTP: the embedded client at / and the JSON API under /api/. It holds no business rules.
package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/access"
	"github.com/schematicx/schematicx/internal/store"
	"github.com/schematicx/schematicx/internal/workitem"
	"github.com/schematicx/schematicx/web"
)

// SessionCookie is the name of the cookie that carries the session id.
const SessionCookie = "schematicx_session"

const maxSignInBody = 4 << 10

type api struct {
	logger    *slog.Logger
	store     *store.Store
	guard     *access.Guard
	throttle  *access.Throttle
	idleDays  int
	now       func() time.Time
	workItems WorkItems
}

// WorkItems is what GET /api/work-items answers besides the stored work items.
type WorkItems struct {
	// Repos are the GitHub repositories worked on, as owner/repo.
	Repos []string
	// TriggerLabel is the label that admits an issue into a factory.
	TriggerLabel string
	// Letter gives the letter of the factory with the key factory, for references like G-12.
	Letter func(factory string) string
	// GitHub tells whether GitHub can be read.
	GitHub func() GitHubStatus
}

// GitHubStatus is whether GitHub can be read, and when not, why.
type GitHubStatus struct {
	OK    bool         `json:"ok"`
	Error *GitHubError `json:"error,omitempty"`
}

// GitHubError is the tool that is not signed in to GitHub, or cannot reach it, and what fixes it.
type GitHubError struct {
	Tool string `json:"tool"`
	Fix  string `json:"fix"`
}

// GitHubStatusOf is the status for the last poll's problem: ok when problem is nil.
func GitHubStatusOf(problem *workitem.GitHubProblem) GitHubStatus {
	if problem == nil {
		return GitHubStatus{OK: true}
	}
	return GitHubStatus{Error: &GitHubError{Tool: problem.Tool, Fix: problem.Fix}}
}

// New returns the router: the built client's files at / and the API under /api/, where every path but POST
// /api/session needs a session. Sessions last idleDays days unused; now is the clock, so tests can move it. Every
// request must name listen (host:port), or localhost with its port, as its Host, and a non-GET request with an
// Origin must come from http:// plus one of those; anything else answers 403 before any route runs.
func New(logger *slog.Logger, s *store.Store, listen string, idleDays int, now func() time.Time,
	workItems WorkItems,
) http.Handler {
	client, err := fs.Sub(web.FS, "dist")
	if err != nil {
		panic(fmt.Sprintf("the embedded client has no dist folder: %v", err))
	}
	a := &api{
		logger:    logger,
		store:     s,
		guard:     access.NewGuard(s, idleDays, now),
		throttle:  access.NewThrottle(now),
		idleDays:  idleDays,
		now:       now,
		workItems: workItems,
	}
	guarded := http.NewServeMux()
	guarded.HandleFunc("GET /api/session", a.session)
	guarded.HandleFunc("GET /api/work-items", a.listWorkItems)
	guarded.HandleFunc("/api/", a.notFound)

	mux := http.NewServeMux()
	mux.Handle("/", http.FileServerFS(client))
	mux.HandleFunc("POST /api/session", a.signIn)
	mux.Handle("/api/", a.requireSession(guarded))
	return a.requireLocalHost(listen, mux)
}

// requireLocalHost guards against DNS rebinding (a foreign Host) and cross-site writes (a foreign Origin).
func (a *api) requireLocalHost(listen string, next http.Handler) http.Handler {
	allowed := []string{listen}
	if _, port, err := net.SplitHostPort(listen); err == nil {
		allowed = append(allowed, net.JoinHostPort("localhost", port))
	}
	isAllowed := func(host string) bool {
		for _, h := range allowed {
			if strings.EqualFold(host, h) {
				return true
			}
		}
		return false
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isAllowed(r.Host) {
			a.writeError(w, r, http.StatusForbidden, "forbidden host")
			return
		}
		if r.Method != http.MethodGet {
			if origin, ok := r.Header["Origin"]; ok {
				host, isHTTP := strings.CutPrefix(origin[0], "http://")
				if !isHTTP || !isAllowed(host) {
					a.writeError(w, r, http.StatusForbidden, "forbidden origin")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// signIn handles POST /api/session with the body {"token": "…"}. On a match with the access token it sets the session
// cookie and answers 204; a wrong token or a malformed body answers 401. After 5 wrong tokens from one address within 15
// minutes, that address gets 429 with {"retryAfterMinutes": n} until the window passes, even for the right token.
func (a *api) signIn(w http.ResponseWriter, r *http.Request) {
	addr := remoteIP(r)
	if minutes, locked := a.throttle.Locked(addr); locked {
		a.writeJSON(w, r, http.StatusTooManyRequests, map[string]int{"retryAfterMinutes": minutes})
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSignInBody)).Decode(&body); err != nil {
		a.writeError(w, r, http.StatusUnauthorized, "wrong access token")
		return
	}
	id, err := a.guard.SignIn(r.Context(), body.Token)
	if errors.Is(err, access.ErrWrongToken) {
		a.throttle.RecordFailure(addr)
		a.writeError(w, r, http.StatusUnauthorized, "wrong access token")
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	a.setSessionCookie(w, id)
	w.WriteHeader(http.StatusNoContent)
}

// session handles GET /api/session: 204 when the caller has a live session, which requireSession has checked.
func (a *api) session(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

type workItemWire struct {
	ID             string `json:"id"`
	Issue          int    `json:"issue"`
	Title          string `json:"title"`
	Repo           string `json:"repo"`
	Station        string `json:"station"`
	Status         string `json:"status"`
	StartedAt      string `json:"startedAt"`
	ElapsedSeconds int64  `json:"elapsedSeconds"`
}

type workItemsResponse struct {
	Items        []workItemWire `json:"items"`
	Repos        []string       `json:"repos"`
	TriggerLabel string         `json:"triggerLabel"`
	GitHub       GitHubStatus   `json:"github"`
}

// listWorkItems handles GET /api/work-items: every work item newest first, with the repositories, the trigger label
// and whether GitHub can be read. Every work item is running at its current station, started when it was admitted.
func (a *api) listWorkItems(w http.ResponseWriter, r *http.Request) {
	stored, err := a.store.ListWorkItems(r.Context())
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	now := a.now()
	items := make([]workItemWire, 0, len(stored))
	for _, item := range stored {
		items = append(items, workItemWire{
			ID:             workitem.Ref(a.workItems.Letter(item.Factory), item.Number),
			Issue:          item.Issue,
			Title:          item.Title,
			Repo:           item.Repo,
			Station:        item.Station,
			Status:         "running",
			StartedAt:      item.CreatedAt.UTC().Format(time.RFC3339),
			ElapsedSeconds: int64(now.Sub(item.CreatedAt) / time.Second),
		})
	}
	repos := a.workItems.Repos
	if repos == nil {
		repos = []string{}
	}
	a.writeJSON(w, r, http.StatusOK, workItemsResponse{
		Items:        items,
		Repos:        repos,
		TriggerLabel: a.workItems.TriggerLabel,
		GitHub:       a.workItems.GitHub(),
	})
}

func (a *api) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(SessionCookie)
		if err != nil {
			a.writeError(w, r, http.StatusUnauthorized, "sign in first")
			return
		}
		ok, err := a.guard.Check(r.Context(), cookie.Value)
		if err != nil {
			a.internalError(w, r, err)
			return
		}
		if !ok {
			a.writeError(w, r, http.StatusUnauthorized, "sign in first")
			return
		}
		// Renewing the cookie's lifetime with the session keeps the browser from dropping a session still in use.
		a.setSessionCookie(w, cookie.Value)
		next.ServeHTTP(w, r)
	})
}

func (a *api) setSessionCookie(w http.ResponseWriter, id string) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookie,
		Value:    id,
		Path:     "/",
		MaxAge:   a.idleDays * 24 * 60 * 60,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

func (a *api) notFound(w http.ResponseWriter, r *http.Request) {
	a.writeError(w, r, http.StatusNotFound, "no such API path")
}

func (a *api) internalError(w http.ResponseWriter, r *http.Request, err error) {
	a.logger.Error("api request", "method", r.Method, "path", r.URL.Path, "err", err)
	a.writeError(w, r, http.StatusInternalServerError, "internal error")
}

func (a *api) writeError(w http.ResponseWriter, r *http.Request, status int, message string) {
	a.writeJSON(w, r, status, map[string]string{"error": message})
}

func (a *api) writeJSON(w http.ResponseWriter, r *http.Request, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		a.logger.Debug("write response", "path", r.URL.Path, "err", err)
	}
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
