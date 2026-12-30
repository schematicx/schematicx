package httpapi

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/factoryedit"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/workitem"
)

type factoryWire struct {
	Key          string               `json:"key"`
	Name         string               `json:"name"`
	Letter       string               `json:"letter"`
	Color        string               `json:"color"`
	Description  string               `json:"description,omitempty"`
	Stations     []factoryStationWire `json:"stations"`
	PendingEdits []pendingEditWire    `json:"pendingEdits"`
}

type factoryStationWire struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type pendingEditWire struct {
	PullRequest int    `json:"pullRequest"`
	URL         string `json:"url"`
}

type startsOnWire struct {
	Label    string   `json:"label,omitempty"`
	Schedule string   `json:"schedule,omitempty"`
	Repos    []string `json:"repos,omitempty"`
	Manual   bool     `json:"manual,omitempty"`
}

type mapStationWire struct {
	Name     string        `json:"name"`
	Title    string        `json:"title"`
	Kind     string        `json:"kind"`
	WaitsFor string        `json:"waitsFor,omitempty"`
	StartsOn *startsOnWire `json:"startsOn,omitempty"`
	Spawned  int           `json:"spawned"`
}

type mapEdgeWire struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Outcome string `json:"outcome,omitempty"`
	Kind    string `json:"kind"`
}

type factoryMapResponse struct {
	Key       string           `json:"key"`
	Name      string           `json:"name"`
	Letter    string           `json:"letter"`
	Color     string           `json:"color"`
	Stations  []mapStationWire `json:"stations"`
	Edges     []mapEdgeWire    `json:"edges"`
	WorkItems []workItemWire   `json:"workItems"`
}

// listFactories handles GET /api/factories: every factory ordered by key, with key, name, letter, color, when it has
// one description, stations, its stations [{name, kind}] in definition order, kind agent or wait, and pendingEdits, its
// open edit pull requests [{pullRequest, url}] by number. pendingEdits is [] when saveBy is folder, and GitHub is not
// asked then. When GitHub cannot be read every pendingEdits is [] and the failure is logged, so the factories are still
// listed.
func (a *api) listFactories(w http.ResponseWriter, r *http.Request) {
	factories := slices.SortedFunc(slices.Values(a.workItems.Definition.Current().Factories), func(x, y factory.Factory) int {
		return cmp.Compare(x.Key, y.Key)
	})
	pending, err := a.workItems.Editor.PendingEdits(r.Context())
	if err != nil {
		a.logger.Warn("list pending factory edits", "err", err)
	}
	wires := make([]factoryWire, 0, len(factories))
	for _, f := range factories {
		edits := make([]pendingEditWire, 0, len(pending[f.Key]))
		for _, e := range pending[f.Key] {
			edits = append(edits, pendingEditWire{PullRequest: e.PullRequest, URL: e.URL})
		}
		stations := make([]factoryStationWire, 0, len(f.Stations))
		for _, s := range f.Stations {
			stations = append(stations, factoryStationWire{Name: s.Name, Kind: s.Kind()})
		}
		wires = append(wires, factoryWire{
			Key: f.Key, Name: f.Name, Letter: f.Letter, Color: f.Color, Description: f.Description, Stations: stations,
			PendingEdits: edits,
		})
	}
	a.writeJSON(w, r, http.StatusOK, wires)
}

// factoryMap handles GET /api/factories/{key}/map: the factory's stations in definition order, the edges between them
// and its work items that are not done, newest first, as GET /api/work-items shows them. Each station's spawned counts
// the running and queued agents spawned at it for those work items. An unknown key answers 404.
func (a *api) factoryMap(w http.ResponseWriter, r *http.Request) {
	factories := a.workItems.Definition.Current().Factories
	i := slices.IndexFunc(factories, func(f factory.Factory) bool { return f.Key == r.PathValue("key") })
	if i < 0 {
		a.writeError(w, r, http.StatusNotFound, "no such factory")
		return
	}
	found := factories[i]
	stored, err := a.store.ListWorkItemsWithRuns(r.Context())
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	now := a.now()
	items := []workItemWire{}
	for _, item := range stored {
		if factory.NormalLetter(item.Item.Letter) != factory.NormalLetter(found.Letter) {
			continue
		}
		wire := toWorkItemWire(item.Item, item.Run, heldWait{
			For: item.WaitFor, PR: item.WaitPR, Asking: item.ReviewAsking, Server: item.WaitServer,
		}, item.PR, now)
		if wire.Status != string(factory.RunDone) {
			items = append(items, wire)
		}
	}
	spawned, err := a.store.CountLiveSpawns(r.Context(), found.Letter)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	stations := make([]mapStationWire, 0, len(found.Stations))
	for _, st := range found.Stations {
		stations = append(stations, mapStationWire{
			Name: st.Name, Title: workitem.StationTitle(st.Name), Kind: st.Kind(), WaitsFor: st.WaitsFor,
			StartsOn: toStartsOnWire(st.StartsOn), Spawned: spawned[st.Name],
		})
	}
	edges := []mapEdgeWire{}
	for _, e := range found.Edges() {
		edges = append(edges, mapEdgeWire{From: e.From, To: e.To, Outcome: e.Outcome, Kind: e.Kind})
	}
	a.writeJSON(w, r, http.StatusOK, factoryMapResponse{
		Key: found.Key, Name: found.Name, Letter: found.Letter, Color: found.Color,
		Stations: stations, Edges: edges, WorkItems: items,
	})
}

