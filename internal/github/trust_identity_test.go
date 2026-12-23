package github_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/schematicx/schematicx/internal/github"
)

func TestTrust_ReadsAnIdentitysLoginButNeverLetsItStartWorkEvenWhenListed(t *testing.T) {
	tests := []struct {
		login           string
		trusted, starts bool
	}{
		{login: "alice", trusted: true, starts: true},
		{login: "factory-bot", trusted: true, starts: true},
		{login: "Reviewer-Bot", trusted: true},
		{login: "helper-bot", trusted: true},
		{login: "mallory"},
	}
	trust := github.NewTrust("factory-bot", []string{"alice", "reviewer-bot"}).
		WithIdentityLogins("reviewer-bot", "helper-bot")
	for _, tt := range tests {
		t.Run(tt.login, func(t *testing.T) {
			// Given the token's login factory-bot, listed alice and reviewer-bot, and identities reviewer-bot and
			// helper-bot

			// When asking about the case's login
			trusted, starts := trust.Trusted(tt.login), trust.MayStart(tt.login)

			// Then it is read and may start work as the case says
			if trusted != tt.trusted || starts != tt.starts {
				t.Errorf("Trusted = %t, MayStart = %t; want %t, %t", trusted, starts, tt.trusted, tt.starts)
			}
		})
	}
}

func TestTrust_IsOwnCommentForAMarkedCommentByAnIdentitysLogin(t *testing.T) {
	// Given the token's login factory-bot and the identity reviewer-bot
	trust := github.NewTrust("factory-bot", nil).WithIdentityLogins("reviewer-bot")

	// When asking about a marked and an unmarked comment by Reviewer-Bot
	marked, unmarked := trust.IsOwnComment("Reviewer-Bot", "Done.\n"+ownMarker), trust.IsOwnComment("Reviewer-Bot", "Done.")

	// Then only the marked one is the factory's own
	if !marked || unmarked {
		t.Errorf("IsOwnComment marked = %t, unmarked = %t; want true, false", marked, unmarked)
	}
}

func TestTrust_ResolvedKeepsTheLoginAnIdentitysClientReads(t *testing.T) {
	// Given a token trust with an identity whose client's token has the login reviewer-bot
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":{"viewer":{"login":"reviewer-bot"}}}`)
	}))
	defer server.Close()
	identity := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t2")}
	trust := github.NewTrust("factory-bot", nil).WithIdentities(identity)

	// When resolving it and asking about reviewer-bot
	resolved := trust.Resolved(t.Context())

	// Then reviewer-bot is read but may not start work
	if !resolved.Trusted("reviewer-bot") || resolved.MayStart("reviewer-bot") {
		t.Errorf("Trusted = %t, MayStart = %t; want true, false",
			resolved.Trusted("reviewer-bot"), resolved.MayStart("reviewer-bot"))
	}
}

// flakyViewer answers GraphQL's viewer 503 while down is set, and reviewer-bot after.
type flakyViewer struct{ down atomic.Bool }

func (v *flakyViewer) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	if v.down.Load() {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	_, _ = io.WriteString(w, `{"data":{"viewer":{"login":"reviewer-bot"}}}`)
}

func TestTrust_LetsNobodyStartWorkWhileAnIdentitysLoginIsUnknown(t *testing.T) {
	// Given listed alice and reviewer-bot, and an identity whose login GitHub answers 503 for
	viewer := &flakyViewer{}
	viewer.down.Store(true)
	server := httptest.NewServer(viewer)
	defer server.Close()
	identity := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t2")}
	trust := github.NewTrust("factory-bot", []string{"alice", "reviewer-bot"}).WithIdentities(identity)

	// When resolving it and asking whether alice and reviewer-bot may start work
	resolved := trust.Resolved(t.Context())

	// Then neither may, as reviewer-bot may be the identity, while both are still read
	if resolved.MayStart("alice") || resolved.MayStart("reviewer-bot") {
		t.Errorf("MayStart alice = %t, reviewer-bot = %t; want false, false",
			resolved.MayStart("alice"), resolved.MayStart("reviewer-bot"))
	}
	if !resolved.Trusted("alice") || !resolved.Trusted("reviewer-bot") {
		t.Errorf("Trusted alice = %t, reviewer-bot = %t; want true, true",
			resolved.Trusted("alice"), resolved.Trusted("reviewer-bot"))
	}
}

func TestTrust_LetsAPersonStartWorkOnceTheIdentitysLoginIsReadAfterAFailure(t *testing.T) {
	// Given listed alice and reviewer-bot, and an identity whose login GitHub answered 503 for once and now answers
	viewer := &flakyViewer{}
	viewer.down.Store(true)
	server := httptest.NewServer(viewer)
	defer server.Close()
	identity := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t2")}
	trust := github.NewTrust("factory-bot", []string{"alice", "reviewer-bot"}).WithIdentities(identity)
	_ = trust.Resolved(t.Context())
	viewer.down.Store(false)

	// When resolving it again
	resolved := trust.Resolved(t.Context())

	// Then alice may start work and reviewer-bot, now known as the identity, may not
	if !resolved.MayStart("alice") || resolved.MayStart("reviewer-bot") {
		t.Errorf("MayStart alice = %t, reviewer-bot = %t; want true, false",
			resolved.MayStart("alice"), resolved.MayStart("reviewer-bot"))
	}
}

func TestTrust_LetsNobodyStartWorkThroughAResolvedTrustWhileItsGateIsClosed(t *testing.T) {
	// Given listed alice and an identity reviewer-bot, behind a gate that is closed
	var open atomic.Bool
	trust := github.NewTrust("factory-bot", []string{"alice"}).WithIdentityLogins("reviewer-bot").WithGate(open.Load)

	// When resolving it and asking whether alice may start work, before and after the gate opens
	closed := trust.Resolved(t.Context()).MayStart("alice")
	open.Store(true)
	opened := trust.Resolved(t.Context()).MayStart("alice")

	// Then she may not while it is closed, and may once it is open
	if closed || !opened {
		t.Errorf("MayStart alice closed = %t, open = %t; want false, true", closed, opened)
	}
}
