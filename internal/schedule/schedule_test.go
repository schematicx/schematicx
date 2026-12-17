package schedule_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/schedule"
)

func utc(text string) time.Time {
	t, err := time.Parse(time.RFC3339, text)
	if err != nil {
		panic(err)
	}
	return t.UTC()
}

func TestNextRuns_FollowsTheCronRules(t *testing.T) {
	tests := []struct {
		name  string
		text  string
		after string
		want  []string
	}{
		{"every minute", "* * * * *", "2026-01-01T00:00:00Z", []string{"2026-01-01T00:01:00Z", "2026-01-01T00:02:00Z"}},
		{"strictly after a time within a minute", "* * * * *", "2026-01-01T00:00:30Z", []string{"2026-01-01T00:01:00Z"}},
		{"daily at six", "0 6 * * *", "2026-01-01T07:00:00Z", []string{"2026-01-02T06:00:00Z", "2026-01-03T06:00:00Z"}},
		{"every quarter hour", "*/15 * * * *", "2026-01-01T10:07:00Z", []string{"2026-01-01T10:15:00Z", "2026-01-01T10:30:00Z"}},
		{"a list", "0,3 * * * *", "2026-01-01T00:00:00Z", []string{"2026-01-01T00:03:00Z", "2026-01-01T01:00:00Z"}},
		{
			"a range with a step", "10-30/10 * * * *", "2026-01-01T00:00:00Z",
			[]string{"2026-01-01T00:10:00Z", "2026-01-01T00:20:00Z", "2026-01-01T00:30:00Z", "2026-01-01T01:10:00Z"},
		},
		{
			"a start with a step", "5/20 * * * *", "2026-01-01T00:00:00Z",
			[]string{"2026-01-01T00:05:00Z", "2026-01-01T00:25:00Z", "2026-01-01T00:45:00Z", "2026-01-01T01:05:00Z"},
		},
		{"weekday names in a range", "0 9 * * MON-FRI", "2026-01-02T10:00:00Z", []string{"2026-01-05T09:00:00Z"}},
		{"0 is Sunday", "0 0 * * 0", "2026-01-01T00:00:00Z", []string{"2026-01-04T00:00:00Z", "2026-01-11T00:00:00Z"}},
		{"7 is Sunday", "0 0 * * 7", "2026-01-01T00:00:00Z", []string{"2026-01-04T00:00:00Z", "2026-01-11T00:00:00Z"}},
		{"? in day of month", "0 12 ? * SUN", "2026-01-01T00:00:00Z", []string{"2026-01-04T12:00:00Z"}},
		{"? in day of week", "0 12 15 * ?", "2026-01-01T00:00:00Z", []string{"2026-01-15T12:00:00Z", "2026-02-15T12:00:00Z"}},
		{"lower-case month name", "0 0 1 jan *", "2026-01-01T00:00:00Z", []string{"2027-01-01T00:00:00Z"}},
		{"month names in a range", "0 0 1 NOV-DEC *", "2026-01-01T00:00:00Z", []string{"2026-11-01T00:00:00Z", "2026-12-01T00:00:00Z"}},
		{
			"day of month and day of week must both match", "0 9 13 * FRI", "2026-01-01T00:00:00Z",
			[]string{"2026-02-13T09:00:00Z", "2026-03-13T09:00:00Z", "2026-11-13T09:00:00Z"},
		},
		{"29 February only in a leap year", "0 0 29 2 *", "2026-01-01T00:00:00Z", []string{"2028-02-29T00:00:00Z"}},
		{"@yearly", "@yearly", "2026-01-01T00:00:00Z", []string{"2027-01-01T00:00:00Z"}},
		{"@annually", "@annually", "2026-01-01T00:00:00Z", []string{"2027-01-01T00:00:00Z"}},
		{"@monthly", "@monthly", "2026-01-01T00:00:00Z", []string{"2026-02-01T00:00:00Z"}},
		{"@weekly", "@weekly", "2026-01-01T00:00:00Z", []string{"2026-01-04T00:00:00Z"}},
		{"@daily", "@daily", "2026-01-01T00:00:00Z", []string{"2026-01-02T00:00:00Z"}},
		{"@midnight", "@midnight", "2026-01-01T00:00:00Z", []string{"2026-01-02T00:00:00Z"}},
		{"@hourly", "@hourly", "2026-01-01T00:00:00Z", []string{"2026-01-01T01:00:00Z", "2026-01-01T02:00:00Z"}},
		{"a date that never comes", "0 0 30 2 *", "2026-01-01T00:00:00Z", []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given the parsed schedule
			cron, err := schedule.Parse(tt.text)
			if err != nil {
				t.Fatalf("Parse(%q): %v", tt.text, err)
			}

			// When asking for its next runs in UTC
			runs := cron.NextRuns(utc(tt.after), time.UTC, len(tt.want))

			// Then they are the expected times
			got := make([]string, len(runs))
			for i, run := range runs {
				got[i] = run.UTC().Format(time.RFC3339)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("runs (-want +got):\n%s", diff)
			}
		})
	}
}

