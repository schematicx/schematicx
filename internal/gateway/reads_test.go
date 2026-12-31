package gateway_test

import (
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/gateway"
)

// readKeyFetch lists the refs of name at server with authorization, as a runner's fetch with a read key starts.
func readKeyFetch(t *testing.T, server, name, authorization string) (string, error) {
	t.Helper()
	return gitTry(t, t.TempDir(), "-c", "http.extraHeader=Authorization: "+authorization,
		"ls-remote", server+"/"+name+".git")
}

func TestHandler_LetsAReadKeyFetchItsRepo(t *testing.T) {
	t.Parallel()

	// Given a read grant of repo for an hour
	g, _ := countedGateway(t, &fakeClock{now: time.Now()})
	_, authorization, err := g.GrantRead(t.Context(), repo, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	server := newServer(t, g)

	// When its key fetches repo
	out, err := readKeyFetch(t, server, repo, authorization)

	// Then the fetch is served
	if err != nil || !strings.Contains(out, "refs/heads/main") {
		t.Errorf("ls-remote = %v\n%s, want main listed", err, out)
	}
}

func TestHandler_RefusesAReadKeyAFetchOfAnotherRepo(t *testing.T) {
	t.Parallel()

	// Given a read grant of repo, on a gateway that also serves otherRepo
	g, _ := countedGateway(t, &fakeClock{now: time.Now()})
	_, authorization, err := g.GrantRead(t.Context(), repo, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	server := newServer(t, g)

	// When its key fetches otherRepo
	out, err := readKeyFetch(t, server, otherRepo, authorization)

	// Then it is answered 403
	if err == nil || !strings.Contains(out, "403") {
		t.Errorf("ls-remote = %v\n%s, want it answered 403", err, out)
	}
}

func TestHandler_RefusesAPushWithAReadKey(t *testing.T) {
	t.Parallel()

	// Given a read grant of repo, whose key fetched repo, and a clone with a new commit
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.CopiesConfig{})
	_, authorization, err := g.GrantRead(t.Context(), repo, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := gitTry(t, t.TempDir(), "-c", "http.extraHeader=Authorization: "+authorization,
		"ls-remote", url); err != nil {
		t.Fatalf("fetch with the read key: %v\n%s", err, out)
	}
	head := commit(t, work, "work")
	before := refsOf(t, copyOf(copies))

	// When the commit is pushed with the read key
	out, err := gitTry(t, work, "-c", "http.extraHeader=Authorization: "+authorization,
		"push", url, head+":refs/runs/1/work")

	// Then it is answered 403 and the copy's refs are as they were
	if err == nil || !strings.Contains(out, "403") {
		t.Errorf("push = %v\n%s, want it answered 403", err, out)
	}
	if after := refsOf(t, copyOf(copies)); after != before {
		t.Errorf("the copy's refs changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func TestHandler_RefusesAReadKeyWhoseGrantIsOver(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		over func(t *testing.T, g *gateway.Copies, id string, clock *fakeClock)
	}{
		{name: "ended", over: func(t *testing.T, g *gateway.Copies, id string, _ *fakeClock) {
			if err := g.EndRead(t.Context(), id); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "past its time limit", over: func(_ *testing.T, _ *gateway.Copies, _ string, clock *fakeClock) {
			clock.advance(2 * time.Hour)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given a read grant of repo for an hour, whose key fetched repo, and which is then over
			clock := &fakeClock{now: start}
			g, _ := countedGateway(t, clock)
			id, authorization, err := g.GrantRead(t.Context(), repo, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			if rec := fetchStart(t, g, authorization); rec.Code != 200 {
				t.Fatalf("fetch while granted = %d %q, want 200", rec.Code, rec.Body.String())
			}
			tt.over(t, g, id, clock)

			// When its key fetches repo again
			rec := fetchStart(t, g, authorization)

			// Then it is answered 403
			if rec.Code != 403 {
				t.Errorf("answer = %d %q, want 403", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestHandler_RefusesAReadKeyThatIsWrong(t *testing.T) {
	t.Parallel()

	// Given a read grant of repo
	g, _ := countedGateway(t, &fakeClock{now: time.Now()})
	id, _, err := g.GrantRead(t.Context(), repo, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	// When a fetch of repo names the grant's id with another key
	rec := fetchStart(t, g, basic("read-"+id, strings.Repeat("0", 64)))

	// Then it is answered 403
	if rec.Code != 403 {
		t.Errorf("answer = %d %q, want 403", rec.Code, rec.Body.String())
	}
}

func TestServer_GrantsAndEndsAReadForItsClient(t *testing.T) {
	t.Parallel()

	// Given a gateway server keeping copies of repo, and its client
	gh, _ := newGitHub(t)
	server, err := gateway.New(gateway.Tokens{GitHubURL: "http://127.0.0.1:1", Main: staticTokenSource("t")},
		gateway.Settings{}, gateway.CopiesConfig{Dir: t.TempDir(), URL: func(name string) string {
			if name != repo {
				return ""
			}
			return gh.path(name)
		}}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	served := httptest.NewServer(server)
	t.Cleanup(served.Close)
	client := engineClient(t, server)
	base := served.URL + strings.TrimSuffix(gateway.GitPrefix, "/")

	// When the client grants a read of repo, its key fetches, the client ends the read, and its key fetches again
	id, authorization, err := client.GrantRead(t.Context(), repo, time.Hour)
	if err != nil {
		t.Fatalf("GrantRead() = %v", err)
	}
	_, granted := readKeyFetch(t, base, repo, authorization)
	if err := client.EndRead(t.Context(), id); err != nil {
		t.Fatalf("EndRead() = %v", err)
	}
	_, ended := readKeyFetch(t, base, repo, authorization)

	// Then the first fetch is served and the second refused
	if granted != nil {
		t.Errorf("fetch while granted = %v, want it served", granted)
	}
	if ended == nil {
		t.Error("fetch after the end succeeded, want it refused")
	}
}

func TestServer_RefusesToGrantAReadWithoutAPositiveLifetime(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		lifetime time.Duration
	}{
		{name: "zero, as when omitted", lifetime: 0},
		{name: "negative", lifetime: -time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given a gateway server keeping copies of repo
			gh, _ := newGitHub(t)
			server, err := gateway.New(gateway.Tokens{GitHubURL: "http://127.0.0.1:1", Main: staticTokenSource("t")},
				gateway.Settings{}, gateway.CopiesConfig{Dir: t.TempDir(), URL: gh.path}, slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}

			// When its client asks for a read of repo with that lifetime
			_, authorization, err := engineClient(t, server).GrantRead(t.Context(), repo, tt.lifetime)

			// Then it is refused for its lifetime, with no key
			if err == nil || !strings.Contains(err.Error(), "lifetime") || authorization != "" {
				t.Errorf("GrantRead() = %q, %v, want no key and an error naming the lifetime", authorization, err)
			}
		})
	}
}

func TestServer_GrantsAReadForItsLifetimeWhenItsClockIsAheadOfItsClients(t *testing.T) {
	t.Parallel()

	// Given a gateway server whose clock is a day ahead of its client's
	gh, _ := newGitHub(t)
	ahead := &fakeClock{now: time.Now().Add(24 * time.Hour)}
	server, err := gateway.New(gateway.Tokens{GitHubURL: "http://127.0.0.1:1", Main: staticTokenSource("t")},
		gateway.Settings{}, gateway.CopiesConfig{Dir: t.TempDir(), URL: gh.path, Now: ahead.Now},
		slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	served := httptest.NewServer(server)
	t.Cleanup(served.Close)

	// When the client grants a read of repo for an hour, and its key fetches 59 minutes later
	_, authorization, err := engineClient(t, server).GrantRead(t.Context(), repo, time.Hour)
	if err != nil {
		t.Fatalf("GrantRead() = %v", err)
	}
	ahead.advance(59 * time.Minute)
	out, err := readKeyFetch(t, served.URL+strings.TrimSuffix(gateway.GitPrefix, "/"), repo, authorization)
	// Then the fetch is served
	if err != nil {
		t.Errorf("ls-remote = %v\n%s, want it served", err, out)
	}
}

func TestCopies_EndsAReadItHoldsNoGrantOfWithoutAnError(t *testing.T) {
	t.Parallel()

	// Given a gateway with no read grant
	g := newGateway(t, noCopies(t))

	// When a read it never granted is ended
	ended := g.EndRead(t.Context(), "unknown")

	// Then there is no error
	if ended != nil {
		t.Errorf("EndRead() = %v, want nil", ended)
	}
}
