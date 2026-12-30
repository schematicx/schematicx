package gateway_test

import (
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
)

// toolGateway is a gateway whose run grantedRun is granted tools.
func toolGateway(t *testing.T, tools ...string) (*gateway.Server, *gateway.Copies) {
	t.Helper()
	g := newGateway(t, noCopies(t))
	if err := g.GrantRun(t.Context(), factory.RunGrant{RunID: grantedRun, Repo: repo, Tools: tools}); err != nil {
		t.Fatal(err)
	}
	return gateway.ServerOf(g), g
}

func TestAllowsTool_FollowsTheToolsOfTheRunsGrant(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		granted      []string
		server, tool string
		allowed      bool
	}{
		{"the named tool", []string{"srv/read"}, "srv", "read", true},
		{"another tool of the server", []string{"srv/read"}, "srv", "write", false},
		{"any tool of a server granted whole", []string{"srv/*"}, "srv", "write", true},
		{"a tool of the same name at another server", []string{"srv/read"}, "other", "read", false},
		{"a GitHub tool's name", []string{"read"}, "srv", "read", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			// Given a run granted c.granted
			s, _ := toolGateway(t, c.granted...)

			// When asking whether it may use the server's tool
			err := s.AllowsTool(grantedRun, c.server, c.tool)

			// Then it is allowed exactly when the grant names it
			if (err == nil) != c.allowed {
				t.Errorf("AllowsTool(%s, %s) = %v, want allowed %v", c.server, c.tool, err, c.allowed)
			}
		})
	}
}

func TestAllowsTool_RefusesARunThatEnded(t *testing.T) {
	t.Parallel()
	// Given a run granted srv/read whose grant then ended
	s, g := toolGateway(t, "srv/read")
	if err := g.EndRun(t.Context(), grantedRun); err != nil {
		t.Fatal(err)
	}

	// When asking whether it may use srv/read
	err := s.AllowsTool(grantedRun, "srv", "read")

	// Then it is refused, naming the run, server and tool
	if err == nil {
		t.Fatal("AllowsTool = nil, want a refusal")
	}
	for _, want := range []string{"run 7", "srv", "read"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
}
