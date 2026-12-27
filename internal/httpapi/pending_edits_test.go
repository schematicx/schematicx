package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/factoryedit"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/httpapi"
	"github.com/schematicx/schematicx/internal/run"
)

// pendingEditsByKey gets /api/factories and answers each factory's pendingEdits by key.
func pendingEditsByKey(t *testing.T, f fixture) map[string][]pendingEditWire {
	t.Helper()
	code, body := getAuthed(t, f, "/api/factories")
	if code != http.StatusOK {
		t.Fatalf("GET /api/factories = %d %q, want 200", code, body)
	}
	var factories []factoryWire
	decodeStrict(t, body, &factories)
	byKey := map[string][]pendingEditWire{}
	for _, f := range factories {
		byKey[f.Key] = f.PendingEdits
	}
	return byKey
}

// withFactory adds a factory keyed key to the served definition besides the full example's.
func withFactory(key, letter string) func(*httpapi.WorkItems) {
	return func(w *httpapi.WorkItems) {
		extra := factory.Factory{
			Key: key, Name: key, Letter: letter, Color: "oklch(0.7 0.1 30)",
			Stations: []factory.Station{{Name: "fit", StartsOn: factory.StartsOn{Label: "ready"}, Next: factory.Next{Station: run.End}}},
		}
		factories := append(slices.Clone(w.Definition.Current().Factories), extra)
		w.Definition = definition.Fixed(factory.Definition{Factories: factories})
	}
}

func TestListFactories_ListsAnOpenedEditPullRequestUnderItsFactoryOnly(t *testing.T) {
	t.Parallel()

	// Given a session, the full example in a clone of acme/factory and a factory ful, whose key is a prefix of full
	f := newPullRequestEditServerWith(t, withFactory("ful", "U"))

	// When an edit of full is opened as pull request #7 and the factories are listed
	if code, answer := postEdit(t, f.editFixture, "full", moreReview(t, f)); code != http.StatusCreated {
		t.Fatalf("POST edits = %d %s, want 201", code, answer)
	}
	pending := pendingEditsByKey(t, f.fixture)

	// Then full lists #7 and ful lists nothing
	want := map[string][]pendingEditWire{
		"full": {{PullRequest: 7, URL: "https://github.com/acme/factory/pull/7"}},
		"ful":  {},
	}
	if diff := cmp.Diff(want, pending); diff != "" {
		t.Errorf("pendingEdits (-want +got):\n%s", diff)
	}
}

func TestListFactories_ListsTheOpenEditPullRequestsOfAFactoryByNumber(t *testing.T) {
	t.Parallel()

	// Given a session and a clone of acme/factory with open edit PRs #9 and #4 for full
	f := newPullRequestEditServer(t)
	f.github.add(9, "factory-edit/full-2", "open")
	f.github.add(4, "factory-edit/full-1", "open")

	// When listing the factories
	pending := pendingEditsByKey(t, f.fixture)

	// Then full lists #4 then #9
	want := []pendingEditWire{
		{PullRequest: 4, URL: "https://github.com/acme/factory/pull/4"},
		{PullRequest: 9, URL: "https://github.com/acme/factory/pull/9"},
	}
	if diff := cmp.Diff(want, pending["full"]); diff != "" {
		t.Errorf("full's pendingEdits (-want +got):\n%s", diff)
	}
}

func TestListFactories_ListsNoPendingEditsForAGitHubCloneWithoutEditPullRequests(t *testing.T) {
	t.Parallel()

	// Given a session and a clone of acme/factory with no pull requests
	f := newPullRequestEditServer(t)

	// When listing the factories
	pending := pendingEditsByKey(t, f.fixture)

	// Then full has an empty pendingEdits
	if diff := cmp.Diff(map[string][]pendingEditWire{"full": {}}, pending); diff != "" {
		t.Errorf("pendingEdits (-want +got):\n%s", diff)
	}
}

func TestListFactories_DoesNotListAClosedEditPullRequest(t *testing.T) {
	t.Parallel()

	// Given a session and a clone of acme/factory with a closed edit PR for full
	f := newPullRequestEditServer(t)
	f.github.add(3, "factory-edit/full-1", "closed")

	// When listing the factories
	pending := pendingEditsByKey(t, f.fixture)

	// Then full has an empty pendingEdits
	if diff := cmp.Diff(map[string][]pendingEditWire{"full": {}}, pending); diff != "" {
		t.Errorf("pendingEdits (-want +got):\n%s", diff)
	}
}

func TestListFactories_DoesNotListAnotherFactorysEditPullRequest(t *testing.T) {
	t.Parallel()

	// Given a session and a clone of acme/factory with an open edit PR for full-extra, whose key starts with full
	f := newPullRequestEditServer(t)
	f.github.add(5, "factory-edit/full-extra-1", "open")

	// When listing the factories
	pending := pendingEditsByKey(t, f.fixture)

	// Then full has an empty pendingEdits
	if diff := cmp.Diff(map[string][]pendingEditWire{"full": {}}, pending); diff != "" {
		t.Errorf("pendingEdits (-want +got):\n%s", diff)
	}
}

func TestListFactories_ListsTheFactoriesWithNoPendingEditsWhenGitHubCannotBeRead(t *testing.T) {
	t.Parallel()

	// Given a session and a clone of acme/factory with an open edit PR for full, whose pull requests GitHub fails to list
	f := newPullRequestEditServer(t)
	f.github.add(4, "factory-edit/full-1", "open")
	f.github.pullsStatus = http.StatusInternalServerError

	// When listing the factories
	pending := pendingEditsByKey(t, f.fixture)

	// Then it still answers full, with an empty pendingEdits
	if diff := cmp.Diff(map[string][]pendingEditWire{"full": {}}, pending); diff != "" {
		t.Errorf("pendingEdits (-want +got):\n%s", diff)
	}
}

func TestListFactories_AsksGitHubNothingForAFolderSavedDefinition(t *testing.T) {
	t.Parallel()

	// Given a session, the full example in a folder outside any git work tree and a GitHub with an open edit PR for full
	dir := copyFullExample(t)
	fake := &factoryGitHub{}
	fake.add(4, "factory-edit/full-1", "open")
	gh := httptest.NewServer(fake)
	t.Cleanup(gh.Close)
	client := &github.Client{BaseURL: gh.URL, HTTP: gh.Client(), Tokens: factoryToken("t1")}
	def, err := definition.Read(dir)
	if err != nil {
		t.Fatalf("read definition: %v", err)
	}
	workItems := testWorkItems
	workItems.Definition = definition.Fixed(def)
	workItems.Editor = factoryedit.New(dir, testWorkItems.Repos, nil, nil, t.TempDir(), client)
	f := newServerWith(t, workItems)

	// When listing the factories
	pending := pendingEditsByKey(t, f)

	// Then full has an empty pendingEdits and GitHub receives no request
	if diff := cmp.Diff(map[string][]pendingEditWire{"full": {}}, pending); diff != "" {
		t.Errorf("pendingEdits (-want +got):\n%s", diff)
	}
	if len(fake.calls) != 0 {
		t.Errorf("GitHub calls = %v, want none", fake.calls)
	}
}
