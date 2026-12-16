package access

import (
	"regexp"
	"testing"
)

func TestNewToken_TwoTokensDiffer(t *testing.T) {
	// Given a first token
	first, err := NewToken()
	if err != nil {
		t.Fatalf("first token: %v", err)
	}

	// When making a second
	second, err := NewToken()
	if err != nil {
		t.Fatalf("second token: %v", err)
	}

	// Then they differ
	if first == second {
		t.Errorf("both tokens are %q", first)
	}
}

func TestNewToken_IsAtLeast43URLSafeCharacters(t *testing.T) {
	// Given no setup

	// When making a token
	token, err := NewToken()
	if err != nil {
		t.Fatalf("token: %v", err)
	}

	// Then it is 43 or more URL-safe characters
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{43,}$`).MatchString(token) {
		t.Errorf("token %q is not at least 43 URL-safe characters", token)
	}
}

func TestHash_MatchesTheKnownSHA256OfABC(t *testing.T) {
	// Given the token "abc"

	// When hashing it
	got := Hash("abc")

	// Then it is the FIPS 180-2 test vector for "abc"
	want := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	if got != want {
		t.Errorf("Hash(abc) = %s, want %s", got, want)
	}
}
