package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/layout"
	"github.com/schematicx/schematicx/internal/store"
)

// getLayout handles GET /api/factories/{key}/layout: the factory's stored overview-map layout, or the empty layout
// {"pos": {}, "lines": {}} when none is stored. An unknown key answers 404.
func (a *api) getLayout(w http.ResponseWriter, r *http.Request) {
	key, ok := a.requireFactory(w, r)
	if !ok {
		return
	}
	doc, err := a.store.FactoryLayout(r.Context(), key)
	if errors.Is(err, store.ErrNotFound) {
		doc = layout.Empty
	} else if err != nil {
		a.internalError(w, r, err)
		return
	}
	a.writeJSON(w, r, http.StatusOK, json.RawMessage(doc))
}

// putLayout handles PUT /api/factories/{key}/layout with the body {"pos": {"<station>": [x, y]}, "lines":
// {"<from>><to>": {"c": [[x, y]], "a0": {"side": "r", "t": 0.5}, "a1": {"side": "l", "t": 0.5}}}}: it replaces the
// stored layout, the last write winning, and answers what it stored. Entries for stations the definition lacks are
// kept. A body over 256 KB, an unknown field, a point without exactly 2 numbers, a null or out of -100000..100000
// coordinate, a side other than l, r, t or b, or an anchor t outside 0..1 answers 400 with the reason and keeps what
// is stored. An unknown key answers 404.
func (a *api) putLayout(w http.ResponseWriter, r *http.Request) {
	key, ok := a.requireFactory(w, r)
	if !ok {
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, layout.MaxBytes+1))
	if err != nil {
		a.writeError(w, r, http.StatusBadRequest, "read the layout: "+err.Error())
		return
	}
	parsed, err := layout.Parse(body)
	var refusal *layout.RefusalError
	if errors.As(err, &refusal) {
		a.writeError(w, r, http.StatusBadRequest, refusal.Reason)
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	doc, err := parsed.JSON()
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	if err := a.store.SaveFactoryLayout(r.Context(), key, doc, a.now()); err != nil {
		a.internalError(w, r, err)
		return
	}
	a.writeJSON(w, r, http.StatusOK, json.RawMessage(doc))
}

// deleteLayout handles DELETE /api/factories/{key}/layout: it forgets the stored layout and answers 204, also when
// none is stored. An unknown key answers 404.
func (a *api) deleteLayout(w http.ResponseWriter, r *http.Request) {
	key, ok := a.requireFactory(w, r)
	if !ok {
		return
	}
	if err := a.store.DeleteFactoryLayout(r.Context(), key); err != nil {
		a.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deleteLayoutLine handles DELETE /api/factories/{key}/layout/lines/{edge}, with {edge} as from>to sent as from%3Eto:
// it removes that line from the stored layout, keeps the rest and answers 204, also when the line or the layout is not
// stored. An unknown key answers 404.
func (a *api) deleteLayoutLine(w http.ResponseWriter, r *http.Request) {
	key, ok := a.requireFactory(w, r)
	if !ok {
		return
	}
	edge := r.PathValue("edge")
	err := a.store.UpdateFactoryLayout(r.Context(), key, a.now(), func(doc string) (string, error) {
		return layout.WithoutLine(doc, edge)
	})
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// putLayoutPosition handles PUT /api/factories/{key}/layout/pos/{station} with the body [x, y]: it sets that station's
// position in the stored layout, creating the layout when none is stored, keeps the rest and answers 200 with the
// whole stored layout. A body over 256 KB, not a single JSON value, a point without exactly 2 numbers, or a null or out
// of -100000..100000 coordinate answers 400 with the reason and keeps what is stored. An unknown key answers 404.
func (a *api) putLayoutPosition(w http.ResponseWriter, r *http.Request) {
	station := r.PathValue("station")
	a.updateLayoutWith(w, r, func(doc string, body []byte) (string, error) {
		return layout.WithPosition(doc, station, body)
	})
}

// putLayoutLine handles PUT /api/factories/{key}/layout/lines/{edge}, with {edge} as from>to sent as from%3Eto and the
// body {"c": [[x, y]], "a0": {"side": "r", "t": 0.5}, "a1": {"side": "l", "t": 0.5}}: it sets that line in the stored
// layout, creating the layout when none is stored, keeps the rest and answers 200 with the whole stored layout. A body
// over 256 KB, not a single JSON value, with an unknown field, without c, a0 or a1, with a point without exactly 2
// numbers, a null or out of -100000..100000 coordinate, a side other than l, r, t or b, or an anchor t outside 0..1
// answers 400 with the reason and keeps what is stored. An unknown key answers 404.
func (a *api) putLayoutLine(w http.ResponseWriter, r *http.Request) {
	edge := r.PathValue("edge")
	a.updateLayoutWith(w, r, func(doc string, body []byte) (string, error) {
		return layout.WithLine(doc, edge, body)
	})
}

// updateLayoutWith stores what change makes of the stored layout and the request body, answering 200 with the result,
// or 400 with the reason of a *layout.RefusalError.
func (a *api) updateLayoutWith(w http.ResponseWriter, r *http.Request,
	change func(doc string, body []byte) (string, error),
) {
	key, ok := a.requireFactory(w, r)
	if !ok {
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, layout.MaxBytes+1))
	if err != nil {
		a.writeError(w, r, http.StatusBadRequest, "read the layout: "+err.Error())
		return
	}
	var stored string
	err = a.store.UpdateFactoryLayout(r.Context(), key, a.now(), func(doc string) (string, error) {
		changed, err := change(doc, body)
		stored = changed
		return changed, err
	})
	var refusal *layout.RefusalError
	if errors.As(err, &refusal) {
		a.writeError(w, r, http.StatusBadRequest, refusal.Reason)
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	a.writeJSON(w, r, http.StatusOK, json.RawMessage(stored))
}

// requireFactory answers the request's factory key, or answers 404 and false when the definition has no such factory.
func (a *api) requireFactory(w http.ResponseWriter, r *http.Request) (string, bool) {
	key := r.PathValue("key")
	if !slices.ContainsFunc(a.workItems.Definition.Current().Factories, func(f definition.Factory) bool {
		return f.Key == key
	}) {
		a.writeError(w, r, http.StatusNotFound, "no such factory")
		return "", false
	}
	return key, true
}
