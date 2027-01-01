package definition_test

import (
	"bytes"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/definition"
)

// minimalCopy is a copy of the minimal example in a temporary folder, with its station file's path.
func minimalCopy(t *testing.T) (dir, station string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "..", "examples", "minimal"))); err != nil {
		t.Fatal(err)
	}
	return dir, filepath.Join(dir, "factories", "minimal", "stations", "answer.md")
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func holder(t *testing.T, dir string, logs *bytes.Buffer) *definition.Holder {
	t.Helper()
	h, err := definition.NewHolder(dir, nil, nil, nil, nil, nil, slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatalf("NewHolder: %v", err)
	}
	return h
}

func answerPrompt(h *definition.Holder) string {
	return h.Current().Factories[0].Stations[0].Prompt
}

func TestNewHolder_RefusesAFolderWithProblems(t *testing.T) {
	// Given the minimal example whose station goes next to a station that does not exist
	dir, station := minimalCopy(t)
	write(t, station, "---\nstarts_on: { label: ready }\nnext: missing\n---\nAnswer.\n")

	// When holding it
	_, err := definition.NewHolder(dir, nil, nil, nil, nil, nil, slog.New(slog.DiscardHandler))

	// Then it is refused naming the missing station
	if err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("err = %v, want a problem naming missing", err)
	}
}

func TestHolderReloadIfChanged_TakesAChangedFile(t *testing.T) {
	// Given a holder of the minimal example
	dir, station := minimalCopy(t)
	h := holder(t, dir, &bytes.Buffer{})

	// When its station file is changed and the holder reloads if changed
	write(t, station, "---\nstarts_on: { label: ready }\nnext: end\n---\nAnswer briefly.\n")
	h.ReloadIfChanged()

	// Then the holder holds the new prompt
	if got := answerPrompt(h); got != "Answer briefly.\n" {
		t.Errorf("prompt = %q, want the changed one", got)
	}
}

func TestHolderReloadIfChanged_TakesAChangedFileBehindALinkedFolder(t *testing.T) {
	// Given a holder of a path that is a symbolic link to a copy of the minimal example
	target, station := minimalCopy(t)
	link := filepath.Join(t.TempDir(), "definition")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	h := holder(t, link, &bytes.Buffer{})

	// When the station file in the linked folder is changed and the holder reloads if changed
	write(t, station, "---\nstarts_on: { label: ready }\nnext: end\n---\nAnswer briefly.\n")
	h.ReloadIfChanged()

	// Then the holder holds the new prompt
	if got := answerPrompt(h); got != "Answer briefly.\n" {
		t.Errorf("prompt = %q, want the changed one", got)
	}
}

func TestHolderReloadIfChanged_KeepsTheLastGoodDefinitionAndLogsTheProblems(t *testing.T) {
	// Given a holder of the minimal example
	dir, station := minimalCopy(t)
	var logs bytes.Buffer
	h := holder(t, dir, &logs)

	// When its station is changed to go next to a missing station and the holder reloads if changed
	write(t, station, "---\nstarts_on: { label: ready }\nnext: missing\n---\nAnswer briefly.\n")
	h.ReloadIfChanged()

	// Then it keeps the example's prompt and logs that the definition was not reloaded, with the problem
	if got := answerPrompt(h); got != "Read the issue and answer it in a short summary.\n" {
		t.Errorf("prompt = %q, want the example's", got)
	}
	if want := "definition " + dir + " not reloaded:"; !strings.Contains(logs.String(), want) ||
		!strings.Contains(logs.String(), "missing") {
		t.Errorf("logs = %q, want %q with the problem", logs.String(), want)
	}
}

func TestHolderReloadIfChanged_DoesNotReadAnUnchangedFolder(t *testing.T) {
	// Given a holder of a folder whose station has since gone missing next, and one reload that logged it
	dir, station := minimalCopy(t)
	var logs bytes.Buffer
	h := holder(t, dir, &logs)
	write(t, station, "---\nstarts_on: { label: ready }\nnext: missing\n---\nAnswer.\n")
	h.ReloadIfChanged()
	logged := logs.Len()

	// When it reloads if changed again with nothing changed
	h.ReloadIfChanged()

	// Then nothing more is logged
	if logs.Len() != logged {
		t.Errorf("logs grew to %q, want no new line", logs.String())
	}
}

func TestHolderReload_ReadsTheFolderEvenWhenItsFingerprintIsUnchanged(t *testing.T) {
	// Given a holder of a folder whose station has since gone missing next, and one reload that logged it
	dir, station := minimalCopy(t)
	var logs bytes.Buffer
	h := holder(t, dir, &logs)
	write(t, station, "---\nstarts_on: { label: ready }\nnext: missing\n---\nAnswer.\n")
	h.ReloadIfChanged()
	logged := logs.Len()

	// When it is forced to reload with nothing changed
	h.Reload()

	// Then it reads the folder again and logs the problem again
	if !strings.Contains(logs.String()[logged:], "not reloaded:") {
		t.Errorf("logs = %q, want a second not reloaded line", logs.String())
	}
}

