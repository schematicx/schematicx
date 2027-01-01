package factoryedit_test

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factoryedit"
	"github.com/schematicx/schematicx/internal/github"
)

func openPull(number int, head string) string {
	return `{"number":` + strconv.Itoa(number) + `,"html_url":"https://github.com/acme/factory/pull/` + strconv.Itoa(number) +
		`","head":{"ref":"` + head + `"}}`
}

func TestPendingEdits_ListsEachKeysOwnOpenEditPullRequestsByNumber(t *testing.T) {
	// Given a definition clone whose repo has open edit PRs #12 and #11 for a and #13 for a-b
	d := newDefinitionClone(t)
	d.github.open = "[" + openPull(12, "factory-edit/a-2") + "," + openPull(13, "factory-edit/a-b-1") + "," +
		openPull(11, "factory-edit/a-1") + "]"

	// When listing the pending edits
	pending, err := d.editor.PendingEdits(t.Context())
	// Then a lists #11 then #12 and a-b lists only #13
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]factoryedit.PendingEdit{
		"a": {
			{PullRequest: 11, URL: "https://github.com/acme/factory/pull/11"},
			{PullRequest: 12, URL: "https://github.com/acme/factory/pull/12"},
		},
		"a-b": {{PullRequest: 13, URL: "https://github.com/acme/factory/pull/13"}},
	}
	if diff := cmp.Diff(want, pending); diff != "" {
		t.Errorf("pending edits (-want +got):\n%s", diff)
	}
}

func TestPendingEdits_IgnoresBranchesThatAreNotFactoryEditKeyNumber(t *testing.T) {
	// Given a definition clone whose repo has open PRs from branches of other shapes
	d := newDefinitionClone(t)
	d.github.open = "[" + openPull(1, "factory-edit/a-x") + "," + openPull(2, "factory-edit/a") + "," +
		openPull(3, "factory-edit/-1") + "," + openPull(4, "feature/a-1") + "]"

	// When listing the pending edits
	pending, err := d.editor.PendingEdits(t.Context())
	// Then none is listed
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Errorf("pending edits = %v, want none", pending)
	}
}

func TestPendingEdits_IsEmptyWithoutAGitHubCallForAFolderSavedDefinition(t *testing.T) {
	// Given a definition folder outside any git work tree and a GitHub with an open edit PR for full
	parent := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(parent))
	dir := filepath.Join(parent, "definition")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "..", "examples", "full"))); err != nil {
		t.Fatalf("copy examples/full: %v", err)
	}
	fake := &fakeGitHub{open: "[" + openPull(1, "factory-edit/full-1") + "]"}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: token("t1")}
	editor := factoryedit.New(dir, nil, nil, nil, nil, nil, t.TempDir(), client)

	// When listing the pending edits
	pending, err := editor.PendingEdits(t.Context())
	// Then none is listed and GitHub is not called
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Errorf("pending edits = %v, want none", pending)
	}
	if len(fake.calls) != 0 {
		t.Errorf("GitHub calls = %v, want none", fake.calls)
	}
}
