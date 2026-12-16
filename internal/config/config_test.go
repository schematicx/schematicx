package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestLoad_ReadsBackWhatWriteWrote(t *testing.T) {
	// Given a config written to a file
	path := filepath.Join(t.TempDir(), "config.yaml")
	want := Config{
		Repos:           []Repo{{Path: "/srv/widgets", GitHub: "acme/widgets"}},
		Definition:      "/srv/home/definition",
		Listen:          "127.0.0.1:5000",
		SessionIdleDays: 30,
	}
	if err := Write(path, want); err != nil {
		t.Fatalf("write: %v", err)
	}

	// When loading it
	got, err := Load(path)
	// Then it holds the same values
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("config (-want +got):\n%s", diff)
	}
}

func TestLoad_FillsTheDefaultsForMissingListenAndIdleDays(t *testing.T) {
	// Given a config file without listen or session_idle_days
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("definition: /srv/home/definition\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	got, err := Load(path)
	// Then listen and session_idle_days are the defaults
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	want := Config{Definition: "/srv/home/definition", Listen: "127.0.0.1:4600", SessionIdleDays: 90}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("config (-want +got):\n%s", diff)
	}
}

func TestLoad_RejectsAnUnknownKeyNamingTheFile(t *testing.T) {
	// Given a config file with a misspelled key
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("lisen: 127.0.0.1:1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// When loading it
	_, err := Load(path)

	// Then it fails naming the file
	if err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("load error = %v, want one naming %s", err, path)
	}
}
