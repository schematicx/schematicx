package layout_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/layout"
)

const line = `{"c":[],"a0":{"side":"t","t":0.5},"a1":{"side":"l","t":0.5}}`

func lineBody(c, a0, a1 string) string {
	return `{"pos":{},"lines":{"a>b":{"c":` + c + `,"a0":` + a0 + `,"a1":` + a1 + `}}}`
}

func TestParse_RefusesAnInvalidLayoutWithItsReason(t *testing.T) {
	okAnchor := `{"side":"t","t":0.5}`
	cases := []struct {
		name, body, reason string
	}{
		{
			"body over 256 KB", `{"pos":{"` + strings.Repeat("a", 262144) + `":[1,2]},"lines":{}}`,
			"layout is larger than 256 KB",
		},
		{"unknown top-level field", `{"pos":{},"lines":{},"extra":1}`, `malformed layout: unknown field "extra"`},
		{
			"unknown line field", `{"pos":{},"lines":{"a>b":{"c":[],"a0":{"side":"t","t":0},"a1":{"side":"l","t":0},"color":"red"}}}`,
			`malformed layout: unknown field "color"`,
		},
		{"unknown anchor field", lineBody("[]", `{"side":"t","t":0,"w":1}`, okAnchor), `malformed layout: unknown field "w"`},
		{"NaN coordinate", `{"pos":{"a":[NaN,2]},"lines":{}}`, "malformed layout: invalid character 'N' looking for beginning of value"},
		{
			"position coordinate of 100001", `{"pos":{"a":[100001,2]},"lines":{}}`,
			"coordinates must be finite numbers between -100000 and 100000",
		},
		{
			"line point below -100000", lineBody(`[[-100000.5,0]]`, okAnchor, okAnchor),
			"coordinates must be finite numbers between -100000 and 100000",
		},
		{
			"null position coordinate", `{"pos":{"a":[null,2]},"lines":{}}`,
			"coordinates must be finite numbers between -100000 and 100000",
		},
		{
			"null line point coordinate", lineBody(`[[1,null]]`, okAnchor, okAnchor),
			"coordinates must be finite numbers between -100000 and 100000",
		},
		{"position with 3 numbers", `{"pos":{"a":[1,2,3]},"lines":{}}`, "a point must have exactly 2 numbers"},
		{"line point with 3 numbers", lineBody(`[[1,2,3]]`, okAnchor, okAnchor), "a point must have exactly 2 numbers"},
		{"null position", `{"pos":{"a":null},"lines":{}}`, "a point must have exactly 2 numbers"},
		{"side x", lineBody("[]", `{"side":"x","t":0.5}`, okAnchor), "a0 side must be one of l, r, t, b"},
		{"anchor t of 1.5", lineBody("[]", okAnchor, `{"side":"l","t":1.5}`), "a1 t must be between 0 and 1"},
		{"anchor t of -0.1", lineBody("[]", `{"side":"r","t":-0.1}`, okAnchor), "a0 t must be between 0 and 1"},
		{
			"line without a1", `{"pos":{},"lines":{"a>b":{"c":[],"a0":{"side":"t","t":0}}}}`,
			"line a>b must have c, a0 and a1",
		},
		{"two JSON values", `{"pos":{},"lines":{}} {}`, "malformed layout: more than one JSON value"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given a body with a(n) <case>
			body := []byte(tc.body)

			// When parsing it
			_, err := layout.Parse(body)

			// Then it is refused with the reason
			var refusal *layout.RefusalError
			if !errors.As(err, &refusal) {
				t.Fatalf("err = %v, want a *layout.RefusalError", err)
			}
			if refusal.Reason != tc.reason {
				t.Errorf("reason = %q, want %q", refusal.Reason, tc.reason)
			}
		})
	}
}

