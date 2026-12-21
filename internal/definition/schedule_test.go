package definition_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
)

func TestRead_RefusesABadScheduleWithItsMessage(t *testing.T) {
	tests := []struct {
		name     string
		schedule string
		want     string
	}{
		{
			name: "four fields", schedule: "0 9 * *",
			want: `starts_on schedule must be a five-field cron string such as "0 6 * * *" or a macro such as @daily, got "0 9 * *"`,
		},
		{
			name: "an unknown macro", schedule: "@often",
			want: `starts_on schedule must be a five-field cron string such as "0 6 * * *" or a macro such as @daily, got "@often"`,
		},
		{
			name: "not cron", schedule: "0 25 * * *",
			want: `starts_on schedule is not a valid cron string "0 25 * * *": hour 25 is out of range 0-23`,
		},
		{name: "never fires", schedule: "0 0 30 2 *", want: `starts_on schedule "0 0 30 2 *" never runs`},
		{
			name: "every minute", schedule: "* * * * *",
			want: `starts_on schedule "* * * * *" can run twice within 1 minutes; the minimum gap between runs is 5 minutes`,
		},
		{
			name: "a short uneven gap", schedule: "0,3 * * * *",
			want: `starts_on schedule "0,3 * * * *" can run twice within 3 minutes; the minimum gap between runs is 5 minutes`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a station that starts on the schedule
			dir := t.TempDir()
			writeMinimalFactory(t, dir)
			writeFile(t, dir, "factories/minimal/stations/answer.md",
				"---\nstarts_on: { schedule: \""+tt.schedule+"\" }\nnext: end\n---\nA.\n")

			// When reading it
			_, err := definition.Read(dir)

			// Then exactly one problem names starts_on.schedule with the message
			var problems definition.ProblemErrors
			if !errors.As(err, &problems) || len(problems) != 1 {
				t.Fatalf("Read error = %v, want exactly one problem", err)
			}
			want := definition.Problem{File: "factories/minimal/stations/answer.md", Key: "starts_on.schedule", Message: tt.want}
			if diff := cmp.Diff(want, problems[0]); diff != "" {
				t.Errorf("problem (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRead_AcceptsAScheduleThatRunsAtMostEveryFiveMinutes(t *testing.T) {
	for _, text := range []string{"*/5 * * * *", "@daily", "0 9 * * MON-FRI"} {
		t.Run(text, func(t *testing.T) {
			// Given a station that starts on the schedule, on one repo
			dir := t.TempDir()
			writeMinimalFactory(t, dir)
			writeFile(t, dir, "factories/minimal/stations/answer.md",
				"---\nstarts_on: { schedule: \""+text+"\", repos: [acme/widgets] }\nnext: end\n---\nA.\n")

			// When reading it
			_, err := definition.Read(dir)
			// Then there are no problems
			if err != nil {
				t.Errorf("Read error = %v, want none", err)
			}
		})
	}
}

func TestRead_RefusesReposWithoutASchedule(t *testing.T) {
	// Given a station that names repos but starts on a label
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/answer.md",
		"---\nstarts_on: { label: ready, repos: [acme/widgets] }\nnext: end\n---\nA.\n")

	// When reading it
	_, err := definition.Read(dir)

	// Then exactly one problem names starts_on.repos
	var problems definition.ProblemErrors
	if !errors.As(err, &problems) || len(problems) != 1 {
		t.Fatalf("Read error = %v, want exactly one problem", err)
	}
	if problems[0].Key != "starts_on.repos" || !strings.Contains(problems[0].Message, "schedule") {
		t.Errorf("problem = %+v, want key starts_on.repos saying it needs a schedule", problems[0])
	}
}

func TestCheckRepos_RefusesARepoTheServerDoesNotServe(t *testing.T) {
	// Given a scheduled station on a served and an unserved repo
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/answer.md",
		"---\nstarts_on: { schedule: \"@daily\", repos: [Acme/Widgets, acme/other] }\nnext: end\n---\nA.\n")
	def, err := definition.Read(dir)
	if err != nil {
		t.Fatal(err)
	}

	// When checking it against a server that serves only acme/widgets
	problems := definition.CheckRepos(def, []string{"acme/widgets"})

	// Then only the unserved repo is refused, by name
	if len(problems) != 1 || problems[0].Key != "starts_on.repos" || !strings.Contains(problems[0].Message, "acme/other") ||
		problems[0].File != "factories/minimal/stations/answer.md" {
		t.Errorf("problems = %v, want one naming acme/other under starts_on.repos", problems)
	}
}