func TestNext_IsZeroForAScheduleThatNeverRuns(t *testing.T) {
	// Given a schedule for 30 February
	cron, err := schedule.Parse("0 0 30 2 *")
	if err != nil {
		t.Fatal(err)
	}

	// When asking for its next run
	next := cron.Next(utc("2026-01-01T00:00:00Z"), time.UTC)

	// Then there is none
	if !next.IsZero() {
		t.Errorf("Next = %v, want the zero time", next)
	}
}

func TestNext_TakesAStepLargerThanTheFieldAsItsStartOnly(t *testing.T) {
	// Given a minute step far larger than an hour
	cron, err := schedule.Parse("1/9223372036854775807 * * * *")
	if err != nil {
		t.Fatal(err)
	}

	// When asking for its next run after midnight
	got := cron.Next(utc("2026-01-01T00:00:00Z"), time.UTC)

	// Then it runs at minute 1 only
	if want := utc("2026-01-01T00:01:00Z"); !got.Equal(want) {
		t.Errorf("Next = %s, want %s", got, want)
	}
}

func TestNextRuns_ReadsTheWallClockInTheZoneAcrossDaylightSaving(t *testing.T) {
	tests := []struct {
		name  string
		text  string
		after string
		want  []string
		zone  string
	}{
		{
			"nine o'clock keeps to the wall clock over spring forward", "0 9 * * *", "2026-03-28T00:00:00Z",
			[]string{"2026-03-28T09:00:00+01:00", "2026-03-29T09:00:00+02:00"},
			"Europe/Stockholm",
		},
		{
			"a time skipped by spring forward runs shifted forward", "30 2 * * *", "2026-03-28T12:00:00Z",
			[]string{"2026-03-29T03:30:00+02:00", "2026-03-30T02:30:00+02:00"},
			"Europe/Stockholm",
		},
		{
			"a time repeated by fall back runs once", "30 2 * * *", "2026-10-24T12:00:00Z",
			[]string{"2026-10-25T02:30:00+01:00", "2026-10-26T02:30:00+01:00"},
			"Europe/Stockholm",
		},
		{
			"a time skipped by spring forward in New York runs shifted forward", "30 2 * * *", "2026-03-07T12:00:00Z",
			[]string{"2026-03-08T03:30:00-04:00", "2026-03-09T02:30:00-04:00"},
			"America/New_York",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given the parsed schedule and the case's zone
			cron, err := schedule.Parse(tt.text)
			if err != nil {
				t.Fatal(err)
			}
			zone, err := time.LoadLocation(tt.zone)
			if err != nil {
				t.Fatal(err)
			}

			// When asking for its next runs in the case's zone
			runs := cron.NextRuns(utc(tt.after), zone, len(tt.want))

			// Then they are the expected times in that zone
			got := make([]string, len(runs))
			for i, run := range runs {
				got[i] = run.Format(time.RFC3339)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("runs (-want +got):\n%s", diff)
			}
		})
	}
}

func TestParse_RefusesTextOfTheWrongShape(t *testing.T) {
	for _, text := range []string{"0 9 * *", "0 9 * * * *", "@often", ""} {
		t.Run(text, func(t *testing.T) {
			// Given text that is neither five fields nor a known macro
			// When parsing it
			_, err := schedule.Parse(text)

			// Then the error is a shape error
			if !errors.Is(err, schedule.ErrShape) {
				t.Errorf("Parse(%q) error = %v, want ErrShape", text, err)
			}
		})
	}
}

func TestParse_RefusesABadFieldSayingWhy(t *testing.T) {
	tests := []struct {
		text string
		want string
	}{
		{"0 25 * * *", "hour 25 is out of range 0-23"},
		{"60 * * * *", "minute 60 is out of range 0-59"},
		{"0 0 0 * *", "day of month 0 is out of range 1-31"},
		{"0 0 * 13 *", "month 13 is out of range 1-12"},
		{"0 0 * * 8", "day of week 8 is out of range 0-7"},
		{"? * * * *", "minute does not take ?"},
		{"0 0 * FOO *", `month "FOO" is not a number`},
		{"30-10 * * * *", "minute range 30-10 runs backwards"},
		{"*/0 * * * *", `minute step "0" is not a whole number of at least 1`},
		{"1,,2 * * * *", `minute "" is not a number`},
	}
	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			// Given five fields, one of them malformed
			// When parsing them
			_, err := schedule.Parse(tt.text)

			// Then the error names the field and why, and is not a shape error
			if err == nil || errors.Is(err, schedule.ErrShape) || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Parse(%q) error = %v, want one saying %q", tt.text, err, tt.want)
			}
		})
	}
}
