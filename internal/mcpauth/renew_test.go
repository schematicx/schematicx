package mcpauth_test

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/mcpauth"
	"github.com/schematicx/schematicx/internal/mcpauth/mcpauthtest"
)

// signedIn signs in to server and stores the access as server notes' in a new home's store.
func signedIn(t *testing.T, server *mcpauthtest.Server) (mcpauth.Store, string, mcpauth.Access) {
	t.Helper()
	signIn := start(t, server, mcpauth.Access{})
	code, _ := approvedCode(t, server, signIn)
	access, err := signIn.Exchange(t.Context(), code)
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	home := t.TempDir()
	store := mcpauth.NewStore(home)
	if err := store.Save("notes", access); err != nil {
		t.Fatal(err)
	}
	return store, home, access
}

func TestRenew_SwapsTheRefreshTokenForNewAccessAndStoresItOwnerOnly(t *testing.T) {
	// Given stored access whose token the server refused
	server := mcpauthtest.New(t, mcpauthtest.Options{})
	store, home, old := signedIn(t, server)
	server.Expire()

	// When renewing it
	token, err := store.Source("notes", server.MCPURL).Renew(t.Context(), old.AccessToken)
	// Then one refresh gives a new token, stored with the new refresh token in a 0600 file
	if err != nil {
		t.Fatalf("renew: %v", err)
	}
	access, refresh := server.Issued()
	if server.Refreshes() != 1 || len(access) != 2 || token != access[1] {
		t.Fatalf("renew = %d refreshes, token issued second %v; want one refresh giving the new token",
			server.Refreshes(), token == access[len(access)-1])
	}
	stored, err := store.Load("notes")
	if err != nil {
		t.Fatal(err)
	}
	if stored.AccessToken != access[1] || stored.RefreshToken != refresh[1] {
		t.Errorf("stored access is not the renewed one with the new refresh token")
	}
	info, err := os.Stat(filepath.Join(home, "mcp-access", "notes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v, want 0600", info.Mode().Perm())
	}
}

func TestToken_RenewsAccessPastItsExpiry(t *testing.T) {
	// Given stored access past its expiry
	server := mcpauthtest.New(t, mcpauthtest.Options{})
	store, _, old := signedIn(t, server)
	old.Expiry = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := store.Save("notes", old); err != nil {
		t.Fatal(err)
	}

	// When reading its token
	token, err := store.Source("notes", server.MCPURL).Token(t.Context())

	// Then it is new access from one refresh
	access, _ := server.Issued()
	if err != nil || server.Refreshes() != 1 || token != access[len(access)-1] || token == old.AccessToken {
		t.Errorf("token = new %v, %v after %d refreshes; want new access from one refresh",
			token != old.AccessToken, err, server.Refreshes())
	}
}

func TestRenew_TwoAtOnceMakeOneRefreshRequest(t *testing.T) {
	// Given stored access whose token the server refused
	server := mcpauthtest.New(t, mcpauthtest.Options{})
	store, _, old := signedIn(t, server)
	server.Expire()

	// When two sources of it renew it at once
	tokens := make([]string, 2)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range tokens {
		wg.Go(func() { tokens[i], errs[i] = store.Source("notes", server.MCPURL).Renew(t.Context(), old.AccessToken) })
	}
	wg.Wait()

	// Then the token endpoint got one refresh request and both have its token
	access, _ := server.Issued()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("renew errors = %v, %v", errs[0], errs[1])
	}
	if server.Refreshes() != 1 || tokens[0] != access[1] || tokens[1] != access[1] {
		t.Errorf("%d refreshes, tokens the new one %v and %v; want one refresh for both", server.Refreshes(),
			tokens[0] == access[len(access)-1], tokens[1] == access[len(access)-1])
	}
}

func TestRenew_FailsWithoutATokenWhenTheRefreshTokenIsRefused(t *testing.T) {
	// Given stored access whose token and refresh token the server refuses
	server := mcpauthtest.New(t, mcpauthtest.Options{})
	store, _, old := signedIn(t, server)
	server.Expire()
	server.RefuseRefresh()

	// When renewing it
	_, err := store.Source("notes", server.MCPURL).Renew(t.Context(), old.AccessToken)

	// Then it fails naming the server, with neither token in the error, and the stored access is left
	if err == nil {
		t.Fatal("renew succeeded, want an error")
	}
	if !strings.Contains(err.Error(), "notes") || strings.Contains(err.Error(), old.AccessToken) ||
		strings.Contains(err.Error(), old.RefreshToken) {
		t.Errorf("error = %v, want one naming notes without a token", err)
	}
	if stored, err := store.Load("notes"); err != nil || stored.RefreshToken != old.RefreshToken {
		t.Errorf("stored access changed or unreadable: %v", err)
	}
}

