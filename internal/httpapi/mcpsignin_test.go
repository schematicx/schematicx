package httpapi_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/access"
)

const signInState = "a-random-sign-in-state-of-enough-length"

// pendingSignIn serves the router with a sign-in to server notes pending under signInState for ten minutes.
func pendingSignIn(t *testing.T) fixture {
	t.Helper()
	f := newServer(t)
	if err := f.store.AddMCPSignIn(t.Context(), access.Hash(signInState), "notes", start.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	return f
}

func callback(t *testing.T, f fixture, state, code string) int {
	t.Helper()
	status, _ := get(t, f, "/mcp-sign-in/callback?"+url.Values{"state": {state}, "code": {code}}.Encode())
	return status
}

// takenCode is the code stored for signInState, "" when none is.
func takenCode(t *testing.T, f fixture) string {
	t.Helper()
	answer, _, err := f.store.TakeMCPSignInAnswer(t.Context(), access.Hash(signInState))
	if err != nil {
		t.Fatal(err)
	}
	return answer.Code
}

func TestMCPSignInCallback_KeepsTheCodeOfAPendingSignInAndSaysToGoBackToTheTerminal(t *testing.T) {
	// Given a pending sign-in
	f := pendingSignIn(t)

	// When the browser comes back with its state and a code
	status, body := get(t, f, "/mcp-sign-in/callback?state="+signInState+"&code=the-code")

	// Then it answers 200 pointing to the terminal, and the code is stored for the sign-in
	if status != http.StatusOK || !strings.Contains(body, "terminal") {
		t.Errorf("callback = %d %q, want 200 pointing to the terminal", status, body)
	}
	if code := takenCode(t, f); code != "the-code" {
		t.Errorf("stored code = %q, want the-code", code)
	}
}

func TestMCPSignInCallback_RefusesAnUnknownState(t *testing.T) {
	// Given a pending sign-in
	f := pendingSignIn(t)

	// When the browser comes back with another state
	status := callback(t, f, "another-state", "the-code")

	// Then it answers 400 and no code is stored
	if status != http.StatusBadRequest {
		t.Errorf("callback = %d, want 400", status)
	}
	if code := takenCode(t, f); code != "" {
		t.Errorf("stored code = %q, want none", code)
	}
}

func TestMCPSignInCallback_RefusesAStatePastItsExpiry(t *testing.T) {
	// Given a pending sign-in, and eleven minutes passing
	f := pendingSignIn(t)
	f.clock.advance(11 * time.Minute)

	// When the browser comes back with its state
	status := callback(t, f, signInState, "the-code")

	// Then it answers 400 and no code is stored
	if status != http.StatusBadRequest {
		t.Errorf("callback = %d, want 400", status)
	}
	if code := takenCode(t, f); code != "" {
		t.Errorf("stored code = %q, want none", code)
	}
}

func TestMCPSignInCallback_RefusesAStateUsedBefore(t *testing.T) {
	// Given a pending sign-in the browser came back to once
	f := pendingSignIn(t)
	if status := callback(t, f, signInState, "first-code"); status != http.StatusOK {
		t.Fatalf("first callback = %d, want 200", status)
	}

	// When it comes back with the state again
	status := callback(t, f, signInState, "second-code")

	// Then it answers 400 and the first code is the one kept
	if status != http.StatusBadRequest {
		t.Errorf("second callback = %d, want 400", status)
	}
	if code := takenCode(t, f); code != "first-code" {
		t.Errorf("stored code = %q, want first-code", code)
	}
}

func TestMCPSignInCallback_KeepsARefusalOfThePendingSignIn(t *testing.T) {
	// Given a pending sign-in
	f := pendingSignIn(t)

	// When the browser comes back with its state and the error access_denied instead of a code
	status, _ := get(t, f, "/mcp-sign-in/callback?state="+signInState+"&error=access_denied")

	// Then the refusal is kept for the sign-in, which takes no code after it
	answer, taken, err := f.store.TakeMCPSignInAnswer(t.Context(), access.Hash(signInState))
	if err != nil || !taken || answer.Refusal != "access_denied" {
		t.Errorf("answer = %+v, %v, %v; want the refusal access_denied", answer, taken, err)
	}
	if status != http.StatusOK {
		t.Errorf("callback = %d, want 200", status)
	}
}

func TestMCPSignInCallback_RefusesAnAnswerWithNeitherCodeNorError(t *testing.T) {
	// Given a pending sign-in
	f := pendingSignIn(t)

	// When the browser comes back with its state alone
	status, _ := get(t, f, "/mcp-sign-in/callback?state="+signInState)

	// Then it answers 400, and the sign-in still waits for a code
	if status != http.StatusBadRequest {
		t.Errorf("callback = %d, want 400", status)
	}
	if status := callback(t, f, signInState, "the-code"); status != http.StatusOK {
		t.Errorf("callback after = %d, want the sign-in still waiting", status)
	}
}
