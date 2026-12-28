package factory_test

import (
	"testing"

	"github.com/schematicx/schematicx/internal/factory"
)

func TestToolMCPServer_CutsTheNameAtItsFirstSlash(t *testing.T) {
	tests := []struct {
		name, tool, wantServer, wantTool string
		wantOK                           bool
	}{
		{"a server's tool", "aws/describe_services", "aws", "describe_services", true},
		{"every tool of a server", "sentry/*", "sentry", "*", true},
		{"a later slash stays in the tool", "aws/s3/list", "aws", "s3/list", true},
		{"a tool of the factory", "read_pr", "", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Given a tool with the case's name
			tool := factory.Tool{Name: tc.tool}

			// When asking for its MCP server
			server, name, ok := tool.MCPServer()

			// Then it gives the server and tool on either side of the first slash, and ok only when there is one
			if server != tc.wantServer || name != tc.wantTool || ok != tc.wantOK {
				t.Errorf("MCPServer() = %q, %q, %v; want %q, %q, %v", server, name, ok, tc.wantServer, tc.wantTool, tc.wantOK)
			}
		})
	}
}

func TestIsMCPServerName_TakesOnlyLettersDigitsAndHyphens(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"aws", true},
		{"Sentry-2", true},
		{"", false},
		{"aws/prod", false},
		{"aws_prod", false},
		{"aws prod", false},
		{"åtta", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Given the case's name
			// When checking it as an MCP server's name
			got := factory.IsMCPServerName(tc.name)

			// Then it is taken only when it holds letters, digits and hyphens alone
			if got != tc.want {
				t.Errorf("IsMCPServerName(%q) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}
