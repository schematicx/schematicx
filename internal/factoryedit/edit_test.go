package factoryedit_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/schematicx/schematicx/internal/factoryedit"
)

func TestCheck_RefusesAKeyThatLeavesTheFactoriesFolderAsAnUnknownFactory(t *testing.T) {
	// Given a definition folder with a factories folder, and beside it a folder x shaped like a factory
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "factories"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "x", "stations"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x", "stations", "build.md"), []byte("---\n---\nB.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	editor := factoryedit.New(dir, nil, nil, nil, t.TempDir(), nil)

	// When checking an edit of the key ../x
	_, err := editor.Check("../x", factoryedit.Edit{Deletes: []string{"factories/../x/stations/build.md"}})

	// Then it is refused as an unknown factory
	var refusal *factoryedit.RefusalError
	want := "unknown factory '../x': the definition folder has no factories/../x"
	if !errors.As(err, &refusal) || refusal.Kind != factoryedit.RefusedUnknownFactory || refusal.Message != want {
		t.Errorf("Check = %v, want a RefusedUnknownFactory refusal %q", err, want)
	}
}

func TestCheck_RefusesAKeyThatLeavesTheFactoriesFolderBeforeOpeningTheDefinitionFolder(t *testing.T) {
	// Given an editor whose definition folder does not exist, so any file lookup would fail
	editor := factoryedit.New(filepath.Join(t.TempDir(), "missing"), nil, nil, nil, t.TempDir(), nil)

	// When checking an edit of the key ../x
	_, err := editor.Check("../x", factoryedit.Edit{Deletes: []string{"factories/../x/stations/build.md"}})

	// Then it is refused as an unknown factory rather than failing on the missing folder
	var refusal *factoryedit.RefusalError
	if !errors.As(err, &refusal) || refusal.Kind != factoryedit.RefusedUnknownFactory {
		t.Errorf("Check = %v, want a RefusedUnknownFactory refusal", err)
	}
}
