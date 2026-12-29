package sqlite

import (
	"testing"
	"time"
)

var signInNow = time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

func TestReceiveMCPSignInCode_KeepsTheCodeOfAPendingSignInForItsTaking(t *testing.T) {
	// Given a pending sign-in that runs out in ten minutes
	s := openMigrated(t)
	if err := s.AddMCPSignIn(t.Context(), "state-hash", "notes", signInNow.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}

	// When its code arrives and is taken
	received, err := s.ReceiveMCPSignInCode(t.Context(), "state-hash", "the-code", signInNow)
	if err != nil {
		t.Fatal(err)
	}
	answer, taken, err := s.TakeMCPSignInAnswer(t.Context(), "state-hash")

	// Then the code was received and is the one taken
	if err != nil || !received || !taken || answer.Code != "the-code" {
		t.Errorf("received %v, taken %+v %v, %v; want the code received and taken", received, answer, taken, err)
	}
}

func TestReceiveMCPSignInCode_RefusesAnUnknownExpiredOrAnsweredSignIn(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state string
		at    time.Time
	}{
		{name: "unknown", state: "other-hash", at: signInNow},
		{name: "expired", state: "state-hash", at: signInNow.Add(10 * time.Minute)},
		{name: "answered", state: "answered-hash", at: signInNow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a pending sign-in running out in ten minutes and one that already has its code
			s := openMigrated(t)
			for _, h := range []string{"state-hash", "answered-hash"} {
				if err := s.AddMCPSignIn(t.Context(), h, "notes", signInNow.Add(10*time.Minute)); err != nil {
					t.Fatal(err)
				}
			}
			if ok, err := s.ReceiveMCPSignInCode(t.Context(), "answered-hash", "first", signInNow); err != nil || !ok {
				t.Fatalf("first code: %v, %v", ok, err)
			}

			// When a code arrives for the case's state at its time
			received, err := s.ReceiveMCPSignInCode(t.Context(), tc.state, "late-code", tc.at)

			// Then it is refused
			if err != nil || received {
				t.Errorf("received = %v, %v; want refused", received, err)
			}
		})
	}
}

func TestTakeMCPSignInAnswer_GivesACodeOnlyOnce(t *testing.T) {
	// Given a sign-in whose code was taken
	s := openMigrated(t)
	if err := s.AddMCPSignIn(t.Context(), "state-hash", "notes", signInNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReceiveMCPSignInCode(t.Context(), "state-hash", "the-code", signInNow); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.TakeMCPSignInAnswer(t.Context(), "state-hash"); err != nil {
		t.Fatal(err)
	}

	// When taking it again, and a code arriving again
	_, taken, err := s.TakeMCPSignInAnswer(t.Context(), "state-hash")
	received, receiveErr := s.ReceiveMCPSignInCode(t.Context(), "state-hash", "again", signInNow)

	// Then neither is accepted
	if err != nil || taken || receiveErr != nil || received {
		t.Errorf("taken %v (%v), received %v (%v); want neither", taken, err, received, receiveErr)
	}
}

func TestTakeMCPSignInAnswer_GivesNothingBeforeTheCodeArrives(t *testing.T) {
	// Given a pending sign-in with no code yet
	s := openMigrated(t)
	if err := s.AddMCPSignIn(t.Context(), "state-hash", "notes", signInNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	// When taking its code
	_, taken, err := s.TakeMCPSignInAnswer(t.Context(), "state-hash")

	// Then there is none, and the sign-in still waits for one
	if err != nil || taken {
		t.Errorf("taken = %v, %v; want nothing", taken, err)
	}
	if ok, err := s.ReceiveMCPSignInCode(t.Context(), "state-hash", "the-code", signInNow); err != nil || !ok {
		t.Errorf("receive after = %v, %v; want the sign-in still waiting", ok, err)
	}
}

func TestReceiveMCPSignInRefusal_KeepsTheRefusalForItsTakingAndThenNoCode(t *testing.T) {
	// Given a pending sign-in
	s := openMigrated(t)
	if err := s.AddMCPSignIn(t.Context(), "state-hash", "notes", signInNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	// When the browser brings back a refusal, and then a code
	refused, err := s.ReceiveMCPSignInRefusal(t.Context(), "state-hash", "access_denied", signInNow)
	if err != nil {
		t.Fatal(err)
	}
	received, receiveErr := s.ReceiveMCPSignInCode(t.Context(), "state-hash", "the-code", signInNow)
	answer, taken, takeErr := s.TakeMCPSignInAnswer(t.Context(), "state-hash")

	// Then the refusal is kept and taken, and the code is not
	if !refused || receiveErr != nil || received || takeErr != nil || !taken ||
		answer != (MCPSignInAnswer{Refusal: "access_denied"}) {
		t.Errorf("refused %v, received %v (%v), taken %+v %v (%v); want only the refusal", refused, received,
			receiveErr, answer, taken, takeErr)
	}
}
