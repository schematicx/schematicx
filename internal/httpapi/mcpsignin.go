package httpapi

import (
	"html/template"
	"net/http"
	"regexp"

	"github.com/schematicx/schematicx/internal/access"
)

var signInPage = template.Must(template.New("sign-in").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Schematicx</title></head>
<body><p>{{.}}</p></body></html>
`))

// mcpSignInCallback handles GET /mcp-sign-in/callback, where the browser comes back from signing in to an MCP server
// for `schematicx mcp connect`. It keeps code, or the OAuth error of a sign-in refused, for the pending sign-in named
// by state when that has not run out and has no answer yet, and answers 400 otherwise, keeping the code nowhere. Neither
// is logged: the code is half of the access.
func (a *api) mcpSignInCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	state, code, refusal := q.Get("state"), q.Get("code"), q.Get("error")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if state == "" || (code == "" && refusal == "") {
		writeSignInPage(w, http.StatusBadRequest,
			"The sign-in was not completed. Run schematicx mcp connect in the terminal again.")
		return
	}
	var kept bool
	var err error
	if code != "" {
		kept, err = a.store.ReceiveMCPSignInCode(r.Context(), access.Hash(state), code, a.now())
	} else {
		if !oauthErrorCode.MatchString(refusal) {
			refusal = "refused"
		}
		kept, err = a.store.ReceiveMCPSignInRefusal(r.Context(), access.Hash(state), refusal, a.now())
	}
	switch {
	case err != nil:
		a.logger.Error("api request", "method", r.Method, "path", r.URL.Path, "err", err)
		writeSignInPage(w, http.StatusInternalServerError, "The sign-in could not be kept. Try again in the terminal.")
	case !kept:
		writeSignInPage(w, http.StatusBadRequest,
			"This sign-in is unknown, has run out or was already used. Run schematicx mcp connect in the terminal again.")
	case code == "":
		writeSignInPage(w, http.StatusOK, "The sign-in was not given. Go back to the terminal; you can close this page.")
	default:
		writeSignInPage(w, http.StatusOK, "Signed in. Go back to the terminal to finish; you can close this page.")
	}
}

// oauthErrorCode is the form of an OAuth error code; anything else the browser brings is not kept, as anyone may send it.
var oauthErrorCode = regexp.MustCompile(`^[a-z_]{1,64}$`)

func writeSignInPage(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = signInPage.Execute(w, message)
}
