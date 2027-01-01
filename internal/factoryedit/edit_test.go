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
	editor := factoryedit.New(dir, nil, nil, nil, nil, nil, t.TempDir(), nil)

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
	editor := factoryedit.New(filepath.Join(t.TempDir(), "missing"), nil, nil, nil, nil, nil, t.TempDir(), nil)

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
	editor := factoryedit.New(dir, []string{"acme/widgets", "acme/gadgets"}, nil, nil, nil, nil, t.TempDir(), nil)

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
	editor := factoryedit.New(dir, []string{"acme/widgets", "acme/gadgets"}, nil, nil, nil, nil, t.TempDir(), nil)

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
	editor := factoryedit.New(dir, []string{"acme/widgets", "acme/gadgets"}, nil, nil, []string{"aws"}, nil, t.TempDir(), nil)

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
	editor := factoryedit.New(dir, []string{"acme/widgets", "acme/gadgets"}, nil, nil, []string{"aws"}, nil, t.TempDir(), nil)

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

// renameBuild is an edit of the full example in dir that renames its station build to make where the others name it too.
func renameBuild(t *testing.T, dir, content string) factoryedit.Edit {
	t.Helper()
	stations := "factories/full/stations/"
	edit := factoryedit.Edit{
		Changes: []factoryedit.FileChange{{Path: stations + "make.md", Content: content}},
		Deletes: []string{buildPath},
	}
	for _, name := range []string{"triage.md", "review.md", "merge.md"} {
		raw, err := os.ReadFile(filepath.Join(dir, stations, name))
		if err != nil {
			t.Fatal(err)
		}
		edit.Changes = append(edit.Changes, factoryedit.FileChange{
			Path: stations + name, Content: strings.ReplaceAll(string(raw), ": build", ": make"),
		})
	}
	return edit
}

func TestCheck_RefusesRenamingAStationAJiraStatusNames(t *testing.T) {
	// Given the full example and a Jira project naming a status for its station build
	dir, content := fullExampleWithPriority(t)
	editor := factoryedit.New(dir, []string{"acme/widgets", "acme/gadgets"}, nil, nil, nil,
		map[string][]string{"ABC": {"build"}}, t.TempDir(), nil)

	// When checking an edit that renames build to make, in every file naming it
	problems, err := editor.Check("full", renameBuild(t, dir, content))
	// Then it is answered with one problem naming the project and the station
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(problems) != 1 || !strings.Contains(problems[0].Message, "project ABC names station build") {
		t.Errorf("problems = %+v, want one naming project ABC and station build", problems)
	}
}

// readOnly makes folder read-only until the test ends; a test using it does not run as root, who writes there anyway.
func readOnly(t *testing.T, folder string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only folder")
	}
	if err := os.Chmod(folder, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(folder, 0o755) })
}

// tempFiles are the names of the temporary and backup files a save makes under dir.
func tempFiles(t *testing.T, dir string) []string {
	t.Helper()
	var temps []string
	err := filepath.WalkDir(dir, func(path string, _ os.DirEntry, err error) error {
		if err == nil && (strings.HasSuffix(path, ".tmp") || strings.HasSuffix(path, ".bak")) {
			temps = append(temps, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return temps
}

func readFile(t *testing.T, dir, path string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestSave_LeavesTheFirstFileAsItWasWhenTheSecondCannotBeWritten(t *testing.T) {
	// Given the full example whose factory folder is read-only while its stations folder is not
	dir, content := fullExampleWithPriority(t)
	editor := factoryedit.New(dir, []string{"acme/widgets", "acme/gadgets"}, nil, nil, nil, nil, t.TempDir(), nil)
	readOnly(t, filepath.Join(dir, "factories", "full"))

	// When saving an edit of build.md and then of pr-summary.md in the factory folder
	_, err := editor.Save("full", factoryedit.Edit{Changes: []factoryedit.FileChange{
		{Path: buildPath, Content: strings.Replace(content, "time_limit: 2h", "time_limit: 3h", 1)},
		{Path: "factories/full/pr-summary.md", Content: "Sum it up.\n"},
	}}, nil)

	// Then it answers a WriteError naming pr-summary.md, build.md is as it was and no temporary file is left
	var writeErr *factoryedit.WriteError
	if !errors.As(err, &writeErr) || writeErr.Path != "factories/full/pr-summary.md" {
		t.Errorf("Save = %v, want a WriteError naming factories/full/pr-summary.md", err)
	}
	if readFile(t, dir, buildPath) != content {
		t.Errorf("build.md changed, want it as it was")
	}
	if temps := tempFiles(t, dir); len(temps) != 0 {
		t.Errorf("temporary files left: %v", temps)
	}
}

func TestSave_LeavesTheChangedFileAndTheFileToDeleteAsTheyWereWhenTheDeleteFails(t *testing.T) {
	// Given the full example with an extra station nothing leads to, in a stations folder that is read-only
	dir, _ := fullExampleWithPriority(t)
	extra := "factories/full/stations/extra.md"
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(extra)), []byte("---\nnext: end\n---\nE.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	summary := readFile(t, dir, "factories/full/pr-summary.md")
	editor := factoryedit.New(dir, []string{"acme/widgets", "acme/gadgets"}, nil, nil, nil, nil, t.TempDir(), nil)
	readOnly(t, filepath.Join(dir, "factories", "full", "stations"))

	// When saving an edit that changes pr-summary.md and deletes the extra station
	_, err := editor.Save("full", factoryedit.Edit{
		Changes: []factoryedit.FileChange{{Path: "factories/full/pr-summary.md", Content: "Sum it up.\n"}},
		Deletes: []string{extra},
	}, nil)

	// Then it answers a WriteError naming the extra station, pr-summary.md is as it was and the extra station is there
	var writeErr *factoryedit.WriteError
	if !errors.As(err, &writeErr) || writeErr.Path != extra {
		t.Errorf("Save = %v, want a WriteError naming %s", err, extra)
	}
	if got := readFile(t, dir, "factories/full/pr-summary.md"); got != summary {
		t.Errorf("pr-summary.md = %q, want it unchanged", got)
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(extra))); err != nil {
		t.Errorf("the extra station: %v, want it still there", err)
	}
	if temps := tempFiles(t, dir); len(temps) != 0 {
		t.Errorf("temporary files left: %v", temps)
	}
}
