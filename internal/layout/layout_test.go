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
			var refusal *layout.Refusal
			if !errors.As(err, &refusal) {
				t.Fatalf("err = %v, want a *layout.Refusal", err)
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
