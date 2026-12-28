package factoryedit_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factoryedit"
)

func TestCheck_RefusesAKeyThatLeavesTheFactoriesFolderAsAnUnknownFactory(t *testing.T) {
	// Given a definition folder with a factories folder, and beside it a folder x shaped like a factory
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "factories"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "x", "stations"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x", "stations", "build.md"), []byte("---\n---\nB.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	editor := factoryedit.New(dir, nil, nil, nil, nil, t.TempDir(), nil)

	// When checking an edit of the key ../x
	_, err := editor.Check("../x", factoryedit.Edit{Deletes: []string{"factories/../x/stations/build.md"}})

	// Then it is refused as an unknown factory
	var refusal *factoryedit.RefusalError
	want := "unknown factory '../x': the definition folder has no factories/../x"
	if !errors.As(err, &refusal) || refusal.Kind != factoryedit.RefusedUnknownFactory || refusal.Message != want {
		t.Errorf("Check = %v, want a RefusedUnknownFactory refusal %q", err, want)
	}
}

func TestCheck_RefusesAKeyThatLeavesTheFactoriesFolderBeforeOpeningTheDefinitionFolder(t *testing.T) {
	// Given an editor whose definition folder does not exist, so any file lookup would fail
	editor := factoryedit.New(filepath.Join(t.TempDir(), "missing"), nil, nil, nil, nil, t.TempDir(), nil)

	// When checking an edit of the key ../x
	_, err := editor.Check("../x", factoryedit.Edit{Deletes: []string{"factories/../x/stations/build.md"}})

	// Then it is refused as an unknown factory rather than failing on the missing folder
	var refusal *factoryedit.RefusalError
	if !errors.As(err, &refusal) || refusal.Kind != factoryedit.RefusedUnknownFactory {
		t.Errorf("Check = %v, want a RefusedUnknownFactory refusal", err)
	}
}

// fullExampleWithPriority copies examples/full and gives its build station priority: 10, answering the folder and
// build.md's content.
func fullExampleWithPriority(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "..", "examples", "full"))); err != nil {
		t.Fatalf("copy examples/full: %v", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	raw, err := root.ReadFile(buildPath)
	if err != nil {
		t.Fatal(err)
	}
	content := strings.Replace(string(raw), "---\n", "---\npriority: 10\n", 1)
	if err := root.WriteFile(buildPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, content
}

func TestSave_KeepsAStationsPriorityWhenAnotherFieldChanges(t *testing.T) {
	// Given a definition whose build station has priority: 10
	dir, content := fullExampleWithPriority(t)
	editor := factoryedit.New(dir, []string{"acme/widgets", "acme/gadgets"}, nil, nil, nil, t.TempDir(), nil)

	// When saving an edit of build that changes its time limit and keeps the rest of its front matter
	edited := strings.Replace(content, "time_limit: 2h", "time_limit: 3h", 1)
	problems, err := editor.Save("full", factoryedit.Edit{Changes: []factoryedit.FileChange{{Path: buildPath, Content: edited}}}, nil)
	if err != nil || len(problems) > 0 {
		t.Fatalf("Save = %v, %v, want no problems", problems, err)
	}

	// Then the written file still has priority: 10 and the definition reads it as Priority 10
	raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(buildPath)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "\npriority: 10\n") {
		t.Errorf("build.md = %q, want it to hold priority: 10", raw)
	}
	def, err := definition.Read(dir)
	if err != nil {
		t.Fatalf("read the saved definition: %v", err)
	}
	priority := -1
	for _, s := range def.Factories[0].Stations {
		if s.Name == "build" {
			priority = s.Priority
		}
	}
	if priority != 10 {
		t.Errorf("build's Priority = %d, want 10", priority)
	}
}

func TestSave_RefusesANegativePriorityWithAProblemNamingTheStationAndKey(t *testing.T) {
	// Given a definition whose build station has priority: 10
	dir, content := fullExampleWithPriority(t)
	editor := factoryedit.New(dir, []string{"acme/widgets", "acme/gadgets"}, nil, nil, nil, t.TempDir(), nil)

	// When saving an edit of build that sets its priority to -1
	edited := strings.Replace(content, "priority: 10", "priority: -1", 1)
	problems, err := editor.Save("full", factoryedit.Edit{Changes: []factoryedit.FileChange{{Path: buildPath, Content: edited}}}, nil)
	// Then it is answered with one problem naming build and priority, and the file keeps priority: 10
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	var found []factoryedit.EditProblem
	for _, p := range problems {
		if p.Station == "build" && p.Key == "priority" {
			found = append(found, p)
		}
	}
	if len(found) != 1 || len(problems) != 1 {
		t.Errorf("problems = %+v, want one problem of station build and key priority", problems)
	}
	raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(buildPath)))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != content {
		t.Errorf("build.md = %q, want it unchanged", raw)
	}
}

func TestCheck_TakesAToolOfAnMCPServerOnceItsNameIsSet(t *testing.T) {
	// Given the full example and an editor whose config named only the MCP server aws
	dir, content := fullExampleWithPriority(t)
	editor := factoryedit.New(dir, []string{"acme/widgets", "acme/gadgets"}, nil, nil, []string{"aws"}, t.TempDir(), nil)

	// When its MCP server names become aws and sentry and an edit of build that adds every tool of sentry is checked
	editor.SetMCPServers([]string{"aws", "sentry"})
	edited := strings.Replace(content, "tools: [", "tools: [sentry/*, ", 1)
	problems, err := editor.Check("full", factoryedit.Edit{Changes: []factoryedit.FileChange{{Path: buildPath, Content: edited}}})
	// Then it has no problems
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(problems) != 0 {
		t.Errorf("problems = %+v, want none", problems)
	}
}

func TestCheck_RefusesAStationUsingAToolOfAnMCPServerConfigDoesNotName(t *testing.T) {
	// Given the full example and config naming only the MCP server aws
	dir, content := fullExampleWithPriority(t)
	editor := factoryedit.New(dir, []string{"acme/widgets", "acme/gadgets"}, nil, nil, []string{"aws"}, t.TempDir(), nil)

	// When checking an edit of build that adds every tool of sentry
	edited := strings.Replace(content, "tools: [", "tools: [sentry/*, ", 1)
	problems, err := editor.Check("full", factoryedit.Edit{Changes: []factoryedit.FileChange{{Path: buildPath, Content: edited}}})
	// Then it is answered with one problem of build under tools naming sentry
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(problems) != 1 || problems[0].Station != "build" || problems[0].Key != "tools" ||
		!strings.Contains(problems[0].Message, "MCP server sentry") {
		t.Errorf("problems = %+v, want one problem of build under tools naming MCP server sentry", problems)
	}
}
