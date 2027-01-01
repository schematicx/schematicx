package httpapi_test

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factoryedit"
)

type stationFileWire struct {
	Name        string          `json:"name"`
	Path        string          `json:"path"`
	FrontMatter json.RawMessage `json:"frontMatter"`
	Prompt      string          `json:"prompt"`
	Raw         string          `json:"raw"`
}

type brokenStationWire struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Raw     string `json:"raw"`
	Problem string `json:"problem"`
}

type factoryStationsResponse struct {
	Stations []stationFileWire   `json:"stations"`
	Broken   []brokenStationWire `json:"broken"`
	SaveBy   string              `json:"saveBy"`
	Model    string              `json:"model"`
}

// copyFullExample copies examples/full into a new folder and returns it, outside any git work tree above it.
func copyFullExample(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "definition")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "..", "examples", "full"))); err != nil {
		t.Fatalf("copy examples/full: %v", err)
	}
	return dir
}

func newStationsServer(t *testing.T, dir string) fixture {
	t.Helper()
	workItems := testWorkItems
	workItems.Editor = factoryedit.New(dir, nil, nil, nil, nil, nil, "", nil)
	// The full example as loaded; dir may hold files the loader refuses, which the editor still lists.
	def, err := definition.Read(filepath.Join("..", "..", "examples", "full"))
	if err != nil {
		t.Fatalf("read examples/full: %v", err)
	}
	workItems.Definition = definition.Fixed(def)
	return newServerWith(t, workItems)
}

func getStations(t *testing.T, f fixture, key string) factoryStationsResponse {
	t.Helper()
	code, body := getAuthed(t, f, "/api/factories/"+key+"/stations")
	if code != http.StatusOK {
		t.Fatalf("GET /api/factories/%s/stations = %d %q, want 200", key, code, body)
	}
	var got factoryStationsResponse
	decodeStrict(t, body, &got)
	return got
}

