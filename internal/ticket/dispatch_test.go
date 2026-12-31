package ticket_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/ticket/trackertest"
)

// dispatchOfTwo is a Dispatch sending keys starting ABC- to jira and every other key to gitHub, each holding one ticket.
func dispatchOfTwo(t *testing.T) (d ticket.Dispatch, gitHub, jira *trackertest.Memory) {
	t.Helper()
	gitHub, jira = &trackertest.Memory{}, &trackertest.Memory{}
	for tracker, key := range map[*trackertest.Memory]string{gitHub: "acme/widgets#1", jira: "ABC-1"} {
		if err := tracker.Put(factory.Ticket{Key: key, Title: key, State: factory.ToDo, Labels: []string{"factory:g"}},
			nil); err != nil {
			t.Fatal(err)
		}
	}
	owns := func(key string) bool { return strings.HasPrefix(key, "ABC-") }
	return ticket.Dispatch{Default: gitHub, Routes: []ticket.Route{{Owns: owns, Tracker: jira}}}, gitHub, jira
}

func TestDispatch_SendsAKeyToTheTrackerOfTheRouteThatOwnsIt(t *testing.T) {
	// Given a dispatch sending ABC- keys to a Jira tracker and other keys to a GitHub one
	d, gitHub, jira := dispatchOfTwo(t)

	// When commenting on ABC-1 and on acme/widgets#1, and reading each
	for _, key := range []string{"ABC-1", "acme/widgets#1"} {
		if err := d.Comment(t.Context(), key, "on "+key); err != nil {
			t.Fatal(err)
		}
	}
	var read []string
	for _, key := range []string{"ABC-1", "acme/widgets#1"} {
		tk, err := d.Read(t.Context(), key)
		if err != nil {
			t.Fatal(err)
		}
		read = append(read, tk.Title)
	}

	// Then each comment reached its own tracker only, and each read answered its own ticket
	got := map[string][]string{
		"jira ABC-1": jira.Comments("ABC-1"), "jira acme/widgets#1": jira.Comments("acme/widgets#1"),
		"github ABC-1": gitHub.Comments("ABC-1"), "github acme/widgets#1": gitHub.Comments("acme/widgets#1"),
	}
	want := map[string][]string{
		"jira ABC-1": {"on ABC-1"}, "jira acme/widgets#1": nil,
		"github ABC-1": nil, "github acme/widgets#1": {"on acme/widgets#1"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"ABC-1", "acme/widgets#1"}, read); diff != "" {
		t.Errorf("read titles (-want +got):\n%s", diff)
	}
}

func TestDispatch_ListsReposWithTheDefaultTracker(t *testing.T) {
	// Given a dispatch sending ABC- keys to a Jira tracker and other keys to a GitHub one
	d, _, _ := dispatchOfTwo(t)

	// When listing acme/widgets's tickets started with factory:g
	got, err := d.Started(t.Context(), "acme/widgets", "factory:g")
	if err != nil {
		t.Fatal(err)
	}

	// Then the GitHub tracker's ticket is listed
	if len(got) != 1 || got[0].Key != "acme/widgets#1" {
		t.Errorf("Started = %v, want acme/widgets#1", got)
	}
}
