package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var layoutTime = time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)

func openLayoutStore(t *testing.T) *Store {
	t.Helper()
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	return s
}

func saveLayout(t *testing.T, s *Store, factory, layout string) {
	t.Helper()
	if err := s.SaveFactoryLayout(t.Context(), factory, layout, layoutTime); err != nil {
		t.Fatalf("save layout: %v", err)
	}
}

func readLayout(t *testing.T, s *Store, factory string) string {
	t.Helper()
	got, err := s.FactoryLayout(t.Context(), factory)
	if err != nil {
		t.Fatalf("read layout: %v", err)
	}
	return got
}

func TestFactoryLayout_FailsWithNotFoundWhenNothingIsStored(t *testing.T) {
	// Given a freshly migrated database
	s := openLayoutStore(t)

	// When reading the layout of core
	_, err := s.FactoryLayout(t.Context(), "core")

	// Then the error is ErrNotFound
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestSaveFactoryLayout_SecondSaveReplacesTheFirst(t *testing.T) {
	// Given a stored layout for core
	s := openLayoutStore(t)
	saveLayout(t, s, "core", `{"pos":{"a":[1,2]},"lines":{}}`)

	// When saving another for core
	saveLayout(t, s, "core", `{"pos":{"b":[3,4]},"lines":{}}`)

	// Then reading it returns the second document
	if got, want := readLayout(t, s, "core"), `{"pos":{"b":[3,4]},"lines":{}}`; got != want {
		t.Errorf("layout = %s, want %s", got, want)
	}
}

func TestSaveFactoryLayout_KeepsEachFactorysOwnDocument(t *testing.T) {
	// Given a stored layout for core
	s := openLayoutStore(t)
	saveLayout(t, s, "core", `{"pos":{"a":[1,2]},"lines":{}}`)

	// When reading the layout of beta
	_, err := s.FactoryLayout(t.Context(), "beta")

	// Then beta has none
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestDeleteFactoryLayout_ForgetsTheStoredDocument(t *testing.T) {
	// Given a stored layout for core
	s := openLayoutStore(t)
	saveLayout(t, s, "core", `{"pos":{},"lines":{}}`)

	// When deleting it
	if err := s.DeleteFactoryLayout(t.Context(), "core"); err != nil {
		t.Fatalf("delete layout: %v", err)
	}

	// Then reading it fails with ErrNotFound
	if _, err := s.FactoryLayout(t.Context(), "core"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestUpdateFactoryLayout_StoresWhatTheChangeMakesOfTheDocument(t *testing.T) {
	// Given a stored layout for core
	s := openLayoutStore(t)
	saveLayout(t, s, "core", `{"pos":{"a":[1,2]},"lines":{}}`)

	// When updating it with a change that rewrites a to b
	err := s.UpdateFactoryLayout(t.Context(), "core", layoutTime, func(doc string) (string, error) {
		return strings.ReplaceAll(doc, `"a"`, `"b"`), nil
	})
	if err != nil {
		t.Fatalf("update layout: %v", err)
	}

	// Then the stored document is the changed one
	if got, want := readLayout(t, s, "core"), `{"pos":{"b":[1,2]},"lines":{}}`; got != want {
		t.Errorf("layout = %s, want %s", got, want)
	}
}

func TestUpdateFactoryLayout_StoresWhatTheChangeMakesOfNothingWhenNothingIsStored(t *testing.T) {
	// Given a freshly migrated database
	s := openLayoutStore(t)

	// When updating the layout of core with a change that makes a layout of the empty document
	var given string
	err := s.UpdateFactoryLayout(t.Context(), "core", layoutTime, func(doc string) (string, error) {
		given = doc
		return `{"pos":{"a":[1,2]},"lines":{}}`, nil
	})
	if err != nil {
		t.Fatalf("update layout: %v", err)
	}

	// Then the change got "" and core has the layout it made
	if given != "" {
		t.Errorf("change got %q, want \"\"", given)
	}
	if got, want := readLayout(t, s, "core"), `{"pos":{"a":[1,2]},"lines":{}}`; got != want {
		t.Errorf("layout = %s, want %s", got, want)
	}
}

func TestUpdateFactoryLayout_StoresNothingWhenTheChangeKeepsNothing(t *testing.T) {
	// Given a freshly migrated database
	s := openLayoutStore(t)

	// When updating the layout of core with a change that answers its input
	err := s.UpdateFactoryLayout(t.Context(), "core", layoutTime, func(doc string) (string, error) {
		return doc, nil
	})
	if err != nil {
		t.Fatalf("update layout: %v", err)
	}

	// Then core still has no layout
	if _, err := s.FactoryLayout(t.Context(), "core"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestUpdateFactoryLayout_KeepsTheDocumentWhenTheChangeFails(t *testing.T) {
	// Given a stored layout for core
	s := openLayoutStore(t)
	saveLayout(t, s, "core", `{"pos":{"a":[1,2]},"lines":{}}`)
	broken := errors.New("broken")

	// When updating it with a change that fails
	err := s.UpdateFactoryLayout(t.Context(), "core", layoutTime, func(string) (string, error) {
		return "", broken
	})

	// Then the update fails with that error and the stored document is unchanged
	if !errors.Is(err, broken) {
		t.Errorf("err = %v, want broken", err)
	}
	if got, want := readLayout(t, s, "core"), `{"pos":{"a":[1,2]},"lines":{}}`; got != want {
		t.Errorf("layout = %s, want %s", got, want)
	}
}
