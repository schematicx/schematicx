package httpapi

import (
	"cmp"
	"errors"
	"net/http"
	"slices"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factoryedit"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/workitem"
)

type factoryWire struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Letter      string `json:"letter"`
	Color       string `json:"color"`
	Description string `json:"description,omitempty"`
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

// listFactories handles GET /api/factories: every factory ordered by key, with key, name, letter, color and, when it
// has one, description.
func (a *api) listFactories(w http.ResponseWriter, r *http.Request) {
	factories := slices.SortedFunc(slices.Values(a.workItems.Factories), func(x, y definition.Factory) int {
		return cmp.Compare(x.Key, y.Key)
	})
	wires := make([]factoryWire, 0, len(factories))
	for _, f := range factories {
		wires = append(wires, factoryWire{
			Key: f.Key, Name: f.Name, Letter: f.Letter, Color: f.Color, Description: f.Description,
		})
	}
	a.writeJSON(w, r, http.StatusOK, wires)
}

// factoryMap handles GET /api/factories/{key}/map: the factory's stations in definition order, the edges between them
// and its work items that are not done, newest first, as GET /api/work-items shows them. Each station's spawned counts
// the running and queued agents spawned at it for those work items. An unknown key answers 404.
func (a *api) factoryMap(w http.ResponseWriter, r *http.Request) {
	i := slices.IndexFunc(a.workItems.Factories, func(f definition.Factory) bool { return f.Key == r.PathValue("key") })
	if i < 0 {
		a.writeError(w, r, http.StatusNotFound, "no such factory")
		return
	}
	factory := a.workItems.Factories[i]
	stored, err := a.store.ListWorkItemsWithRuns(r.Context())
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	now := a.now()
	items := []workItemWire{}
	for _, item := range stored {
		if workitem.NormalLetter(item.Item.Letter) != workitem.NormalLetter(factory.Letter) {
			continue
		}
		wire := toWorkItemWire(item.Item, item.Run, heldWait{For: item.WaitFor, PR: item.WaitPR}, now)
		if wire.Status != string(run.Done) {
			items = append(items, wire)
		}
	}
	spawned, err := a.store.CountLiveSpawns(r.Context(), factory.Letter)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	stations := make([]mapStationWire, 0, len(factory.Stations))
	for _, st := range factory.Stations {
		stations = append(stations, mapStationWire{
			Name: st.Name, Title: workitem.StationTitle(st.Name), Kind: st.Kind(), WaitsFor: st.WaitsFor,
			StartsOn: toStartsOnWire(st.StartsOn), Spawned: spawned[st.Name],
		})
	}
	edges := []mapEdgeWire{}
	for _, e := range factory.Edges() {
		edges = append(edges, mapEdgeWire{From: e.From, To: e.To, Outcome: e.Outcome, Kind: e.Kind})
	}
	a.writeJSON(w, r, http.StatusOK, factoryMapResponse{
		Key: factory.Key, Name: factory.Name, Letter: factory.Letter, Color: factory.Color,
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
	Stations []stationFileWire `json:"stations"`
	SaveBy   string            `json:"saveBy"`
}

// factoryStations handles GET /api/factories/{key}/stations: the factory's station files as they are on disk, in
// file-name order, and saveBy, pull_request when the definition folder is a clone of a GitHub repository, else folder.
// An unknown key answers 404.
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
	stations := make([]stationFileWire, 0, len(files))
	for _, f := range files {
		stations = append(stations, stationFileWire{
			Name: f.Name, Path: f.Path, FrontMatter: f.FrontMatter, Prompt: f.Prompt, Raw: f.Raw,
		})
	}
	a.writeJSON(w, r, http.StatusOK, factoryStationsResponse{
		Stations: stations, SaveBy: string(a.workItems.Editor.SaveBy(r.Context())),
	})
}

func toStartsOnWire(s definition.StartsOn) *startsOnWire {
	if s.IsZero() {
		return nil
	}
	return &startsOnWire{Label: s.Label, Schedule: s.Schedule, Repos: s.Repos, Manual: s.Manual}
}
