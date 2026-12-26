package httpapi_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

const (
	storedLayout = `{"pos":{"intake":[10,20.5],"review":[300,40]},"lines":{"intake>review":{"c":[[150,30]],` +
		`"a0":{"side":"r","t":0.25},"a1":{"side":"l","t":0.75}}}}`
	emptyLayout = `{"pos":{},"lines":{}}`
	otherLine   = `{"c":[],"a0":{"side":"t","t":0.5},"a1":{"side":"b","t":0.5}}`
)

func sendAuthed(t *testing.T, f fixture, method, path, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, f.server.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	cookie := sessionCookie(t, f.server)
	req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	resp, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s %s: %v", method, path, err)
	}
	return resp.StatusCode, strings.TrimSpace(string(answer))
}

func putLayout(t *testing.T, f fixture, body string) {
	t.Helper()
	if code, answer := sendAuthed(t, f, http.MethodPut, "/api/factories/full/layout", body); code != http.StatusOK {
		t.Fatalf("PUT layout = %d %s, want 200", code, answer)
	}
}

// layoutOf answers the layout GET returns for key, decoded so that number spellings do not matter.
func layoutOf(t *testing.T, f fixture, key string) any {
	t.Helper()
	code, body := getAuthed(t, f, "/api/factories/"+key+"/layout")
	if code != http.StatusOK {
		t.Fatalf("GET layout = %d %s, want 200", code, body)
	}
	return decodeJSON(t, body)
}

func decodeJSON(t *testing.T, body string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return v
}

func TestGetLayout_AnswersTheEmptyLayoutWhenNothingIsStored(t *testing.T) {
	t.Parallel()

	// Given a factory with no stored layout
	f := newFactoriesServer(t)

	// When getting its layout
	got := layoutOf(t, f, "full")

	// Then it is the empty layout
	if diff := cmp.Diff(decodeJSON(t, emptyLayout), got); diff != "" {
		t.Errorf("layout (-want +got):\n%s", diff)
	}
}