func TestFingerprint_ChangesWhenAFileIsAdded(t *testing.T) {
	// Given the fingerprint of a copy of the minimal example
	dir, _ := minimalCopy(t)
	before, err := definition.Fingerprint(dir)
	if err != nil {
		t.Fatal(err)
	}

	// When a file is added
	write(t, filepath.Join(dir, "factories", "minimal", "stations", "check.md"), "x")
	after, err := definition.Fingerprint(dir)
	if err != nil {
		t.Fatal(err)
	}

	// Then the fingerprint differs
	if before == after {
		t.Error("fingerprint unchanged after adding a file")
	}
}

func TestFingerprint_ChangesWhenTheLinkPointsToAnotherFolderWithTheSameFiles(t *testing.T) {
	// Given a link to one of two copies of the minimal example whose files have the same sizes and times
	first, _ := minimalCopy(t)
	second, _ := minimalCopy(t)
	when := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for _, dir := range []string{first, second} {
		if err := filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return os.Chtimes(path, when, when)
		}); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(t.TempDir(), "definition")
	if err := os.Symlink(first, link); err != nil {
		t.Fatal(err)
	}
	before, err := definition.Fingerprint(link)
	if err != nil {
		t.Fatal(err)
	}

	// When the link is made to point to the other copy
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(second, link); err != nil {
		t.Fatal(err)
	}
	after, err := definition.Fingerprint(link)
	if err != nil {
		t.Fatal(err)
	}

	// Then the fingerprint differs
	if before == after {
		t.Error("fingerprint unchanged after the link points to another folder")
	}
}

func TestHolder_IsSafeToReadWhileReloading(t *testing.T) {
	// Given a holder of the minimal example
	dir, _ := minimalCopy(t)
	h := holder(t, dir, &bytes.Buffer{})

	// When it reloads while other goroutines read it
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 20 {
				_ = answerPrompt(h)
			}
		})
	}
	for range 5 {
		h.Reload()
	}
	wg.Wait()

	// Then it still holds the example's station
	if got := answerPrompt(h); got != "Read the issue and answer it in a short summary.\n" {
		t.Errorf("prompt = %q, want the example's", got)
	}
}

const vegaStation = "---\nstarts_on: { label: ready }\nnext: end\nposts_as: vega\n---\nAnswer briefly.\n"

func TestNewHolder_RefusesAPostsAsNamingAnIdentityConfigDoesNotHave(t *testing.T) {
	// Given the minimal example whose station posts as vega, while config names only altair
	dir, station := minimalCopy(t)
	write(t, station, vegaStation)

	// When holding it
	_, err := definition.NewHolder(dir, nil, []string{"altair"}, nil, nil, nil, slog.New(slog.DiscardHandler))

	// Then it is refused naming the station and the identity
	if err == nil || !strings.Contains(err.Error(), "answer") || !strings.Contains(err.Error(), "vega") {
		t.Fatalf("err = %v, want a problem naming answer and vega", err)
	}
}

func TestNewHolder_TakesAPostsAsNamingAnIdentityConfigHas(t *testing.T) {
	// Given the minimal example whose station posts as vega, which config names
	dir, station := minimalCopy(t)
	write(t, station, vegaStation)

	// When holding it
	h, err := definition.NewHolder(dir, nil, []string{"vega"}, nil, nil, nil, slog.New(slog.DiscardHandler))
	// Then it holds the station posting as vega
	if err != nil {
		t.Fatalf("NewHolder: %v", err)
	}
	if got := h.Current().Factories[0].Stations[0].PostsAs; got != "vega" {
		t.Errorf("posts_as = %q, want vega", got)
	}
}

func TestHolderReload_KeepsTheLastGoodDefinitionWhenAPostsAsNamesAnUnknownIdentity(t *testing.T) {
	// Given a holder of the minimal example, with config naming only altair
	dir, station := minimalCopy(t)
	var logs bytes.Buffer
	h, err := definition.NewHolder(dir, nil, []string{"altair"}, nil, nil, nil, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("NewHolder: %v", err)
	}

	// When its station is changed to post as vega and the holder reloads
	write(t, station, vegaStation)
	h.Reload()

	// Then it keeps the example's prompt and logs the problem naming the station and the identity
	if got := answerPrompt(h); got != "Read the issue and answer it in a short summary.\n" {
		t.Errorf("prompt = %q, want the example's", got)
	}
	if !strings.Contains(logs.String(), "not reloaded:") || !strings.Contains(logs.String(), "station answer") ||
		!strings.Contains(logs.String(), "vega") {
		t.Errorf("logs = %q, want a not reloaded line naming station answer and vega", logs.String())
	}
}