type stationFileWire struct {
	Name        string          `json:"name"`
	Path        string          `json:"path"`
	FrontMatter factoryedit.Map `json:"frontMatter"`
	Prompt      string          `json:"prompt"`
	Raw         string          `json:"raw"`
}

type factoryStationsResponse struct {
	Stations []stationFileWire   `json:"stations"`
	Broken   []brokenStationWire `json:"broken"`
	SaveBy   string              `json:"saveBy"`
	Model    string              `json:"model,omitempty"`
}

type brokenStationWire struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Raw     string `json:"raw"`
	Problem string `json:"problem"`
}

// factoryStations handles GET /api/factories/{key}/stations: the factory's readable station files as they are on disk,
// in file-name order, broken, each station file whose front matter does not close or is not a YAML map with its text
// and problem, in file-name order, saveBy, pull_request when the definition folder is a clone of a GitHub repository,
// else folder, and the factory's model when it sets one. An unknown key answers 404.
func (a *api) factoryStations(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	files, err := a.workItems.Editor.Stations(key)
	if errors.Is(err, factoryedit.ErrNoFactory) {
		a.writeError(w, r, http.StatusNotFound, "no factory "+key+" in the definition")
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	stations := make([]stationFileWire, 0, len(files.Files))
	for _, f := range files.Files {
		stations = append(stations, stationFileWire{
			Name: f.Name, Path: f.Path, FrontMatter: f.FrontMatter, Prompt: f.Prompt, Raw: f.Raw,
		})
	}
	broken := make([]brokenStationWire, 0, len(files.Broken))
	for _, b := range files.Broken {
		broken = append(broken, brokenStationWire{Name: b.Name, Path: b.Path, Raw: b.Raw, Problem: b.Problem})
	}
	var model string
	factories := a.workItems.Definition.Current().Factories
	if i := slices.IndexFunc(factories, func(f factory.Factory) bool { return f.Key == key }); i >= 0 {
		model = factories[i].Model
	}
	a.writeJSON(w, r, http.StatusOK, factoryStationsResponse{
		Stations: stations, Broken: broken, SaveBy: string(a.workItems.Editor.SaveBy(r.Context())), Model: model,
	})
}

func toStartsOnWire(s factory.StartsOn) *startsOnWire {
	if s.IsZero() {
		return nil
	}
	return &startsOnWire{Label: s.Label, Schedule: s.Schedule, Repos: s.Repos, Manual: s.Manual}
}

// maxEditBody bounds an edit's body; a factory's files are a few kilobytes each.
const maxEditBody = 1 << 20

type fileChangeWire struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

type editRequest struct {
	Changes []fileChangeWire `json:"changes"`
	Deletes []string         `json:"deletes"`
	DryRun  bool             `json:"dryRun"`
}

type editProblemWire struct {
	File    string `json:"file"`
	Station string `json:"station,omitempty"`
	Key     string `json:"key,omitempty"`
	Message string `json:"message"`
}

type editResponse struct {
	Key         string            `json:"key"`
	Problems    []editProblemWire `json:"problems"`
	PullRequest int               `json:"pullRequest,omitempty"`
	URL         string            `json:"url,omitempty"`
}

// editFactory handles POST /api/factories/{key}/edits with the body {changes: [{path, content}], deletes: [path],
// dryRun}: it checks the definition with the edit applied, on a temporary copy, as schematicx check and start would.
// A dry run answers 200 {key, problems} and writes nothing. Otherwise any problem answers 422 {key, problems} and
// writes nothing. A clean edit of a folder-saved definition is written into the folder, the engine's definition is
// reloaded and it answers 200 {key, problems: []}. A pull-request-saved definition answers 409 before any check while
// the factory has an open edit pull request; otherwise the edit is checked against origin's default branch, not the
// live folder, and a clean one is committed on a new branch factory-edit/<key>-<n>, pushed and opened as a pull
// request, answering 201 {key, problems: [], pullRequest, url}; a refused push answers 502 with git's message and a
// pull request not opened after its push answers 502 naming the pushed branch. A file that cannot be written answers
// 500 naming it. An unknown key answers 404; a definition folder that holds a symbolic link, a path outside
// factories/<key>/, a delete of no file, a change of a folder or an edit that changes nothing (for a pull request:
// that already matches origin) answers 400, as does a malformed body.
func (a *api) editFactory(w http.ResponseWriter, r *http.Request) {
	var body editRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxEditBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || !errors.Is(dec.Decode(&struct{}{}), io.EOF) {
		a.writeError(w, r, http.StatusBadRequest, `the body must be {"changes": [{"path": "…", "content": "…"}], `+
			`"deletes": ["…"], "dryRun": false}`)
		return
	}
	key := r.PathValue("key")
	edit := factoryedit.Edit{Deletes: body.Deletes}
	for _, c := range body.Changes {
		edit.Changes = append(edit.Changes, factoryedit.FileChange{Path: c.Path, Content: c.Content})
	}
	var problems []factoryedit.EditProblem
	var pr github.PullRequest
	var err error
	editor := a.workItems.Editor
	switch {
	case body.DryRun:
		problems, err = editor.Check(key, edit)
	case editor.SaveBy(r.Context()) == factoryedit.SaveByFolder:
		problems, err = editor.Save(key, edit, a.workItems.Definition)
	default:
		problems, pr, err = editor.SavePullRequest(r.Context(), key, edit)
	}
	if err != nil {
		a.editFailed(w, r, err)
		return
	}
	wires := make([]editProblemWire, 0, len(problems))
	for _, p := range problems {
		wires = append(wires, editProblemWire{File: p.File, Station: p.Station, Key: p.Key, Message: p.Message})
	}
	switch {
	case body.DryRun:
		a.writeJSON(w, r, http.StatusOK, editResponse{Key: key, Problems: wires})
	case len(wires) > 0:
		a.writeJSON(w, r, http.StatusUnprocessableEntity, editResponse{Key: key, Problems: wires})
	case pr.Number != 0:
		a.writeJSON(w, r, http.StatusCreated, editResponse{Key: key, Problems: wires, PullRequest: pr.Number, URL: pr.URL})
	default:
		a.writeJSON(w, r, http.StatusOK, editResponse{Key: key, Problems: wires})
	}
}

func (a *api) editFailed(w http.ResponseWriter, r *http.Request, err error) {
	var refusal *factoryedit.RefusalError
	var openEdit *factoryedit.OpenEditError
	var writeErr *factoryedit.WriteError
	var pushErr *factoryedit.PushError
	var notOpened *factoryedit.NotOpenedError
	switch {
	case errors.As(err, &refusal) && refusal.Kind == factoryedit.RefusedUnknownFactory:
		a.writeError(w, r, http.StatusNotFound, refusal.Message)
	case errors.As(err, &refusal):
		a.writeError(w, r, http.StatusBadRequest, refusal.Message)
	case errors.As(err, &openEdit):
		a.writeError(w, r, http.StatusConflict, openEdit.Error())
	case errors.As(err, &writeErr):
		a.logger.Error("api request", "method", r.Method, "path", r.URL.Path, "err", err)
		a.writeError(w, r, http.StatusInternalServerError, writeErr.Error())
	case errors.As(err, &pushErr):
		a.logger.Error("api request", "method", r.Method, "path", r.URL.Path, "err", err)
		a.writeError(w, r, http.StatusBadGateway, pushErr.Error())
	case errors.As(err, &notOpened):
		a.logger.Error("api request", "method", r.Method, "path", r.URL.Path, "err", err)
		a.writeError(w, r, http.StatusBadGateway, notOpened.Error())
	default:
		a.internalError(w, r, err)
	}
}