func TestPutLayout_AnswersTheStoredLayoutWhichGetThenReturns(t *testing.T) {
	t.Parallel()

	// Given a factory with no stored layout
	f := newFactoriesServer(t)

	// When putting a layout
	code, answer := sendAuthed(t, f, http.MethodPut, "/api/factories/full/layout", storedLayout)

	// Then it answers 200 with the layout, and the get returns exactly that layout
	if code != http.StatusOK {
		t.Fatalf("PUT = %d %s, want 200", code, answer)
	}
	want := decodeJSON(t, storedLayout)
	if diff := cmp.Diff(want, decodeJSON(t, answer)); diff != "" {
		t.Errorf("PUT answer (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(want, layoutOf(t, f, "full")); diff != "" {
		t.Errorf("GET layout (-want +got):\n%s", diff)
	}
}

func TestPutLayout_ReplacesTheStoredLayoutWhole(t *testing.T) {
	t.Parallel()

	// Given a stored layout
	f := newFactoriesServer(t)
	putLayout(t, f, storedLayout)
	second := `{"pos":{"merge":[1,2]},"lines":{}}`

	// When putting a second one
	putLayout(t, f, second)

	// Then the get returns the second and nothing of the first
	if diff := cmp.Diff(decodeJSON(t, second), layoutOf(t, f, "full")); diff != "" {
		t.Errorf("layout (-want +got):\n%s", diff)
	}
}

func TestPutLayout_LeavesOtherFactoriesEmpty(t *testing.T) {
	t.Parallel()

	// Given a layout stored for full
	f := newFactoriesServer(t)
	putLayout(t, f, storedLayout)

	// When getting the layout of assembly
	got := layoutOf(t, f, "assembly")

	// Then assembly has the empty layout
	if diff := cmp.Diff(decodeJSON(t, emptyLayout), got); diff != "" {
		t.Errorf("layout (-want +got):\n%s", diff)
	}
}

func TestPutLayout_KeepsEntriesForStationsTheDefinitionLacks(t *testing.T) {
	t.Parallel()

	// Given a layout for stations ghost and phantom, which the definition does not have
	f := newFactoriesServer(t)
	stray := `{"pos":{"ghost":[-5,7.25]},"lines":{"ghost>phantom":` + otherLine + `}}`

	// When putting it
	putLayout(t, f, stray)

	// Then the get returns it unchanged
	if diff := cmp.Diff(decodeJSON(t, stray), layoutOf(t, f, "full")); diff != "" {
		t.Errorf("layout (-want +got):\n%s", diff)
	}
}

func TestPutLayout_RefusesAnInvalidLayoutWith400AndKeepsTheStoredOne(t *testing.T) {
	t.Parallel()

	anchor := `{"side":"t","t":0.5}`
	line := func(c, a0, a1 string) string {
		return `{"pos":{},"lines":{"a>b":{"c":` + c + `,"a0":` + a0 + `,"a1":` + a1 + `}}}`
	}
	cases := []struct {
		name, body, reason string
	}{
		{
			"body over 256 KB", `{"pos":{"` + strings.Repeat("a", 262144) + `":[1,2]},"lines":{}}`,
			"layout is larger than 256 KB",
		},
		{"unknown field", `{"pos":{},"lines":{},"extra":1}`, `malformed layout: unknown field "extra"`},
		{
			"unknown line field", `{"pos":{},"lines":{"a>b":{"c":[],"a0":` + anchor + `,"a1":` + anchor + `,"color":"red"}}}`,
			`malformed layout: unknown field "color"`,
		},
		{"unknown anchor field", line("[]", `{"side":"t","t":0,"w":1}`, anchor), `malformed layout: unknown field "w"`},
		{"position with 3 numbers", `{"pos":{"a":[1,2,3]},"lines":{}}`, "a point must have exactly 2 numbers"},
		{"line point with 3 numbers", line("[[1,2,3]]", anchor, anchor), "a point must have exactly 2 numbers"},
		{
			"null coordinate", `{"pos":{"a":[null,2]},"lines":{}}`,
			"coordinates must be finite numbers between -100000 and 100000",
		},
		{
			"coordinate of 100001", `{"pos":{"a":[100001,2]},"lines":{}}`,
			"coordinates must be finite numbers between -100000 and 100000",
		},
		{
			"line point below -100000", line("[[-100001,0]]", anchor, anchor),
			"coordinates must be finite numbers between -100000 and 100000",
		},
		{"side x", line("[]", `{"side":"x","t":0.5}`, anchor), "a0 side must be one of l, r, t, b"},
		{"anchor t of 1.5", line("[]", anchor, `{"side":"l","t":1.5}`), "a1 t must be between 0 and 1"},
		{"anchor t of -0.1", line("[]", `{"side":"l","t":-0.1}`, anchor), "a0 t must be between 0 and 1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Given a stored layout
			f := newFactoriesServer(t)
			putLayout(t, f, storedLayout)

			// When putting a body with a(n) <case>
			code, answer := sendAuthed(t, f, http.MethodPut, "/api/factories/full/layout", tc.body)

			// Then it answers 400 with the reason, and the get returns the stored layout unchanged
			if code != http.StatusBadRequest {
				t.Errorf("PUT = %d, want 400", code)
			}
			if diff := cmp.Diff(map[string]any{"error": tc.reason}, decodeJSON(t, answer)); diff != "" {
				t.Errorf("PUT answer (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(decodeJSON(t, storedLayout), layoutOf(t, f, "full")); diff != "" {
				t.Errorf("layout (-want +got):\n%s", diff)
			}
		})
	}
}

func TestDeleteLayoutLine_RemovesThatLineAndKeepsThePositionsAndOtherLines(t *testing.T) {
	t.Parallel()

	// Given a stored layout with the lines intake>review and review>intake
	f := newFactoriesServer(t)
	two := `{"pos":{"intake":[10,20.5]},"lines":{"intake>review":` + otherLine + `,"review>intake":` + otherLine + `}}`
	putLayout(t, f, two)

	// When deleting the line intake>review, sent as intake%3Ereview
	code, _ := sendAuthed(t, f, http.MethodDelete, "/api/factories/full/layout/lines/intake%3Ereview", "")

	// Then it answers 204, and the position and the line review>intake remain
	if code != http.StatusNoContent {
		t.Errorf("DELETE = %d, want 204", code)
	}
	want := decodeJSON(t, `{"pos":{"intake":[10,20.5]},"lines":{"review>intake":`+otherLine+`}}`)
	if diff := cmp.Diff(want, layoutOf(t, f, "full")); diff != "" {
		t.Errorf("layout (-want +got):\n%s", diff)
	}
}

func TestDeleteLayoutLine_Answers204AndKeepsTheLayoutWhenTheLineIsNotStored(t *testing.T) {
	t.Parallel()

	// Given a stored layout without the line x>y
	f := newFactoriesServer(t)
	putLayout(t, f, storedLayout)

	// When deleting the line x>y
	code, _ := sendAuthed(t, f, http.MethodDelete, "/api/factories/full/layout/lines/x%3Ey", "")

	// Then it answers 204 and the layout is unchanged
	if code != http.StatusNoContent {
		t.Errorf("DELETE = %d, want 204", code)
	}
	if diff := cmp.Diff(decodeJSON(t, storedLayout), layoutOf(t, f, "full")); diff != "" {
		t.Errorf("layout (-want +got):\n%s", diff)
	}
}

func TestDeleteLayoutLine_Answers204AndStoresNothingWhenNothingIsStored(t *testing.T) {
	t.Parallel()

	// Given a factory with no stored layout
	f := newFactoriesServer(t)

	// When deleting the line a>b
	code, _ := sendAuthed(t, f, http.MethodDelete, "/api/factories/full/layout/lines/a%3Eb", "")

	// Then it answers 204 and the layout is still the empty one
	if code != http.StatusNoContent {
		t.Errorf("DELETE = %d, want 204", code)
	}
	if diff := cmp.Diff(decodeJSON(t, emptyLayout), layoutOf(t, f, "full")); diff != "" {
		t.Errorf("layout (-want +got):\n%s", diff)
	}
}

func TestPutLayoutPosition_ChangesOnlyThatPosition(t *testing.T) {
	t.Parallel()

	// Given a stored layout with the positions intake and review and the line intake>review
	f := newFactoriesServer(t)
	putLayout(t, f, storedLayout)

	// When putting [10, 20] as the position of review
	code, answer := sendAuthed(t, f, http.MethodPut, "/api/factories/full/layout/pos/review", `[10, 20]`)

	// Then it answers 200 with the whole layout, in which only review's position changed, and the get returns it
	if code != http.StatusOK {
		t.Fatalf("PUT = %d %s, want 200", code, answer)
	}
	want := decodeJSON(t, `{"pos":{"intake":[10,20.5],"review":[10,20]},"lines":{"intake>review":{"c":[[150,30]],`+
		`"a0":{"side":"r","t":0.25},"a1":{"side":"l","t":0.75}}}}`)
	if diff := cmp.Diff(want, decodeJSON(t, answer)); diff != "" {
		t.Errorf("PUT answer (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(want, layoutOf(t, f, "full")); diff != "" {
		t.Errorf("layout (-want +got):\n%s", diff)
	}
}

func TestPutLayoutLine_ChangesOnlyThatLine(t *testing.T) {
	t.Parallel()

	// Given a stored layout with the line intake>review and the line a>b
	f := newFactoriesServer(t)
	two := `{"pos":{"intake":[10,20.5]},"lines":{"intake>review":` + otherLine + `,"a>b":` + otherLine + `}}`
	putLayout(t, f, two)
	shaped := `{"c":[[1,2],[3,4]],"a0":{"side":"r","t":0.25},"a1":{"side":"l","t":1}}`

	// When putting a new shape for the line a>b, sent as a%3Eb
	code, answer := sendAuthed(t, f, http.MethodPut, "/api/factories/full/layout/lines/a%3Eb", shaped)

	// Then it answers 200 with the whole layout, in which only the line a>b changed, and the get returns it
	if code != http.StatusOK {
		t.Fatalf("PUT = %d %s, want 200", code, answer)
	}
	want := decodeJSON(t, `{"pos":{"intake":[10,20.5]},"lines":{"intake>review":`+otherLine+`,"a>b":`+shaped+`}}`)
	if diff := cmp.Diff(want, decodeJSON(t, answer)); diff != "" {
		t.Errorf("PUT answer (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(want, layoutOf(t, f, "full")); diff != "" {
		t.Errorf("layout (-want +got):\n%s", diff)
	}
}

func TestPutLayoutItem_CreatesTheLayoutWithJustThatEntryWhenNothingIsStored(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, path, body, want string
	}{
		{"position", "/api/factories/full/layout/pos/review", `[10,20]`, `{"pos":{"review":[10,20]},"lines":{}}`},
		{"line", "/api/factories/full/layout/lines/a%3Eb", otherLine, `{"pos":{},"lines":{"a>b":` + otherLine + `}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Given a factory with no stored layout
			f := newFactoriesServer(t)

			// When putting one <case>
			code, answer := sendAuthed(t, f, http.MethodPut, tc.path, tc.body)

			// Then it answers 200 and the stored layout holds just that entry
			if code != http.StatusOK {
				t.Fatalf("PUT = %d %s, want 200", code, answer)
			}
			if diff := cmp.Diff(decodeJSON(t, tc.want), layoutOf(t, f, "full")); diff != "" {
				t.Errorf("layout (-want +got):\n%s", diff)
			}
		})
	}
}

func TestPutLayoutItem_RefusesABadBodyWith400AndKeepsTheStoredLayoutByteForByte(t *testing.T) {
	t.Parallel()

	anchor := `{"side":"t","t":0.5}`
	line := func(c, a0, a1 string) string { return `{"c":` + c + `,"a0":` + a0 + `,"a1":` + a1 + `}` }
	const pos, lines = "/api/factories/full/layout/pos/review", "/api/factories/full/layout/lines/a%3Eb"
	const outOfRange = "coordinates must be finite numbers between -100000 and 100000"
	cases := []struct {
		name, path, body, reason string
	}{
		{"position with 3 numbers", pos, `[1,2,3]`, "a point must have exactly 2 numbers"},
		{"position coordinate of 200000", pos, `[200000,2]`, outOfRange},
		{"position as two JSON values", pos, `[1,2] [3,4]`, "malformed position: more than one JSON value"},
		{"line point with 3 numbers", lines, line("[[1,2,3]]", anchor, anchor), "a point must have exactly 2 numbers"},
		{"line coordinate of 200000", lines, line("[[0,200000]]", anchor, anchor), outOfRange},
		{"side x", lines, line("[]", `{"side":"x","t":0.5}`, anchor), "a0 side must be one of l, r, t, b"},
		{"t of 1.5", lines, line("[]", anchor, `{"side":"l","t":1.5}`), "a1 t must be between 0 and 1"},
		{"missing a1", lines, `{"c":[],"a0":` + anchor + `}`, "line a>b must have c, a0 and a1"},
		{
			"unknown field", lines, `{"c":[],"a0":` + anchor + `,"a1":` + anchor + `,"color":"red"}`,
			`malformed line: unknown field "color"`,
		},
		{
			"line as two JSON values", lines, line("[]", anchor, anchor) + line("[]", anchor, anchor),
			"malformed line: more than one JSON value",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Given a stored layout
			f := newFactoriesServer(t)
			putLayout(t, f, storedLayout)
			_, before := getAuthed(t, f, "/api/factories/full/layout")

			// When putting one entry with a(n) <case>
			code, answer := sendAuthed(t, f, http.MethodPut, tc.path, tc.body)

			// Then it answers 400 with the reason, and the stored layout is byte for byte unchanged
			if code != http.StatusBadRequest {
				t.Errorf("PUT = %d, want 400", code)
			}
			if diff := cmp.Diff(map[string]any{"error": tc.reason}, decodeJSON(t, answer)); diff != "" {
				t.Errorf("PUT answer (-want +got):\n%s", diff)
			}
			if _, after := getAuthed(t, f, "/api/factories/full/layout"); after != before {
				t.Errorf("layout = %s, want %s", after, before)
			}
		})
	}
}

func TestDeleteLayout_Answers204AndTheGetThenReturnsTheEmptyLayout(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		stored string
	}{
		{"with a stored layout", storedLayout},
		{"with nothing stored", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Given a factory with or without a stored layout
			f := newFactoriesServer(t)
			if tc.stored != "" {
				putLayout(t, f, tc.stored)
			}

			// When deleting its layout
			code, _ := sendAuthed(t, f, http.MethodDelete, "/api/factories/full/layout", "")

			// Then it answers 204 and the get returns the empty layout
			if code != http.StatusNoContent {
				t.Errorf("DELETE = %d, want 204", code)
			}
			if diff := cmp.Diff(decodeJSON(t, emptyLayout), layoutOf(t, f, "full")); diff != "" {
				t.Errorf("layout (-want +got):\n%s", diff)
			}
		})
	}
}

func TestLayout_AnswersAnUnknownKeyWith404(t *testing.T) {
	t.Parallel()

	cases := []struct {
		method, path, body string
	}{
		{http.MethodGet, "/api/factories/nope/layout", ""},
		{http.MethodPut, "/api/factories/nope/layout", storedLayout},
		{http.MethodDelete, "/api/factories/nope/layout", ""},
		{http.MethodDelete, "/api/factories/nope/layout/lines/a%3Eb", ""},
		{http.MethodPut, "/api/factories/nope/layout/pos/review", `[1,2]`},
		{http.MethodPut, "/api/factories/nope/layout/lines/a%3Eb", otherLine},
		{http.MethodGet, "/api/factories/Not%20A%20Key/layout", ""},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			t.Parallel()

			// Given the factories full and assembly
			f := newFactoriesServer(t)

			// When sending the request for an unknown key
			code, _ := sendAuthed(t, f, tc.method, tc.path, tc.body)

			// Then it answers 404
			if code != http.StatusNotFound {
				t.Errorf("%s %s = %d, want 404", tc.method, tc.path, code)
			}
		})
	}
}
