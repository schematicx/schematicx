package engine

import (
	"strings"
	"testing"
)

func TestHideValues_HidesALongerSecretWholeWhenAShorterOneIsPartOfIt(t *testing.T) {
	// Given a profile set to prod and a token holding prod
	t.Setenv("ENGINE_TEST_PROFILE", "prod")
	t.Setenv("ENGINE_TEST_TOKEN", "tok-prod-9f8e7d")

	// When a text holding the token is hidden
	text := hideValues("token tok-prod-9f8e7d", secretForms([]string{"ENGINE_TEST_PROFILE", "ENGINE_TEST_TOKEN"}))

	// Then the whole token is hidden
	if text != "token [hidden]" {
		t.Errorf("text = %q, want %q", text, "token [hidden]")
	}
}

func TestHideValues_HidesASecretAsAJSONStringWritesIt(t *testing.T) {
	// Given a password holding a quote and a backslash
	t.Setenv("ENGINE_TEST_PASSWORD", `p"w\d`)

	// When a text holding it inside JSON is hidden
	text := hideValues(`{"pw":"p\"w\\d"}`, secretForms([]string{"ENGINE_TEST_PASSWORD"}))

	// Then the escaped password is hidden
	if want := `{"pw":"[hidden]"}`; text != want {
		t.Errorf("text = %q, want %q", text, want)
	}
}

func TestCutName_CutsANameLongerThanTheLimit(t *testing.T) {
	// Given a tool name of 100 characters
	name := strings.Repeat("a", 100)

	// When it is cut for a failure reason
	cut := cutName(name)

	// Then it keeps the first 40 characters and ends with …
	if want := strings.Repeat("a", 40) + "…"; cut != want {
		t.Errorf("cut = %q, want %q", cut, want)
	}
}
