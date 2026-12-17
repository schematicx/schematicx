// Package layout is a factory's overview-map layout: where its stations stand and how its lines are shaped, one
// document per factory, recreated from the Kotlin FactoryLayouts and FactoryLayoutController.
package layout

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strings"
)

// MaxBytes bounds a layout document's size.
const MaxBytes = 262144

const maxCoordinate = 100000

// Empty is the layout of a factory that has none stored.
const Empty = `{"pos":{},"lines":{}}`

// Layout places a factory's stations and shapes its lines. Entries for stations the definition lacks are kept.
type Layout struct {
	// Pos is each station's position, by station name.
	Pos map[string]Point `json:"pos"`
	// Lines is each line's shape, by edge as from>to.
	Lines map[string]Line `json:"lines"`
}

// Point is an x, y position on the map.
type Point [2]float64

// Line is the shape of the line along one edge: its corners in order and where it leaves and enters a station.
type Line struct {
	C  []Point `json:"c"`
	A0 Anchor  `json:"a0"`
	A1 Anchor  `json:"a1"`
}

// Anchor is a point on a station's box: its side (l, r, t or b) and how far along that side, from 0 to 1.
type Anchor struct {
	Side string  `json:"side"`
	T    float64 `json:"t"`
}

// Refusal is why a layout document is not accepted.
type Refusal struct {
	Reason string
}

func (r *Refusal) Error() string { return r.Reason }

type lineWire struct {
	C  [][]*float64 `json:"c"`
	A0 *anchorWire  `json:"a0"`
	A1 *anchorWire  `json:"a1"`
}

type anchorWire struct {
	Side *string  `json:"side"`
	T    *float64 `json:"t"`
}

type layoutWire struct {
	Pos   map[string][]*float64 `json:"pos"`
	Lines map[string]*lineWire  `json:"lines"`
}

// Parse reads a layout document. It answers a *Refusal for a body over MaxBytes, one that is not a single JSON layout
// object, an unknown field at any level, a missing line part, a point without exactly 2 numbers, a null or out of
// -100000..100000 coordinate, a side other than l, r, t or b, or an anchor t outside 0..1.
func Parse(body []byte) (Layout, error) {
	if len(body) > MaxBytes {
		return Layout{}, &Refusal{Reason: "layout is larger than 256 KB"}
	}
	return parse(body)
}

func parse(body []byte) (Layout, error) {
	var wire layoutWire
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wire); err != nil {
		return Layout{}, &Refusal{Reason: "malformed layout: " + strings.TrimPrefix(err.Error(), "json: ")}
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Layout{}, &Refusal{Reason: "malformed layout: more than one JSON value"}
	}
	l := Layout{Pos: map[string]Point{}, Lines: map[string]Line{}}
	for _, station := range slices.Sorted(maps.Keys(wire.Pos)) {
		p, err := point(wire.Pos[station])
		if err != nil {
			return Layout{}, err
		}
		l.Pos[station] = p
	}
	for _, edge := range slices.Sorted(maps.Keys(wire.Lines)) {
		line, err := lineOf(edge, wire.Lines[edge])
		if err != nil {
			return Layout{}, err
		}
		l.Lines[edge] = line
	}
	return l, nil
}

func lineOf(edge string, w *lineWire) (Line, error) {
	if w == nil || w.C == nil || w.A0 == nil || w.A1 == nil {
		return Line{}, &Refusal{Reason: fmt.Sprintf("line %s must have c, a0 and a1", edge)}
	}
	line := Line{C: make([]Point, 0, len(w.C))}
	for _, c := range w.C {
		p, err := point(c)
		if err != nil {
			return Line{}, err
		}
		line.C = append(line.C, p)
	}
	var err error
	if line.A0, err = anchor(w.A0, "a0"); err != nil {
		return Line{}, err
	}
	if line.A1, err = anchor(w.A1, "a1"); err != nil {
		return Line{}, err
	}
	return line, nil
}

func point(numbers []*float64) (Point, error) {
	if len(numbers) != 2 {
		return Point{}, &Refusal{Reason: "a point must have exactly 2 numbers"}
	}
	var p Point
	for i, n := range numbers {
		if n == nil || math.IsNaN(*n) || *n < -maxCoordinate || *n > maxCoordinate {
			return Point{}, &Refusal{Reason: "coordinates must be finite numbers between -100000 and 100000"}
		}
		p[i] = *n
	}
	return p, nil
}

func anchor(w *anchorWire, name string) (Anchor, error) {
	if w.Side == nil || !slices.Contains([]string{"l", "r", "t", "b"}, *w.Side) {
		return Anchor{}, &Refusal{Reason: name + " side must be one of l, r, t, b"}
	}
	if w.T == nil || math.IsNaN(*w.T) || *w.T < 0 || *w.T > 1 {
		return Anchor{}, &Refusal{Reason: name + " t must be between 0 and 1"}
	}
	return Anchor{Side: *w.Side, T: *w.T}, nil
}

// JSON is the layout as its stored document. It fails only for a coordinate or t that is not finite, which Parse
// never answers.
func (l Layout) JSON() (string, error) {
	doc := Layout{Pos: map[string]Point{}, Lines: map[string]Line{}}
	maps.Copy(doc.Pos, l.Pos)
	for edge, line := range l.Lines {
		if line.C == nil {
			line.C = []Point{}
		}
		doc.Lines[edge] = line
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(doc); err != nil {
		return "", fmt.Errorf("encode layout: %w", err)
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// WithoutLine is the stored document doc with the line along edge (from>to) removed and everything else kept; it is
// doc unchanged when that line is not in it.
func WithoutLine(doc, edge string) (string, error) {
	l, err := parse([]byte(doc))
	if err != nil {
		return "", fmt.Errorf("read stored layout: %w", err)
	}
	if _, ok := l.Lines[edge]; !ok {
		return doc, nil
	}
	delete(l.Lines, edge)
	return l.JSON()
}
