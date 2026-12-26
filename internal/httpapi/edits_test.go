package httpapi_test

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factoryedit"
)

const (
	triagePath = "factories/full/stations/triage.md"
	reviewPath = "factories/full/stations/review.md"
	buildPath  = "factories/full/stations/build.md"
	mergePath  = "factories/full/stations/merge.md"
)

type editProblemWire struct {
	File    string `json:"file"`
	Station string `json:"station,omitempty"`
	Key     string `json:"key,omitempty"`
	Message string `json:"message"`
}

type editResponse struct {
	Key      string            `json:"key"`
	Problems []editProblemWire `json:"problems"`
}

type fileChange struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

type editBody struct {
	Changes []fileChange `json:"changes"`
	Deletes []string     `json:"deletes"`
	DryRun  bool         `json:"dryRun,omitempty"`
}

type editFixture struct {
	fixture
	dir        string
	tempRoot   string
	definition *definition.Holder
}

// newEditServer serves a copy of examples/full, held by a definition holder, whose checks copy it under their own temp
// root.
func newEditServer(t *testing.T) editFixture {
	t.Helper()
	dir := copyFullExample(t)
	tempRoot := t.TempDir()
	holder, err := definition.NewHolder(dir, testWorkItems.Repos, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewHolder: %v", err)
	}
	workItems := testWorkItems
	workItems.Definition = holder
	workItems.Editor = factoryedit.New(dir, testWorkItems.Repos, nil, nil, tempRoot, nil)
	return editFixture{fixture: newServerWith(t, workItems), dir: dir, tempRoot: tempRoot, definition: holder}
}

func postEdit(t *testing.T, f editFixture, key, body string) (int, string) {
	t.Helper()
	path := "/api/factories/" + key + "/edits"
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.server.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	cookie := sessionCookie(t, f.server)
	req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	resp, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read POST %s: %v", path, err)
	}
	return resp.StatusCode, strings.TrimSpace(string(answer))
}

