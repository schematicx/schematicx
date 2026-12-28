package runner_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/runner"
)

func TestPrepareDesignFolder_AddsTheDesignFolderToInfoExcludeOnce(t *testing.T) {
	t.Parallel()

	// Given a spawn's checkout whose info/exclude ends without a newline
	home := t.TempDir()
	f := &runner.Folders{Home: home}
	dir := f.Path("G-7", 3)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, []string{"init", "--quiet"})
	exclude := filepath.Join(dir, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exclude, []byte("*.log"), 0o600); err != nil {
		t.Fatal(err)
	}

	// When preparing the design folder twice
	for range 2 {
		if err := f.PrepareDesignFolder(t.Context(), "G-7", 3); err != nil {
			t.Fatalf("prepare design folder: %v", err)
		}
	}

	// Then info/exclude lists /design/ once, on its own line, and the design folder is there
	data, err := os.ReadFile(exclude)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff("*.log\n/design/\n", string(data)); diff != "" {
		t.Errorf("info/exclude (-want +got):\n%s", diff)
	}
	if info, err := os.Stat(filepath.Join(dir, "design")); err != nil || !info.IsDir() {
		t.Errorf("design folder: %v, want a folder", err)
	}
}

func TestSaveDesignFile_WritesTheFileToTheDesignFolder(t *testing.T) {
	t.Parallel()

	// Given the work item's checkout with its design folder prepared
	home := t.TempDir()
	f := &runner.Folders{Home: home}
	dir := f.Path("G-8", 0)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, []string{"init", "--quiet"})
	if err := f.PrepareDesignFolder(t.Context(), "G-8", 0); err != nil {
		t.Fatal(err)
	}

	// When saving a design file
	err := f.SaveDesignFile("G-8", 0, "app.html", []byte("<html></html>"))
	// Then the design folder holds it
	if err != nil {
		t.Fatalf("save design file: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "design", "app.html"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "<html></html>" {
		t.Errorf("app.html = %q, want %q", got, "<html></html>")
	}
}

func TestSaveDesignFile_LeavesNothingInTheDesignFolderWhenTheSaveFails(t *testing.T) {
	t.Parallel()

	// Given a design folder where the file's name is taken by a folder, so it cannot be renamed into place
	home := t.TempDir()
	f := &runner.Folders{Home: home}
	dir := f.Path("G-9", 2)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, []string{"init", "--quiet"})
	if err := f.PrepareDesignFolder(t.Context(), "G-9", 2); err != nil {
		t.Fatal(err)
	}
	taken := filepath.Join(dir, "design", "app.html")
	if err := os.MkdirAll(filepath.Join(taken, "inside"), 0o755); err != nil {
		t.Fatal(err)
	}

	// When saving a design file of that name
	err := f.SaveDesignFile("G-9", 2, "app.html", []byte("<html></html>"))

	// Then it fails and the design folder holds only what was there before
	if err == nil {
		t.Fatal("save design file error = nil, want one")
	}
	entries, err := os.ReadDir(filepath.Join(dir, "design"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if diff := cmp.Diff([]string{"app.html"}, names); diff != "" {
		t.Errorf("design folder (-want +got):\n%s", diff)
	}
}
