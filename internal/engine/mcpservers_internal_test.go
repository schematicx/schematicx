package engine

import (
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/mcpclient"
)

func TestHideValues_HidesALongerSecretWholeWhenAShorterOneIsPartOfIt(t *testing.T) {
	// Given a profile set to prod-eu-1 and a token holding it
	t.Setenv("ENGINE_TEST_PROFILE", "prod-eu-1")
	t.Setenv("ENGINE_TEST_TOKEN", "tok-prod-eu-1-9f8e7d")

	// When a text holding the token is hidden
	text := mcpclient.Hide("token tok-prod-eu-1-9f8e7d", secretValues([]string{"ENGINE_TEST_PROFILE", "ENGINE_TEST_TOKEN"})...)

	// Then the whole token is hidden
	if text != "token [hidden]" {
		t.Errorf("text = %q, want %q", text, "token [hidden]")
	}
}

func TestHideValues_HidesASecretAsAJSONStringWritesIt(t *testing.T) {
	// Given a password holding a quote and a backslash
	t.Setenv("ENGINE_TEST_PASSWORD", `pass"word\d`)

	// When a text holding it inside JSON is hidden
	text := mcpclient.Hide(`{"pw":"pass\"word\\d"}`, secretValues([]string{"ENGINE_TEST_PASSWORD"})...)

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
