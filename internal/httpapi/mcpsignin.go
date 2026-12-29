package httpapi

import (
	"html/template"
	"net/http"

	"github.com/schematicx/schematicx/internal/access"
)

var signInPage = template.Must(template.New("sign-in").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Schematicx</title></head>
<body><p>{{.}}</p></body></html>
`))

// mcpSignInCallback handles GET /mcp-sign-in/callback, where the browser comes back from signing in to an MCP server
// for `schematicx mcp connect`. It keeps code for the pending sign-in named by state when that has not run out and has
// no code yet, and answers 400 otherwise, keeping the code nowhere. Neither is logged: the code is half of the access.
func (a *api) mcpSignInCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	state, code := q.Get("state"), q.Get("code")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if state == "" || code == "" {
		writeSignInPage(w, http.StatusBadRequest,
			"The sign-in was not completed. Run schematicx mcp connect in the terminal again.")
		return
	}
	kept, err := a.store.ReceiveMCPSignInCode(r.Context(), access.Hash(state), code, a.now())
	switch {
	case err != nil:
		a.logger.Error("api request", "method", r.Method, "path", r.URL.Path, "err", err)
		writeSignInPage(w, http.StatusInternalServerError, "The sign-in could not be kept. Try again in the terminal.")
	case !kept:
		writeSignInPage(w, http.StatusBadRequest,
			"This sign-in is unknown, has run out or was already used. Run schematicx mcp connect in the terminal again.")
	default:
		writeSignInPage(w, http.StatusOK, "Signed in. Go back to the terminal to finish; you can close this page.")
	}
}

func writeSignInPage(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = signInPage.Execute(w, message)
}