func TestParse_KeepsEntriesForAnyStationAndCoordinatesAtTheLimits(t *testing.T) {
	// Given a layout for stations ghost and phantom, with a coordinate at each limit and anchor t at 0 and 1
	body := `{"pos":{"ghost":[-100000,100000]},"lines":{"ghost>phantom":{"c":[],"a0":{"side":"b","t":0},` +
		`"a1":{"side":"t","t":1}}}}`

	// When parsing it
	got, err := layout.Parse([]byte(body))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	// Then it holds exactly those entries
	want := layout.Layout{
		Pos: map[string]layout.Point{"ghost": {-100000, 100000}},
		Lines: map[string]layout.Line{"ghost>phantom": {
			C: []layout.Point{}, A0: layout.Anchor{Side: "b", T: 0}, A1: layout.Anchor{Side: "t", T: 1},
		}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("layout (-want +got):\n%s", diff)
	}
}

func TestJSON_WritesTheParsedLayoutWithEdgesUnescaped(t *testing.T) {
	// Given a parsed layout with a position and a line
	body := `{"pos":{"intake":[10,20.5]},"lines":{"intake>review":{"c":[[150,30]],"a0":{"side":"r","t":0.25},` +
		`"a1":{"side":"l","t":0.75}}}}`
	l, err := layout.Parse([]byte(body))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	// When writing it as a document
	doc, err := l.JSON()
	if err != nil {
		t.Fatalf("json: %v", err)
	}

	// Then the document is the body
	if doc != body {
		t.Errorf("doc = %s, want %s", doc, body)
	}
}

func TestJSON_WritesEmptyPosAndLinesForAZeroLayout(t *testing.T) {
	// Given a zero layout
	var l layout.Layout

	// When writing it as a document
	doc, err := l.JSON()
	if err != nil {
		t.Fatalf("json: %v", err)
	}

	// Then the document is the empty layout
	if doc != layout.Empty {
		t.Errorf("doc = %s, want %s", doc, layout.Empty)
	}
}

func TestWithoutLine_RemovesThatLineAndKeepsTheRest(t *testing.T) {
	// Given a document with a position and the lines a>b and b>c
	doc := `{"pos":{"a":[1,2]},"lines":{"a>b":` + line + `,"b>c":` + line + `}}`

	// When removing the line a>b
	got, err := layout.WithoutLine(doc, "a>b")
	if err != nil {
		t.Fatalf("without line: %v", err)
	}

	// Then the position and the line b>c remain
	if want := `{"pos":{"a":[1,2]},"lines":{"b>c":` + line + `}}`; got != want {
		t.Errorf("doc = %s, want %s", got, want)
	}
}

func TestWithoutLine_KeepsTheDocumentWhenTheLineIsNotInIt(t *testing.T) {
	// Given a document with a position and no lines
	doc := `{"pos":{"a":[1,2]},"lines":{}}`

	// When removing the line x>y
	got, err := layout.WithoutLine(doc, "x>y")
	if err != nil {
		t.Fatalf("without line: %v", err)
	}

	// Then the document is unchanged
	if got != doc {
		t.Errorf("doc = %s, want %s", got, doc)
	}
}

func TestWithPosition_SetsThatPositionAndKeepsTheRest(t *testing.T) {
	// Given a document with the positions a and b and the line a>b
	doc := `{"pos":{"a":[1,2],"b":[3,4]},"lines":{"a>b":` + line + `}}`

	// When setting the position of b to [10, 20]
	got, err := layout.WithPosition(doc, "b", []byte(`[10, 20]`))
	if err != nil {
		t.Fatalf("with position: %v", err)
	}

	// Then only b's position changed
	if want := `{"pos":{"a":[1,2],"b":[10,20]},"lines":{"a>b":` + line + `}}`; got != want {
		t.Errorf("doc = %s, want %s", got, want)
	}
}

func TestWithPosition_StartsFromTheEmptyLayoutWhenNothingIsStored(t *testing.T) {
	// Given no stored document
	doc := ""

	// When setting the position of a
	got, err := layout.WithPosition(doc, "a", []byte(`[1,2]`))
	if err != nil {
		t.Fatalf("with position: %v", err)
	}

	// Then the document holds just that position
	if want := `{"pos":{"a":[1,2]},"lines":{}}`; got != want {
		t.Errorf("doc = %s, want %s", got, want)
	}
}

func TestWithPosition_RefusesAnInvalidPointWithItsReason(t *testing.T) {
	cases := []struct {
		name, body, reason string
	}{
		{"point with 3 numbers", `[1,2,3]`, "a point must have exactly 2 numbers"},
		{"coordinate of 200000", `[200000,2]`, "coordinates must be finite numbers between -100000 and 100000"},
		{"null coordinate", `[null,2]`, "coordinates must be finite numbers between -100000 and 100000"},
		{"null", `null`, "a point must have exactly 2 numbers"},
		{"two JSON values", `[1,2][3,4]`, "malformed position: more than one JSON value"},
		{"an object", `{"x":1}`, "malformed position: cannot unmarshal object into Go value of type []*float64"},
		{"body over 256 KB", `[1,2]` + strings.Repeat(" ", 262144), "position is larger than 256 KB"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given a stored document
			doc := `{"pos":{"a":[1,2]},"lines":{}}`

			// When setting a position with a(n) <case>
			_, err := layout.WithPosition(doc, "a", []byte(tc.body))

			// Then it is refused with the reason
			var refusal *layout.RefusalError
			if !errors.As(err, &refusal) {
				t.Fatalf("err = %v, want a refusal", err)
			}
			if refusal.Reason != tc.reason {
				t.Errorf("reason = %q, want %q", refusal.Reason, tc.reason)
			}
		})
	}
}