func findStation(t *testing.T, stations []stationFileWire, name string) stationFileWire {
	t.Helper()
	for _, s := range stations {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no station %s in %v", name, stations)
	return stationFileWire{}
}

func gitRepoWithOrigin(t *testing.T, dir, origin string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	for _, args := range [][]string{{"init", "--quiet"}, {"remote", "add", "origin", origin}} {
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func TestFactoryStations_ListsEveryStationFileInFileNameOrderWithItsPath(t *testing.T) {
	t.Parallel()

	// Given a session and a copy of the full example
	f := newStationsServer(t, copyFullExample(t))

	// When getting full's stations
	got := getStations(t, f, "full")

	// Then it answers its five station files by file name, each with its path in the definition folder
	var names, paths []string
	for _, s := range got.Stations {
		names = append(names, s.Name)
		paths = append(paths, s.Path)
	}
	wantNames := []string{"build", "implement", "merge", "review", "triage"}
	if diff := cmp.Diff(wantNames, names); diff != "" {
		t.Errorf("names (-want +got):\n%s", diff)
	}
	var wantPaths []string
	for _, n := range wantNames {
		wantPaths = append(wantPaths, "factories/full/stations/"+n+".md")
	}
	if diff := cmp.Diff(wantPaths, paths); diff != "" {
		t.Errorf("paths (-want +got):\n%s", diff)
	}
}

func TestFactoryStations_AnswersTheFileAsRawAndTheTextAfterTheFrontMatterAsPrompt(t *testing.T) {
	t.Parallel()

	// Given a session and a copy of the full example
	dir := copyFullExample(t)
	f := newStationsServer(t, dir)
	file, err := os.ReadFile(filepath.Join(dir, "factories", "full", "stations", "review.md"))
	if err != nil {
		t.Fatal(err)
	}

	// When getting full's stations
	review := findStation(t, getStations(t, f, "full").Stations, "review")

	// Then review's raw is the file's bytes and its prompt is what follows the closing --- line
	if review.Raw != string(file) {
		t.Errorf("raw = %q, want the file %q", review.Raw, file)
	}
	front := "---\ntools: [read_pr]\nprovider: codex\nmodel: gpt-6.3-astra\nmax_visits: 3\n" +
		"next: { pass: merge, changes: build }\n---\n"
	if !strings.HasPrefix(review.Prompt, "# Review\n") || front+review.Prompt != review.Raw {
		t.Errorf("prompt = %q, want the file after %q", review.Prompt, front)
	}
}

func TestFactoryStations_KeepsTheFrontMattersKeyOrderListsAndMaps(t *testing.T) {
	t.Parallel()

	// Given a session and a copy of the full example
	f := newStationsServer(t, copyFullExample(t))

	// When getting full's stations
	review := findStation(t, getStations(t, f, "full").Stations, "review")

	// Then review's front matter has the file's keys in order, tools as a list and next as a map
	want := `{"tools":["read_pr"],"provider":"codex","model":"gpt-6.3-astra","max_visits":3,` +
		`"next":{"pass":"merge","changes":"build"}}`
	if string(review.FrontMatter) != want {
		t.Errorf("frontMatter = %s, want %s", review.FrontMatter, want)
	}
}

func TestFactoryStations_AnswersOnlyTheNamedFactorysStations(t *testing.T) {
	t.Parallel()

	// Given a session and a copy of the full example with a second factory, assembly, holding one station
	dir := copyFullExample(t)
	stations := filepath.Join(dir, "factories", "assembly", "stations")
	if err := os.MkdirAll(stations, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stations, "fit.md"), []byte("---\nnext: end\n---\nFit.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := newStationsServer(t, dir)

	// When getting assembly's stations and full's
	assembly := getStations(t, f, "assembly")
	full := getStations(t, f, "full")

	// Then assembly answers only fit, and full does not have it
	want := []stationFileWire{{
		Name: "fit", Path: "factories/assembly/stations/fit.md", FrontMatter: json.RawMessage(`{"next":"end"}`),
		Prompt: "Fit.\n", Raw: "---\nnext: end\n---\nFit.\n",
	}}
	if diff := cmp.Diff(want, assembly.Stations); diff != "" {
		t.Errorf("assembly's stations (-want +got):\n%s", diff)
	}
	for _, s := range full.Stations {
		if s.Name == "fit" {
			t.Errorf("full answers assembly's station fit: %+v", s)
		}
	}
}

func TestFactoryStations_AnswersNotFoundForAnUnknownFactory(t *testing.T) {
	t.Parallel()

	// Given a session and a copy of the full example
	f := newStationsServer(t, copyFullExample(t))

	// When getting the stations of nope
	code, body := getAuthed(t, f, "/api/factories/nope/stations")

	// Then it answers 404 naming nope
	if code != http.StatusNotFound || body != `{"error":"no factory nope in the definition"}`+"\n" {
		t.Errorf("GET /api/factories/nope/stations = %d %q, want 404 naming nope", code, body)
	}
}

func TestFactoryStations_SavesByPullRequestOnlyInACloneOfAGitHubRepository(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		origin string
		want   string
	}{
		"outside git":       {"", "folder"},
		"origin on GitLab":  {"https://gitlab.com/acme/factory.git", "folder"},
		"origin over https": {"https://github.com/acme/factory.git", "pull_request"},
		"origin over ssh":   {"git@github.com:acme/factory.git", "pull_request"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given a session and a copy of the full example, in a git repository with origin when there is one
			dir := copyFullExample(t)
			if c.origin != "" {
				gitRepoWithOrigin(t, filepath.Dir(dir), c.origin)
			}
			f := newStationsServer(t, dir)

			// When getting full's stations
			got := getStations(t, f, "full")

			// Then saveBy follows the origin
			if got.SaveBy != c.want {
				t.Errorf("saveBy = %q, want %q", got.SaveBy, c.want)
			}
		})
	}
}

func TestFactoryStations_AnswersTheFactorysModel(t *testing.T) {
	t.Parallel()

	// Given a session and a copy of the full example, whose factory.yaml sets model claude-sonnet-5-5
	f := newStationsServer(t, copyFullExample(t))

	// When getting full's stations
	got := getStations(t, f, "full")

	// Then the answer carries the factory's model, the one a station without its own runs on
	if got.Model != "claude-sonnet-5-5" {
		t.Errorf("model = %q, want claude-sonnet-5-5", got.Model)
	}
}

func TestFactoryStations_AnswersTheReadableStationsAndEachBrokenFilesTextAndProblem(t *testing.T) {
	t.Parallel()

	// Given a copy of the full example with a station whose front matter never closes and one with invalid YAML
	dir := copyFullExample(t)
	stations := filepath.Join(dir, "factories", "full", "stations")
	unclosed := "---\nnext: end\nNo closing line.\n"
	badYAML := "---\nnext: [end\n---\nBad.\n"
	for name, text := range map[string]string{"aaa-unclosed.md": unclosed, "zzz-bad-yaml.md": badYAML} {
		if err := os.WriteFile(filepath.Join(stations, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f := newStationsServer(t, dir)

	// When getting full's stations
	got := getStations(t, f, "full")

	// Then the five readable stations are answered and both broken files with their text and a problem naming the fault
	var names []string
	for _, s := range got.Stations {
		names = append(names, s.Name)
	}
	if diff := cmp.Diff([]string{"build", "implement", "merge", "review", "triage"}, names); diff != "" {
		t.Errorf("stations (-want +got):\n%s", diff)
	}
	if len(got.Broken) != 2 {
		t.Fatalf("broken = %+v, want two files", got.Broken)
	}
	wantBroken := []brokenStationWire{
		{Name: "aaa-unclosed", Path: "factories/full/stations/aaa-unclosed.md", Raw: unclosed},
		{Name: "zzz-bad-yaml", Path: "factories/full/stations/zzz-bad-yaml.md", Raw: badYAML},
	}
	ignoreProblem := cmp.FilterPath(func(p cmp.Path) bool { return p.Last().String() == ".Problem" }, cmp.Ignore())
	if diff := cmp.Diff(wantBroken, got.Broken, ignoreProblem); diff != "" {
		t.Errorf("broken (-want +got):\n%s", diff)
	}
	if !strings.Contains(got.Broken[0].Problem, "no closing --- line") {
		t.Errorf("unclosed file's problem = %q, want it to name the missing closing line", got.Broken[0].Problem)
	}
	if !strings.Contains(got.Broken[1].Problem, "front matter: yaml:") {
		t.Errorf("bad YAML file's problem = %q, want it to name the YAML fault", got.Broken[1].Problem)
	}
}

func TestFactoryStations_AnswersAStationWhoseFrontMatterIsNullAsBroken(t *testing.T) {
	t.Parallel()

	// Given a copy of the full example with a station whose front matter is YAML null, which the loader refuses
	dir := copyFullExample(t)
	null := "---\nnull\n---\nNull.\n"
	if err := os.WriteFile(filepath.Join(dir, "factories", "full", "stations", "probe.md"), []byte(null), 0o600); err != nil {
		t.Fatal(err)
	}
	f := newStationsServer(t, dir)

	// When getting full's stations
	got := getStations(t, f, "full")

	// Then the file is answered as broken, not as a readable station
	if len(got.Broken) != 1 || got.Broken[0].Name != "probe" || got.Broken[0].Raw != null {
		t.Errorf("broken = %+v, want probe.md with its text", got.Broken)
	}
	for _, s := range got.Stations {
		if s.Name == "probe" {
			t.Errorf("stations hold probe, want it only among the broken files")
		}
	}
}

func TestFactoryStations_AnswersAnEmptyBrokenListWhenEveryFileIsReadable(t *testing.T) {
	t.Parallel()

	// Given a session and a copy of the full example
	f := newStationsServer(t, copyFullExample(t))

	// When getting full's stations
	code, body := getAuthed(t, f, "/api/factories/full/stations")

	// Then broken is an empty list
	if code != http.StatusOK || !strings.Contains(body, `"broken":[]`) {
		t.Errorf("GET /api/factories/full/stations = %d %q, want 200 with broken: []", code, body)
	}
}