func TestToken_GivesNoTokenAfterARefusedRenewalUntilASignIn(t *testing.T) {
	// Given stored access whose renewal the token endpoint refused
	server := mcpauthtest.New(t, mcpauthtest.Options{})
	store, _, old := signedIn(t, server)
	server.Expire()
	server.RefuseRefresh()
	source := store.Source("notes", server.MCPURL)
	if _, err := source.Renew(t.Context(), old.AccessToken); err == nil {
		t.Fatal("renew succeeded, want it refused")
	}

	// When reading its token
	token, err := source.Token(t.Context())

	// Then no token is given, and the error is one only a sign-in ends
	if token != "" || !errors.Is(err, mcpauth.ErrRenewalRefused) {
		t.Errorf("token given %v, err %v; want no token and ErrRenewalRefused", token != "", err)
	}
}

func TestRefuse_GivesNoTokenAfterTheServerRefusedTheRenewedAccessUntilASignIn(t *testing.T) {
	// Given stored access renewed after the server refused it
	server := mcpauthtest.New(t, mcpauthtest.Options{})
	store, _, old := signedIn(t, server)
	server.Expire()
	source := store.Source("notes", server.MCPURL)
	renewed, err := source.Renew(t.Context(), old.AccessToken)
	if err != nil {
		t.Fatalf("renew: %v", err)
	}

	// When the server refuses the renewed token too
	if err := source.Refuse(t.Context(), renewed); err != nil {
		t.Fatalf("refuse: %v", err)
	}

	// Then no token is given, and the error is one only a sign-in ends
	token, err := source.Token(t.Context())
	if token != "" || !errors.Is(err, mcpauth.ErrRenewalRefused) {
		t.Errorf("token given %v, err %v; want no token and ErrRenewalRefused", token != "", err)
	}
}

func TestRefuse_KeepsAccessStoredSinceTheRefusedToken(t *testing.T) {
	// Given stored access renewed after the token old was refused
	server := mcpauthtest.New(t, mcpauthtest.Options{})
	store, _, old := signedIn(t, server)
	server.Expire()
	source := store.Source("notes", server.MCPURL)
	renewed, err := source.Renew(t.Context(), old.AccessToken)
	if err != nil {
		t.Fatalf("renew: %v", err)
	}

	// When refusing the old token
	if err := source.Refuse(t.Context(), old.AccessToken); err != nil {
		t.Fatalf("refuse: %v", err)
	}

	// Then the renewed token is still given
	token, err := source.Token(t.Context())
	if err != nil || token != renewed {
		t.Errorf("token is the renewed one %v, err %v; want the renewed token", token == renewed, err)
	}
}

func TestToken_NeedsASignInOnlyWhenTheTokenEndpointRefusesTheGrantOrTheClient(t *testing.T) {
	cases := []struct {
		name        string
		status      int
		body        string
		wantRefused bool
	}{
		{"invalid_request may pass", http.StatusBadRequest, `{"error":"invalid_request"}`, false},
		{"invalid_grant", http.StatusBadRequest, `{"error":"invalid_grant"}`, true},
		{"invalid_client", http.StatusUnauthorized, `{"error":"invalid_client"}`, true},
		{"unauthorized_client", http.StatusBadRequest, `{"error":"unauthorized_client"}`, true},
		{"401 without a code", http.StatusUnauthorized, "", true},
		{"401 with a code of another form may pass", http.StatusUnauthorized, `{"error":"temporarily-unavailable"}`, false},
		{"400 without a code may pass", http.StatusBadRequest, "", false},
		{"server error may pass", http.StatusInternalServerError, `{"error":"invalid_grant"}`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Given stored access past its expiry, whose refresh the token endpoint answers with the case's refusal
			server := mcpauthtest.New(t, mcpauthtest.Options{})
			store, _, old := signedIn(t, server)
			old.Expiry = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
			if err := store.Save("notes", old); err != nil {
				t.Fatal(err)
			}
			server.RefuseRefreshWith(c.status, c.body)
			source := store.Source("notes", server.MCPURL)

			// When reading its token twice
			token, err := source.Token(t.Context())
			_, _ = source.Token(t.Context())

			// Then it fails, with ErrRenewalRefused and the access marked refused only for a refused grant or client,
			// and otherwise the second read tries the refresh again
			stored, loadErr := store.Load("notes")
			if loadErr != nil {
				t.Fatal(loadErr)
			}
			wantRefreshes := 2
			if c.wantRefused {
				wantRefreshes = 1
			}
			if token != "" || err == nil || errors.Is(err, mcpauth.ErrRenewalRefused) != c.wantRefused ||
				stored.Refused != c.wantRefused || server.Refreshes() != wantRefreshes {
				t.Errorf("token given %v, err %v, stored refused %v, %d refreshes; want refused %v and %d refreshes",
					token != "", err, stored.Refused, server.Refreshes(), c.wantRefused, wantRefreshes)
			}
		})
	}
}