func TestWithLine_SetsThatLineAndKeepsTheRest(t *testing.T) {
	// Given a document with a position and the lines a>b and b>c
	doc := `{"pos":{"a":[1,2]},"lines":{"a>b":` + line + `,"b>c":` + line + `}}`
	shaped := `{"c":[[5,6]],"a0":{"side":"r","t":0.25},"a1":{"side":"b","t":1}}`

	// When setting the line a>b
	got, err := layout.WithLine(doc, "a>b", []byte(shaped))
	if err != nil {
		t.Fatalf("with line: %v", err)
	}

	// Then only the line a>b changed
	if want := `{"pos":{"a":[1,2]},"lines":{"a>b":` + shaped + `,"b>c":` + line + `}}`; got != want {
		t.Errorf("doc = %s, want %s", got, want)
	}
}

func TestWithLine_RefusesAnInvalidLineWithItsReason(t *testing.T) {
	anchor := `{"side":"t","t":0.5}`
	body := func(c, a0, a1 string) string { return `{"c":` + c + `,"a0":` + a0 + `,"a1":` + a1 + `}` }
	cases := []struct {
		name, body, reason string
	}{
		{"point with 3 numbers", body("[[1,2,3]]", anchor, anchor), "a point must have exactly 2 numbers"},
		{
			"coordinate of 200000", body("[[200000,0]]", anchor, anchor),
			"coordinates must be finite numbers between -100000 and 100000",
		},
		{"side x", body("[]", `{"side":"x","t":0.5}`, anchor), "a0 side must be one of l, r, t, b"},
		{"t of 1.5", body("[]", anchor, `{"side":"l","t":1.5}`), "a1 t must be between 0 and 1"},
		{"missing a1", `{"c":[],"a0":` + anchor + `}`, "line a>b must have c, a0 and a1"},
		{"unknown field", `{"c":[],"a0":` + anchor + `,"a1":` + anchor + `,"color":"red"}`, `malformed line: unknown field "color"`},
		{"two JSON values", body("[]", anchor, anchor) + body("[]", anchor, anchor), "malformed line: more than one JSON value"},
		{"null", `null`, "line a>b must have c, a0 and a1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given a stored document
			doc := `{"pos":{},"lines":{"a>b":` + line + `}}`

			// When setting the line a>b with a(n) <case>
			_, err := layout.WithLine(doc, "a>b", []byte(tc.body))

			// Then it is refused with the reason
			var refusal *layout.RefusalError
			if !errors.As(err, &refusal) {
				t.Fatalf("err = %v, want a refusal", err)
			}
			if refusal.Reason != tc.reason {
				t.Errorf("reason = %q, want %q", refusal.Reason, tc.reason)
			}
		})
	}
}
