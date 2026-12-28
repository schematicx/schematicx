package definition_test

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
)

func stationWithTools(tools ...string) factory.Definition {
	station := factory.Station{Name: "triage"}
	for _, name := range tools {
		station.Tools = append(station.Tools, factory.Tool{Name: name})
	}
	return factory.Definition{Factories: []factory.Factory{{Key: "ops", Stations: []factory.Station{station}}}}
}

func TestCheckMCPServers_RefusesAToolOfAServerConfigDoesNotName(t *testing.T) {
	// Given a station listing sentry/* while config names only aws
	def := stationWithTools("read_pr", "sentry/*")

	// When checking its MCP servers
	problems := definition.CheckMCPServers(def, []string{"aws"})

	// Then there is one problem under tools naming the station, the factory and sentry
	want := definition.ProblemErrors{{
		File: "factories/ops/stations/triage.md",
		Key:  "tools",
		Message: "station triage of factory ops uses tools of MCP server sentry, which config.yaml does not name: " +
			"add it to mcp_servers in config.yaml",
	}}
	if diff := cmp.Diff(want, problems); diff != "" {
		t.Errorf("problems mismatch (-want +got):\n%s", diff)
	}
}

func TestCheckMCPServers_TakesAToolOfAServerConfigNames(t *testing.T) {
	// Given a station listing aws/describe_services and a tool of the factory, with config naming aws
	def := stationWithTools("read_pr", "aws/describe_services")

	// When checking its MCP servers
	problems := definition.CheckMCPServers(def, []string{"aws"})

	// Then there are no problems
	if len(problems) != 0 {
		t.Errorf("problems = %v, want none", problems)
	}
}

func TestCheckMCPServers_NamesAnUnknownServerOnceForAStationListingSeveralOfItsTools(t *testing.T) {
	// Given a station listing two tools of sentry while config names no server
	def := stationWithTools("sentry/list_issues", "sentry/get_issue")

	// When checking its MCP servers
	problems := definition.CheckMCPServers(def, nil)

	// Then there is one problem
	if len(problems) != 1 {
		t.Errorf("problems = %v, want one", problems)
	}
}

func TestRead_RefusesAnMCPToolThatCannotWork(t *testing.T) {
	tests := []struct {
		name  string
		tools string
		want  string
	}{
		{"no server", "\"/x\"", "tool /x names no MCP server before the slash: write <server>/<tool>"},
		{"no tool", "aws/", "tool aws/ names no tool after the slash: write aws/<tool>, or aws/* for all its tools"},
		{
			"a server name with an underscore", "aws_prod/x",
			"tool aws_prod/x: MCP server name aws_prod may hold only letters, digits and hyphens",
		},
		{
			"settings", "{ aws/x: { max_open: 2 } }",
			"tool aws/x of MCP server aws takes no settings: max_open, approval and into are for create_issue",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Given an agent station listing the case's tool
			dir := t.TempDir()
			writeMinimalFactory(t, dir)
			writeFile(t, dir, "factories/minimal/stations/answer.md",
				"---\nstarts_on: { label: ready }\ntools: ["+tc.tools+"]\nnext: end\n---\nA.\n")

			// When reading it
			_, err := definition.Read(dir)

			// Then the one problem is under tools with the case's message
			var problems definition.ProblemErrors
			if !errors.As(err, &problems) {
				t.Fatalf("Read error = %v, want problems", err)
			}
			want := definition.ProblemErrors{{File: "factories/minimal/stations/answer.md", Key: "tools", Message: tc.want}}
			if diff := cmp.Diff(want, problems); diff != "" {
				t.Errorf("problems mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRead_AcceptsToolsOfAnMCPServer(t *testing.T) {
	// Given an agent station listing one tool of aws and every tool of sentry
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/answer.md",
		"---\nstarts_on: { label: ready }\ntools: [aws/describe_services, sentry/*]\nnext: end\n---\nA.\n")

	// When reading it
	_, err := definition.Read(dir)
	// Then there are no problems
	if err != nil {
		t.Errorf("Read error = %v, want none", err)
	}
}

func TestStationsUsingMCPServer_NamesEachStationWhoseToolsNameTheServer(t *testing.T) {
	// Given a factory with build listing aws/describe twice, triage listing aws/* and review listing only sentry/*
	tools := func(names ...string) []factory.Tool {
		var out []factory.Tool
		for _, name := range names {
			out = append(out, factory.Tool{Name: name})
		}
		return out
	}
	def := factory.Definition{Factories: []factory.Factory{
		{Key: "ops", Stations: []factory.Station{
			{Name: "build", Tools: tools("read_pr", "aws/describe", "aws/list")},
			{Name: "review", Tools: tools("sentry/*")},
		}},
		{Key: "support", Stations: []factory.Station{{Name: "triage", Tools: tools("aws/*")}}},
	}}

	// When asking which stations use aws
	stations := definition.StationsUsingMCPServer(def, "aws")

	// Then they are build and triage, each once as <factory>/<station>
	if diff := cmp.Diff([]string{"ops/build", "support/triage"}, stations); diff != "" {
		t.Errorf("stations mismatch (-want +got):\n%s", diff)
	}
}

func TestStationsUsingMCPServer_IsEmptyForAServerNoStationNames(t *testing.T) {
	// Given a station listing tools of sentry and a factory tool named like a server
	def := stationWithTools("aws", "sentry/*")

	// When asking which stations use aws
	stations := definition.StationsUsingMCPServer(def, "aws")

	// Then there are none
	if len(stations) != 0 {
		t.Errorf("stations = %v, want none", stations)
	}
}
