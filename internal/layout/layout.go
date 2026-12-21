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

// RefusalError is why a layout document is not accepted.
type RefusalError struct {
	Reason string
}

func (r *RefusalError) Error() string { return r.Reason }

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

// Parse reads a layout document. It answers a *RefusalError for a body over MaxBytes, one that is not a single JSON
// layout object, an unknown field at any level, a missing line part, a point without exactly 2 numbers, a null or out
// of -100000..100000 coordinate, a side other than l, r, t or b, or an anchor t outside 0..1.
func Parse(body []byte) (Layout, error) {
	if len(body) > MaxBytes {
		return Layout{}, &RefusalError{Reason: "layout is larger than 256 KB"}
	}
	return parse(body)
}

func parse(body []byte) (Layout, error) {
	var wire layoutWire
	if err := decodeOne(body, "layout", &wire); err != nil {
		return Layout{}, err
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

// decodeOne decodes body, a single JSON value with no unknown fields, into v, or answers a *RefusalError naming what.
func decodeOne(body []byte, what string, v any) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return &RefusalError{Reason: "malformed " + what + ": " + strings.TrimPrefix(err.Error(), "json: ")}
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return &RefusalError{Reason: "malformed " + what + ": more than one JSON value"}
	}
	return nil
}

func lineOf(edge string, w *lineWire) (Line, error) {
	if w == nil || w.C == nil || w.A0 == nil || w.A1 == nil {
		return Line{}, &RefusalError{Reason: fmt.Sprintf("line %s must have c, a0 and a1", edge)}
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
		return Point{}, &RefusalError{Reason: "a point must have exactly 2 numbers"}
	}
	var p Point
	for i, n := range numbers {
		if n == nil || math.IsNaN(*n) || *n < -maxCoordinate || *n > maxCoordinate {
			return Point{}, &RefusalError{Reason: "coordinates must be finite numbers between -100000 and 100000"}
		}
		p[i] = *n
	}
	return p, nil
}

func anchor(w *anchorWire, name string) (Anchor, error) {
	if w.Side == nil || !slices.Contains([]string{"l", "r", "t", "b"}, *w.Side) {
		return Anchor{}, &RefusalError{Reason: name + " side must be one of l, r, t, b"}
	}
	if w.T == nil || math.IsNaN(*w.T) || *w.T < 0 || *w.T > 1 {
		return Anchor{}, &RefusalError{Reason: name + " t must be between 0 and 1"}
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
// doc unchanged when that line is not in it, also when doc is "".
func WithoutLine(doc, edge string) (string, error) {
	if doc == "" {
		return doc, nil
	}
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

// WithPosition is the stored document doc, or the empty layout when doc is "", with the position of station set to
// body, [x, y], and everything else kept. A body over MaxBytes, not a single JSON value or not a valid point answers a
// *RefusalError, as Parse does.
func WithPosition(doc, station string, body []byte) (string, error) {
	if len(body) > MaxBytes {
		return "", &RefusalError{Reason: "position is larger than 256 KB"}
	}
	var wire []*float64
	if err := decodeOne(body, "position", &wire); err != nil {
		return "", err
	}
	p, err := point(wire)
	if err != nil {
		return "", err
	}
	l, err := stored(doc)
	if err != nil {
		return "", err
	}
	l.Pos[station] = p
	return l.JSON()
}

// WithLine is the stored document doc, or the empty layout when doc is "", with the line along edge (from>to) set to
// body, {"c": [[x, y]], "a0": {"side", "t"}, "a1": {"side", "t"}}, and everything else kept. A body over MaxBytes,
// not a single JSON value, with an unknown field or not a valid line answers a *RefusalError, as Parse does.
func WithLine(doc, edge string, body []byte) (string, error) {
	if len(body) > MaxBytes {
		return "", &RefusalError{Reason: "line is larger than 256 KB"}
	}
	var wire *lineWire
	if err := decodeOne(body, "line", &wire); err != nil {
		return "", err
	}
	line, err := lineOf(edge, wire)
	if err != nil {
		return "", err
	}
	l, err := stored(doc)
	if err != nil {
		return "", err
	}
	l.Lines[edge] = line
	return l.JSON()
}

func stored(doc string) (Layout, error) {
	if doc == "" {
		doc = Empty
	}
	l, err := parse([]byte(doc))
	if err != nil {
		// Not wrapped: a broken stored document is the server's fault, not a *RefusalError of the body.
		return Layout{}, errors.New("read stored layout: " + err.Error())
	}
	return l, nil
}