const awsStation = "---\nstarts_on: { label: ready }\ntools: [aws/describe_services]\nnext: end\n---\nAnswer briefly.\n"

func TestNewHolder_RefusesAToolOfAnMCPServerConfigDoesNotName(t *testing.T) {
	// Given the minimal example whose station uses a tool of aws, while config names only sentry
	dir, station := minimalCopy(t)
	write(t, station, awsStation)

	// When holding it
	_, err := definition.NewHolder(dir, nil, nil, nil, []string{"sentry"}, nil, slog.New(slog.DiscardHandler))

	// Then it is refused naming the station and the server
	if err == nil || !strings.Contains(err.Error(), "station answer") || !strings.Contains(err.Error(), "MCP server aws") {
		t.Fatalf("err = %v, want a problem naming station answer and MCP server aws", err)
	}
}

func TestHolderReload_KeepsTheLastGoodDefinitionWhenAToolNamesAnUnknownMCPServer(t *testing.T) {
	// Given a holder of the minimal example, with config naming only sentry
	dir, station := minimalCopy(t)
	var logs bytes.Buffer
	h, err := definition.NewHolder(dir, nil, nil, nil, []string{"sentry"}, nil, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("NewHolder: %v", err)
	}

	// When its station is changed to use a tool of aws and the holder reloads
	write(t, station, awsStation)
	h.Reload()

	// Then it keeps the example's prompt and logs the problem naming the server
	if got := answerPrompt(h); got != "Read the issue and answer it in a short summary.\n" {
		t.Errorf("prompt = %q, want the example's", got)
	}
	if !strings.Contains(logs.String(), "not reloaded:") || !strings.Contains(logs.String(), "MCP server aws") {
		t.Errorf("logs = %q, want a not reloaded line naming MCP server aws", logs.String())
	}
}

func TestHolderSetMCPServers_TakesADefinitionRefusedForAnUnknownServerOnceConfigNamesIt(t *testing.T) {
	// Given a holder of the minimal example with config naming only sentry, whose station was changed to use a tool of
	// aws and refused on the next pass
	dir, station := minimalCopy(t)
	h, err := definition.NewHolder(dir, nil, nil, nil, []string{"sentry"}, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewHolder: %v", err)
	}
	write(t, station, awsStation)
	h.ReloadIfChanged()
	if got := answerPrompt(h); got != "Read the issue and answer it in a short summary.\n" {
		t.Fatalf("prompt = %q, want the example's while aws is unknown", got)
	}

	// When config's MCP server names become sentry and aws, with the folder unchanged since
	h.SetMCPServers([]string{"sentry", "aws"})

	// Then the holder takes the station that uses aws
	if got := answerPrompt(h); got != "Answer briefly.\n" {
		t.Errorf("prompt = %q, want the changed station's", got)
	}
}

func TestNewHolder_RefusesAJiraStatusForAStationNoFactoryHas(t *testing.T) {
	// Given the minimal example, whose only station is answer, and a Jira project naming a status for review
	dir, _ := minimalCopy(t)

	// When holding it
	_, err := definition.NewHolder(dir, nil, nil, nil, nil, map[string][]string{"ABC": {"review"}},
		slog.New(slog.DiscardHandler))

	// Then it is refused naming the project and the station
	if err == nil || !strings.Contains(err.Error(), "project ABC names station review") {
		t.Fatalf("err = %v, want a problem naming project ABC and station review", err)
	}
}

func TestHolderReload_KeepsTheLastGoodDefinitionWhenAStationAJiraStatusNamesIsRenamed(t *testing.T) {
	// Given a holder of the minimal example, with a Jira project naming a status for its station answer
	dir, station := minimalCopy(t)
	var logs bytes.Buffer
	h, err := definition.NewHolder(dir, nil, nil, nil, nil, map[string][]string{"ABC": {"answer"}},
		slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("NewHolder: %v", err)
	}

	// When answer is renamed to reply and the holder reloads
	if err := os.Rename(station, filepath.Join(filepath.Dir(station), "reply.md")); err != nil {
		t.Fatal(err)
	}
	h.Reload()

	// Then it keeps the station answer and logs the problem naming it
	if got := h.Current().Factories[0].Stations[0].Name; got != "answer" {
		t.Errorf("station = %q, want answer", got)
	}
	if !strings.Contains(logs.String(), "not reloaded:") || !strings.Contains(logs.String(), "names station answer") {
		t.Errorf("logs = %q, want a not reloaded line naming station answer", logs.String())
	}
}
