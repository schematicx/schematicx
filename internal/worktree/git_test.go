package worktree

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// authorizations is a server that answers 404 to every request and keeps the Authorization header of each.
type authorizations struct {
	mu   sync.Mutex
	seen []string
}

func (a *authorizations) serve(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		a.seen = append(a.seen, r.Header.Get("Authorization"))
		a.mu.Unlock()
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func (a *authorizations) got() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.seen...)
}

func TestGitWithKey_SendsTheKeyToTheGivenURLAndToNoOtherServer(t *testing.T) {
	t.Parallel()

	// Given a gateway and another HTTP server
	var gateway, other authorizations
	gatewayURL := gateway.serve(t) + "/git/acme/widgets.git"
	otherURL := other.serve(t) + "/acme/widgets.git"

	// When git reads the refs of each with the key given for the gateway
	for _, url := range []string{gatewayURL, otherURL} {
		_, _ = GitWithKey(t.Context(), t.TempDir(), gatewayURL, "Basic run-key", "ls-remote", url)
	}

	// Then the gateway got the key and the other server never did
	if seen := gateway.got(); len(seen) == 0 || seen[0] != "Basic run-key" {
		t.Errorf("the gateway's Authorization headers = %q, want the key", seen)
	}
	seen := other.got()
	if len(seen) == 0 {
		t.Fatal("the other server got no request")
	}
	for _, header := range seen {
		if header != "" {
			t.Errorf("the other server got the Authorization header %q, want none", header)
		}
	}
}
