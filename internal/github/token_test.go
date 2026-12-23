package github_test

import (
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/github"
)

func lookupFrom(env map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		v, ok := env[key]
		return v, ok
	}
}

func TestEnvToken_ReturnsTheTrimmedVariable(t *testing.T) {
	// Given ALTAIR_GITHUB_TOKEN holding a token with surrounding space
	source := github.EnvToken{Name: "ALTAIR_GITHUB_TOKEN", LookupEnv: lookupFrom(map[string]string{
		"ALTAIR_GITHUB_TOKEN": "  altair-token\n",
	})}

	// When asking for the token
	token, err := source.Token(t.Context())
	// Then it is the variable without the space
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if token != "altair-token" {
		t.Errorf("token = %q, want altair-token", token)
	}
}

func TestEnvToken_RefusesAnUnsetOrBlankVariableNamingIt(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
	}{
		{"unset", map[string]string{}},
		{"blank", map[string]string{"ALTAIR_GITHUB_TOKEN": " \t "}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Given ALTAIR_GITHUB_TOKEN as the case has it
			source := github.EnvToken{Name: "ALTAIR_GITHUB_TOKEN", LookupEnv: lookupFrom(c.env)}

			// When asking for the token
			_, err := source.Token(t.Context())

			// Then it fails naming the variable
			if err == nil || !strings.Contains(err.Error(), "ALTAIR_GITHUB_TOKEN") {
				t.Errorf("err = %v, want one naming ALTAIR_GITHUB_TOKEN", err)
			}
		})
	}
}