func editJSON(t *testing.T, body editBody) string {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func liveFile(t *testing.T, dir, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// filesUnder maps each file under dir, by its slash path from dir, to its bytes.
func filesUnder(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		files[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func assertNoTempCopy(t *testing.T, tempRoot string) {
	t.Helper()
	entries, err := os.ReadDir(tempRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) > 0 {
		t.Errorf("temp root holds %d entries after the check, want none: first is %s", len(entries), entries[0].Name())
	}
}

func TestEditFactory_AnswersTheLoadersProblemsWith422AndLeavesEveryDefinitionFileUnchanged(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, dir string) editBody
		want   []editProblemWire
	}{
		{
			name: "next to a missing station",
			change: func(t *testing.T, dir string) editBody {
				return editBody{Changes: []fileChange{{
					Path: triagePath, Content: "---\nstarts_on: { label: factory:ready }\nnext: nowhere\n---\nT.\n",
				}}}
			},
			want: []editProblemWire{{
				File: triagePath, Station: "triage", Key: "next", Message: "no station nowhere in factory full",
			}},
		},
		{
			name: "a codex station with Bash",
			change: func(t *testing.T, dir string) editBody {
				live := liveFile(t, dir, reviewPath)
				return editBody{Changes: []fileChange{{
					Path: reviewPath, Content: strings.Replace(live, "tools: [read_pr]", "tools: [read_pr, Bash]", 1),
				}}}
			},
			want: []editProblemWire{{
				File: mergePath, Station: "merge", Key: "next.merged.requires.passed",
				Message: "passed names review, which is not a review station: it lists read_pr and none of Edit, Write and Bash",
			}, {
				File: reviewPath, Station: "review", Key: "provider",
				Message: "provider codex runs read-only, so tools cannot list Bash",
			}},
		},
		{
			name: "a second station on the same starts_on label",
			change: func(t *testing.T, dir string) editBody {
				live := liveFile(t, dir, buildPath)
				return editBody{Changes: []fileChange{{
					Path:    buildPath,
					Content: strings.Replace(live, "next: review", "next: review\nstarts_on: { label: factory:ready }", 1),
				}}}
			},
			want: []editProblemWire{{
				File: triagePath, Station: "triage", Key: "starts_on.label",
				Message: "label factory:ready also starts station build",
			}},
		},
		{
			name: "role: review",
			change: func(t *testing.T, dir string) editBody {
				live := liveFile(t, dir, reviewPath)
				return editBody{Changes: []fileChange{{
					Path: reviewPath, Content: strings.Replace(live, "max_visits: 3", "max_visits: 3\nrole: review", 1),
				}}}
			},
			want: []editProblemWire{{File: reviewPath, Station: "review", Key: "role", Message: "unknown key"}},
		},
		{
			name: "a deleted station another next points to",
			change: func(t *testing.T, dir string) editBody {
				return editBody{Deletes: []string{mergePath}}
			},
			want: []editProblemWire{{
				File: reviewPath, Station: "review", Key: "next.pass", Message: "no station merge in factory full",
			}},
		},
		{
			name: "no starts_on left",
			change: func(t *testing.T, dir string) editBody {
				return editBody{Changes: []fileChange{{Path: triagePath, Content: "---\nnext: build\n---\nT.\n"}}}
			},
			want: []editProblemWire{{
				File: "factories/full/factory.yaml", Key: "starts_on",
				Message: "no station has starts_on, so nothing can start the factory",
			}},
		},
		{
			name: "front matter that never closes",
			change: func(t *testing.T, dir string) editBody {
				return editBody{Changes: []fileChange{{Path: triagePath, Content: "---\nnext: build\nT.\n"}}}
			},
			want: []editProblemWire{
				{File: triagePath, Station: "triage", Message: "front matter has no closing --- line"},
				{
					File: "factories/full/factory.yaml", Key: "starts_on",
					Message: "no station has starts_on, so nothing can start the factory",
				},
			},
		},
		{
			name: "a scheduled start in a repo that is not served",
			change: func(t *testing.T, dir string) editBody {
				return editBody{Changes: []fileChange{{
					Path:    triagePath,
					Content: "---\nstarts_on: { schedule: \"@hourly\", repos: [acme/elsewhere] }\nnext: build\n---\nT.\n",
				}}}
			},
			want: []editProblemWire{{
				File: triagePath, Station: "triage", Key: "starts_on.repos",
				Message: "repo acme/elsewhere is not served: add it to repos in config.yaml",
			}},
		},
		{
			name: "a posts_as naming an identity config.yaml does not name",
			change: func(t *testing.T, dir string) editBody {
				live := liveFile(t, dir, reviewPath)
				return editBody{Changes: []fileChange{{
					Path: reviewPath, Content: strings.Replace(live, "max_visits: 3", "max_visits: 3\nposts_as: vega", 1),
				}}}
			},
			want: []editProblemWire{{
				File: reviewPath, Station: "review", Key: "posts_as",
				Message: "station review of factory full posts as identity vega, which config.yaml does not name: " +
					"add it to identities in config.yaml",
			}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Given a session and a copy of the full example
			f := newEditServer(t)
			before := filesUnder(t, f.dir)
			body := c.change(t, f.dir)

			// When posting the edit, then the same edit as a dry run
			code, answer := postEdit(t, f, "full", editJSON(t, body))
			body.DryRun = true
			dryCode, dryAnswer := postEdit(t, f, "full", editJSON(t, body))

			// Then the edit answers 422 and the dry run 200, both with the loader's problems, and no file has changed
			want := editResponse{Key: "full", Problems: c.want}
			for _, got := range []struct {
				code, wantCode int
				answer         string
			}{{code, http.StatusUnprocessableEntity, answer}, {dryCode, http.StatusOK, dryAnswer}} {
				if got.code != got.wantCode {
					t.Fatalf("POST edits = %d %q, want %d", got.code, got.answer, got.wantCode)
				}
				var res editResponse
				decodeStrict(t, got.answer, &res)
				if diff := cmp.Diff(want, res); diff != "" {
					t.Errorf("POST edits with status %d (-want +got):\n%s", got.code, diff)
				}
			}
			if diff := cmp.Diff(before, filesUnder(t, f.dir)); diff != "" {
				t.Errorf("definition files (-before +after):\n%s", diff)
			}
		})
	}
}

func TestEditFactory_KeepsAProblemInAnotherFactorysFile(t *testing.T) {
	// Given a copy of the full example with a second factory, other, of letter G
	f := newEditServer(t)
	other := filepath.Join(f.dir, "factories", "other")
	if err := os.MkdirAll(filepath.Join(other, "stations"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"factory.yaml":     "name: Other\nletter: G\ncolor: red\n",
		"stations/only.md": "---\nstarts_on: { manual: true }\nnext: end\n---\nOnly.\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(other, filepath.FromSlash(name)), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	live := liveFile(t, f.dir, "factories/full/factory.yaml")

	// When dry-running an edit that gives full the letter G too
	code, answer := postEdit(t, f, "full", editJSON(t, editBody{DryRun: true, Changes: []fileChange{{
		Path: "factories/full/factory.yaml", Content: strings.Replace(live, "letter: F", "letter: G", 1),
	}}}))

	// Then it answers the clash in other's factory.yaml
	if code != http.StatusOK {
		t.Fatalf("POST edits = %d %q, want 200", code, answer)
	}
	var res editResponse
	decodeStrict(t, answer, &res)
	want := editResponse{Key: "full", Problems: []editProblemWire{{
		File: "factories/other/factory.yaml", Key: "letter", Message: "letter G is also used by factory full",
	}}}
	if diff := cmp.Diff(want, res); diff != "" {
		t.Errorf("POST edits (-want +got):\n%s", diff)
	}
}

func TestEditFactory_DryRunOfACleanEditAnswers200WithNoProblems(t *testing.T) {
	// Given a session and a copy of the full example
	f := newEditServer(t)

	// When dry-running an edit that changes triage's prompt
	code, answer := postEdit(t, f, "full", editJSON(t, editBody{DryRun: true, Changes: []fileChange{{
		Path: triagePath, Content: "---\nstarts_on: { label: factory:ready }\nnext: build\n---\nTriage it.\n",
	}}}))

	// Then it answers 200 with no problems
	if code != http.StatusOK || answer != `{"key":"full","problems":[]}` {
		t.Errorf("POST edits = %d %q, want 200 with no problems", code, answer)
	}
}

func TestEditFactory_DryRunAcceptsAFileNameHoldingTwoDots(t *testing.T) {
	// Given a session and a copy of the full example
	f := newEditServer(t)

	// When dry-running an edit that adds a file whose name holds ".." inside one segment
	code, answer := postEdit(t, f, "full", editJSON(t, editBody{DryRun: true, Changes: []fileChange{{
		Path: "factories/full/notes..txt", Content: "notes\n",
	}}}))

	// Then it answers 200 with no problems, since only a ".." segment leaves the folder
	if code != http.StatusOK || answer != `{"key":"full","problems":[]}` {
		t.Errorf("POST edits = %d %q, want 200 with no problems", code, answer)
	}
}

func TestEditFactory_LeavesNoTempCopyAfterACleanAProblemOrARefusedEdit(t *testing.T) {
	// Given a session and a copy of the full example
	f := newEditServer(t)

	// When checking a clean edit, one with a problem and a refused one
	codes := []int{}
	for _, body := range []editBody{
		{DryRun: true, Changes: []fileChange{{
			Path: triagePath, Content: "---\nstarts_on: { manual: true }\nnext: build\n---\nT.\n",
		}}},
		{Changes: []fileChange{{Path: triagePath, Content: "---\nnext: nowhere\n---\nT.\n"}}},
		{Deletes: []string{"factories/full/stations/ghost.md"}},
	} {
		code, _ := postEdit(t, f, "full", editJSON(t, body))
		codes = append(codes, code)
	}

	// Then each was answered and the temp root holds no copy
	if diff := cmp.Diff([]int{http.StatusOK, http.StatusUnprocessableEntity, http.StatusBadRequest}, codes); diff != "" {
		t.Errorf("statuses (-want +got):\n%s", diff)
	}
	assertNoTempCopy(t, f.tempRoot)
}

func TestEditFactory_RefusesABrokenRuleWithItsStatusAndText(t *testing.T) {
	cases := []struct {
		name     string
		key      string
		body     func(t *testing.T, dir string) editBody
		wantCode int
		wantText string
	}{
		{
			name:     "unknown factory",
			key:      "nope",
			body:     func(*testing.T, string) editBody { return editBody{Deletes: []string{triagePath}} },
			wantCode: http.StatusNotFound,
			wantText: "unknown factory 'nope': the definition folder has no factories/nope",
		},
		{
			name: "a path with ..",
			body: func(*testing.T, string) editBody {
				return editBody{Changes: []fileChange{{Path: "factories/full/../other/x.md", Content: "x"}}}
			},
			wantCode: http.StatusBadRequest, wantText: outsideFull("factories/full/../other/x.md"),
		},
		{
			name: "a path with .",
			body: func(*testing.T, string) editBody {
				return editBody{Changes: []fileChange{{Path: "factories/full/./x.md", Content: "x"}}}
			},
			wantCode: http.StatusBadRequest, wantText: outsideFull("factories/full/./x.md"),
		},
		{
			name: "a path with an empty segment",
			body: func(*testing.T, string) editBody {
				return editBody{Changes: []fileChange{{Path: "factories/full//x.md", Content: "x"}}}
			},
			wantCode: http.StatusBadRequest, wantText: outsideFull("factories/full//x.md"),
		},
		{
			name: "an absolute path",
			body: func(*testing.T, string) editBody {
				return editBody{Changes: []fileChange{{Path: "/factories/full/x.md", Content: "x"}}}
			},
			wantCode: http.StatusBadRequest, wantText: outsideFull("/factories/full/x.md"),
		},
		{
			name: "a path with a backslash",
			body: func(*testing.T, string) editBody {
				return editBody{Changes: []fileChange{{Path: `factories/full/stations\x.md`, Content: "x"}}}
			},
			wantCode: http.StatusBadRequest, wantText: outsideFull(`factories/full/stations\x.md`),
		},
		{
			name: "a path with a control character",
			body: func(*testing.T, string) editBody {
				return editBody{Deletes: []string{"factories/full/stations/tri\tage.md"}}
			},
			wantCode: http.StatusBadRequest, wantText: outsideFull("factories/full/stations/tri\tage.md"),
		},
		{
			name: "another factory's path",
			body: func(*testing.T, string) editBody {
				return editBody{Deletes: []string{"factories/other/stations/x.md"}}
			},
			wantCode: http.StatusBadRequest, wantText: outsideFull("factories/other/stations/x.md"),
		},
		{
			name: "a delete of a path that is not a live file",
			body: func(*testing.T, string) editBody {
				return editBody{Deletes: []string{"factories/full/stations/ghost.md"}}
			},
			wantCode: http.StatusBadRequest,
			wantText: "the path 'factories/full/stations/ghost.md' is not a file of the factory, so it cannot be deleted",
		},
		{
			name: "a delete of a name longer than the file name limit",
			body: func(*testing.T, string) editBody {
				return editBody{Deletes: []string{"factories/full/" + strings.Repeat("a", 256)}}
			},
			wantCode: http.StatusBadRequest,
			wantText: "the path 'factories/full/" + strings.Repeat("a", 256) + "' is not a file of the factory, so it cannot be deleted",
		},
		{
			name: "a delete of a link that loops to itself",
			body: func(t *testing.T, dir string) editBody {
				if err := os.Symlink("loop.md", filepath.Join(dir, "factories", "full", "stations", "loop.md")); err != nil {
					t.Fatal(err)
				}
				return editBody{Deletes: []string{"factories/full/stations/loop.md"}}
			},
			wantCode: http.StatusBadRequest,
			wantText: "the path 'factories/full/stations/loop.md' is not a file of the factory, so it cannot be deleted",
		},
		{
			name: "a change whose path is a folder",
			body: func(*testing.T, string) editBody {
				return editBody{Changes: []fileChange{{Path: "factories/full/stations", Content: "x"}}}
			},
			wantCode: http.StatusBadRequest,
			wantText: "the path 'factories/full/stations' is a folder, not a file",
		},
		{
			name: "unchanged files",
			body: func(t *testing.T, dir string) editBody {
				return editBody{Changes: []fileChange{{Path: triagePath, Content: liveFile(t, dir, triagePath)}}}
			},
			wantCode: http.StatusBadRequest,
			wantText: "the edit changes nothing: every file already matches factories/full/",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Given a session and a copy of the full example
			f := newEditServer(t)
			key := c.key
			if key == "" {
				key = "full"
			}

			// When posting the edit
			code, answer := postEdit(t, f, key, editJSON(t, c.body(t, f.dir)))

			// Then it answers the refusal's status and text, and made no temp copy
			var got struct {
				Error string `json:"error"`
			}
			decodeStrict(t, answer, &got)
			if code != c.wantCode || got.Error != c.wantText {
				t.Errorf("POST edits = %d %q, want %d %q", code, got.Error, c.wantCode, c.wantText)
			}
			assertNoTempCopy(t, f.tempRoot)
		})
	}
}

func TestEditFactory_AnswersBadRequestForAnUnknownFieldOrMalformedBody(t *testing.T) {
	for _, body := range []string{
		`{"changes":[],"deletes":["factories/full/stations/merge.md"],"save":true}`,
		`{"changes":[{"path":"factories/full/stations/merge.md","content":"x","mode":"0644"}]}`,
		`{"deletes":`,
		`{"deletes":[]} {}`,
	} {
		t.Run(body, func(t *testing.T) {
			// Given a session and a copy of the full example
			f := newEditServer(t)
			before := filesUnder(t, f.dir)

			// When posting the body
			code, answer := postEdit(t, f, "full", body)

			// Then it answers 400 and no file has changed
			if code != http.StatusBadRequest {
				t.Errorf("POST edits = %d %q, want 400", code, answer)
			}
			if diff := cmp.Diff(before, filesUnder(t, f.dir)); diff != "" {
				t.Errorf("definition files (-before +after):\n%s", diff)
			}
		})
	}
}

func TestEditFactory_AnswersBadRequestForABodyOverOneMegabyte(t *testing.T) {
	// Given a session and a copy of the full example
	f := newEditServer(t)

	// When posting an edit whose content is over 1 MB
	big := strings.Repeat("x", 1<<20)
	code, answer := postEdit(t, f, "full", editJSON(t, editBody{Changes: []fileChange{{Path: triagePath, Content: big}}}))

	// Then it answers 400
	if code != http.StatusBadRequest {
		t.Errorf("POST edits = %d %.80q, want 400", code, answer)
	}
}

// reviewPassesTo is where the held definition's review station goes on pass.
func reviewPassesTo(t *testing.T, f editFixture) string {
	t.Helper()
	for _, st := range f.definition.Current().Factories[0].Stations {
		if st.Name == "review" {
			return st.Next.Outcomes["pass"]
		}
	}
	t.Fatal("the held definition has no review station")
	return ""
}

func reviewPassingTo(t *testing.T, f editFixture, station string) string {
	t.Helper()
	return strings.Replace(liveFile(t, f.dir, reviewPath), "pass: merge", "pass: "+station, 1)
}

func TestEditFactory_SavesACleanEditIntoTheFolderAndReloadsTheDefinition(t *testing.T) {
	// Given a session and a copy of the full example held by the engine's definition holder
	f := newEditServer(t)
	review := reviewPassingTo(t, f, "probe")
	probe := "---\ntools: [read_pr]\nnext: end\n---\nProbe it.\n"

	// When posting a clean edit that sends review's pass to a new station probe
	code, answer := postEdit(t, f, "full", editJSON(t, editBody{Changes: []fileChange{
		{Path: reviewPath, Content: review},
		{Path: "factories/full/stations/probe.md", Content: probe},
	}}))

	// Then it answers 200 with no problems, both files hold the edit and the held definition passes review to probe
	if code != http.StatusOK || answer != `{"key":"full","problems":[]}` {
		t.Errorf("POST edits = %d %q, want 200 with no problems", code, answer)
	}
	if got := liveFile(t, f.dir, reviewPath); got != review {
		t.Errorf("review.md = %q, want the edit's content", got)
	}
	if got := liveFile(t, f.dir, "factories/full/stations/probe.md"); got != probe {
		t.Errorf("probe.md = %q, want the edit's content", got)
	}
	if got := reviewPassesTo(t, f); got != "probe" {
		t.Errorf("held review passes to %q, want probe", got)
	}
}

func TestEditFactory_SavesAFileWhoseNameTakesNearlyTheWholeNameLimit(t *testing.T) {
	// Given a session, and a path whose file name is 230 bytes, close to the usual limit of 255
	f := newEditServer(t)
	path := "factories/full/" + strings.Repeat("a", 226) + ".txt"

	// When saving an edit that adds that file
	code, answer := postEdit(t, f, "full", editJSON(t, editBody{Changes: []fileChange{{Path: path, Content: "notes\n"}}}))

	// Then it answers 200 with no problems and the file holds the edit
	if code != http.StatusOK || answer != `{"key":"full","problems":[]}` {
		t.Errorf("POST edits = %d %q, want 200 with no problems", code, answer)
	}
	if got := liveFile(t, f.dir, path); got != "notes\n" {
		t.Errorf("file = %q, want the edit's content", got)
	}
}

func TestEditFactory_SaveWritesThroughALinkThatStaysInTheFactory(t *testing.T) {
	// Given a session and a copy of the full example whose stations/alias.txt is a relative link to review.md
	f := newEditServer(t)
	link := filepath.Join(f.dir, "factories", "full", "stations", "alias.txt")
	if err := os.Symlink("review.md", link); err != nil {
		t.Fatal(err)
	}
	review := reviewPassingTo(t, f, "build")

	// When saving an edit of alias.txt that sends review's pass to build
	code, answer := postEdit(t, f, "full", editJSON(t, editBody{Changes: []fileChange{
		{Path: "factories/full/stations/alias.txt", Content: review},
	}}))

	// Then it answers 200, alias.txt is still the link and review.md holds the edit
	if code != http.StatusOK || answer != `{"key":"full","problems":[]}` {
		t.Errorf("POST edits = %d %q, want 200 with no problems", code, answer)
	}
	if target, err := os.Readlink(link); err != nil || target != "review.md" {
		t.Errorf("alias.txt links to %q (%v), want review.md", target, err)
	}
	if got := liveFile(t, f.dir, reviewPath); got != review {
		t.Errorf("review.md = %q, want the edit's content", got)
	}
}

func TestEditFactory_SaveChecksAnEditThroughALinkWhoseDotDotsGoThroughALinkedFolder(t *testing.T) {
	// Given the full example, a root link shortcut to its stations, and alias.txt linking via shortcut/../.. to review.md
	f := newEditServer(t)
	if err := os.Symlink(filepath.Join("factories", "full", "stations"), filepath.Join(f.dir, "shortcut")); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(f.dir, "factories", "full", "alias.txt")
	if err := os.Symlink("../../shortcut/../../full/stations/review.md", alias); err != nil {
		t.Fatal(err)
	}
	review := liveFile(t, f.dir, reviewPath)

	// When saving an edit of alias.txt that sends review's pass to a missing station
	code, answer := postEdit(t, f, "full", editJSON(t, editBody{Changes: []fileChange{
		{Path: "factories/full/alias.txt", Content: reviewPassingTo(t, f, "missing")},
	}}))

	// Then it answers 422 and review.md is unchanged
	if code != http.StatusUnprocessableEntity {
		t.Errorf("POST edits = %d %q, want 422", code, answer)
	}
	if liveFile(t, f.dir, reviewPath) != review {
		t.Error("review.md changed, want it unchanged")
	}
}

func TestEditFactory_DryRunRefusesAnEditThatMakesALinkLeadOut(t *testing.T) {
	cases := []struct {
		name   string
		prefix string
	}{
		{name: "a link that leads out once the edit's folder exists"},
		{name: "a chain of more links than os.Root follows", prefix: strings.Repeat("hop/", 8)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Given a file beside the copy, and a dangling station link that leads to it once factories/full/new exists
			f := newEditServer(t)
			if err := os.WriteFile(filepath.Join(f.tempRoot, "outside.md"), []byte("not a station\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			stations := filepath.Join(f.dir, "factories", "full", "stations")
			if err := os.Symlink(".", filepath.Join(stations, "hop")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(c.prefix+"../new/../../../../outside.md", filepath.Join(stations, "escape.md")); err != nil {
				t.Fatal(err)
			}

			// When dry-running an edit that adds factories/full/new/notes.txt
			code, answer := postEdit(t, f, "full", editJSON(t, editBody{DryRun: true, Changes: []fileChange{{
				Path: "factories/full/new/notes.txt", Content: "notes\n",
			}}}))

			// Then it answers 400 naming the link as outside
			want := `{"error":"` + outsideFull("factories/full/stations/escape.md") + `"}`
			if code != http.StatusBadRequest || answer != want {
				t.Errorf("POST edits = %d %s, want 400 %s", code, answer, want)
			}
		})
	}
}

func TestEditFactory_SaveRefusesAnEditThatMakesALinkLeadOutAndWritesNothing(t *testing.T) {
	cases := []struct {
		name   string
		prefix string
	}{
		{name: "a link that leads out once the edit's folder exists"},
		{name: "a chain of more links than os.Root follows", prefix: strings.Repeat("hop/", 8)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Given a PR prompt beside the definition folder, and pr-summary.md as a link to it once factories/full/new
			// exists
			f := newEditServer(t)
			if err := os.WriteFile(filepath.Join(filepath.Dir(f.dir), "outside.md"), []byte("outside prompt\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			full := filepath.Join(f.dir, "factories", "full")
			if err := os.Symlink(".", filepath.Join(full, "hop")); err != nil {
				t.Fatal(err)
			}
			summary := filepath.Join(full, "pr-summary.md")
			if err := os.Remove(summary); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(c.prefix+"new/../../../../outside.md", summary); err != nil {
				t.Fatal(err)
			}
			f.definition.Reload()
			before := f.definition.Current().Factories[0].PRSummary

			// When saving an edit that adds factories/full/new/notes.txt
			code, answer := postEdit(t, f, "full", editJSON(t, editBody{Changes: []fileChange{{
				Path: "factories/full/new/notes.txt", Content: "notes\n",
			}}}))

			// Then it answers 400 naming the link, factories/full/new is not made and the held PR prompt is unchanged
			want := `{"error":"` + outsideFull("factories/full/pr-summary.md") + `"}`
			if code != http.StatusBadRequest || answer != want {
				t.Errorf("POST edits = %d %s, want 400 %s", code, answer, want)
			}
			if _, err := os.Lstat(filepath.Join(full, "new")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("stat factories/full/new = %v, want it absent", err)
			}
			if got := f.definition.Current().Factories[0].PRSummary; got != before {
				t.Errorf("held PR prompt = %q, want %q", got, before)
			}
		})
	}
}

func TestEditFactory_SaveRemovesTheDeletedFiles(t *testing.T) {
	// Given a session and a copy of the full example
	f := newEditServer(t)
	build := strings.Replace(liveFile(t, f.dir, buildPath), "spawns: [implement]\n", "", 1)

	// When posting a clean edit that deletes implement and drops it from build's spawns
	code, answer := postEdit(t, f, "full", editJSON(t, editBody{
		Changes: []fileChange{{Path: buildPath, Content: build}},
		Deletes: []string{"factories/full/stations/implement.md"},
	}))

	// Then it answers 200 and implement's file is gone
	if code != http.StatusOK {
		t.Errorf("POST edits = %d %q, want 200", code, answer)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "factories", "full", "stations", "implement.md")); !errors.Is(err,
		fs.ErrNotExist) {
		t.Errorf("stat implement.md = %v, want it gone", err)
	}
}

func TestEditFactory_ProblemEditKeepsTheFilesAndTheHeldDefinition(t *testing.T) {
	// Given a session and a copy of the full example held by the engine's definition holder
	f := newEditServer(t)
	before := filesUnder(t, f.dir)

	// When posting an edit that sends review's pass to a missing station
	code, answer := postEdit(t, f, "full", editJSON(t, editBody{Changes: []fileChange{
		{Path: reviewPath, Content: reviewPassingTo(t, f, "missing")},
	}}))

	// Then it answers 422, no file has changed and the held definition still passes review to merge
	if code != http.StatusUnprocessableEntity {
		t.Errorf("POST edits = %d %q, want 422", code, answer)
	}
	if diff := cmp.Diff(before, filesUnder(t, f.dir)); diff != "" {
		t.Errorf("definition files (-before +after):\n%s", diff)
	}
	if got := reviewPassesTo(t, f); got != "merge" {
		t.Errorf("held review passes to %q, want merge", got)
	}
}

func TestEditFactory_AnswersServerErrorNamingAFileThatCannotBeWritten(t *testing.T) {
	// Given a session and a copy of the full example whose stations folder is read-only
	f := newEditServer(t)
	stations := filepath.Join(f.dir, "factories", "full", "stations")
	if err := os.Chmod(stations, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(stations, 0o755) })
	if probe, err := os.CreateTemp(stations, "probe"); err == nil {
		_ = probe.Close()
		t.Skip("a read-only folder is writable here, as for root")
	}

	// When posting a clean edit of review
	code, answer := postEdit(t, f, "full", editJSON(t, editBody{Changes: []fileChange{
		{Path: reviewPath, Content: reviewPassingTo(t, f, "build")},
	}}))

	// Then it answers 500 naming review's file, and the held definition still passes review to merge
	want := `{"error":"cannot write ` + reviewPath + `: permission denied"}`
	if code != http.StatusInternalServerError || answer != want {
		t.Errorf("POST edits = %d %s, want 500 %s", code, answer, want)
	}
	if got := reviewPassesTo(t, f); got != "merge" {
		t.Errorf("held review passes to %q, want merge", got)
	}
}

func outsideFull(path string) string {
	return "the path '" + path + "' is outside factories/full/: an edit may only touch files inside that folder"
}

func TestEditFactory_RefusesAPathThroughALinkedFolderOutsideTheDefinition(t *testing.T) {
	cases := []struct {
		name string
		path string
		body func(path string) editBody
	}{
		{
			name: "a change of a new file",
			path: "factories/full/stations/out/x.md",
			body: func(p string) editBody { return editBody{Changes: []fileChange{{Path: p, Content: "x"}}} },
		},
		{
			name: "a delete of a file",
			path: "factories/full/stations/out/secret.md",
			body: func(p string) editBody { return editBody{Deletes: []string{p}} },
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Given a session, a folder outside the definition holding a file, and a link to it in the stations folder
			f := newEditServer(t)
			outside := t.TempDir()
			if err := os.WriteFile(filepath.Join(outside, "secret.md"), []byte("secret"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(f.dir, "factories", "full", "stations", "out")); err != nil {
				t.Fatal(err)
			}

			// When posting the edit through the link
			code, answer := postEdit(t, f, "full", editJSON(t, c.body(c.path)))

			// Then it answers 400 naming the path outside, and the outside folder is unchanged
			want := `{"error":"` + outsideFull(c.path) + `"}`
			if code != http.StatusBadRequest || answer != want {
				t.Errorf("POST edits = %d %s, want 400 %s", code, answer, want)
			}
			if diff := cmp.Diff(map[string]string{"secret.md": "secret"}, filesUnder(t, outside)); diff != "" {
				t.Errorf("outside folder (-want +got):\n%s", diff)
			}
		})
	}
}

func TestEditFactory_RefusesALinkedFileThatPointsOutsideTheDefinition(t *testing.T) {
	const leakPath = "factories/full/stations/leak.md"
	cases := []struct {
		name string
		body editBody
	}{
		{name: "a change", body: editBody{Changes: []fileChange{{Path: leakPath, Content: "x"}}}},
		{name: "a delete", body: editBody{Deletes: []string{leakPath}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Given a session and a station file that links to a file outside the definition
			f := newEditServer(t)
			outside := t.TempDir()
			if err := os.WriteFile(filepath.Join(outside, "leak.md"), []byte("secret"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(outside, "leak.md"), filepath.Join(f.dir, filepath.FromSlash(leakPath))); err != nil {
				t.Fatal(err)
			}

			// When posting the edit of the linked file
			code, answer := postEdit(t, f, "full", editJSON(t, c.body))

			// Then it answers 400 naming the path outside, and the outside file is unchanged
			want := `{"error":"` + outsideFull(leakPath) + `"}`
			if code != http.StatusBadRequest || answer != want {
				t.Errorf("POST edits = %d %s, want 400 %s", code, answer, want)
			}
			if diff := cmp.Diff(map[string]string{"leak.md": "secret"}, filesUnder(t, outside)); diff != "" {
				t.Errorf("outside folder (-want +got):\n%s", diff)
			}
		})
	}
}
