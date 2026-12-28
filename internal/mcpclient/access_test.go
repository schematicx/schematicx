package mcpclient_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/mcpclient"
)

func TestAccessValues_ReadsNoGitHubToken(t *testing.T) {
	// Given GITHUB_TOKEN and a server's SENTRY_TOKEN set
	t.Setenv("GITHUB_TOKEN", "ghp-not-for-servers")
	t.Setenv("SENTRY_TOKEN", "sentry-secret-1")

	// When reading the access values of both names
	values := mcpclient.AccessValues([]string{"GITHUB_TOKEN", "SENTRY_TOKEN"})

	// Then only SENTRY_TOKEN's value is read
	if diff := cmp.Diff([]string{"sentry-secret-1"}, values); diff != "" {
		t.Errorf("AccessValues mismatch (-want +got):\n%s", diff)
	}
}
