package engine_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
)

// noRepoItem is a work item with no repo yet and no ticket, at the station plan.
func noRepoItem() factory.WorkItem {
	return factory.WorkItem{
		Factory: "gizmo", Letter: "G", Title: "Label the button", Station: "plan", CreatedAt: now.Add(-time.Minute),
	}
}

// pushFile commits a file name holding content onto main of the bare origin and gives the new commit.
func pushFile(t *testing.T, origin, name, content string) string {
	t.Helper()
	work := t.TempDir()
	gitIn(t, work, "clone", "--quiet", origin, ".")
	if err := os.WriteFile(filepath.Join(work, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, work, "add", name)
	gitIn(t, work, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "-m", "add "+name)
	gitIn(t, work, "push", "--quiet", "origin", "HEAD:main")
	return strings.TrimSpace(gitIn(t, work, "rev-parse", "HEAD"))
}

func TestRunOnce_RunsAWorkItemWithNoRepoOnACheckoutOfEachServedRepoAndMakesNoBranch(t *testing.T) {
	t.Parallel()

	// Given G-1 with no repo at a station plan listing Read and Grep, two served repos acme/widgets and acme/other
	// whose origins' mains hold widgets.txt and other.txt, and a claude that records the files in its folder
	item := noRepoItem()
	f := newFixtureForItem(t, "", item, nil)
	widgetsHead := pushFile(t, f.origin, "widgets.txt", "widgets")
	otherOrigin := t.TempDir()
	gitIn(t, otherOrigin, "init", "--quiet", "--bare", "--initial-branch=main")
	gitIn(t, f.clone, "push", "--quiet", otherOrigin, "main")
	otherHead := pushFile(t, otherOrigin, "other.txt", "other")
	work := workOf(t, f.engine)
	work.Clones = append(work.Clones, f.gateway.clone("acme/other", otherOrigin, ""))
	f.engine.Repos = work.Repos()
	f.engine.Definition = definition.Fixed(factory.Definition{Factories: []factory.Factory{{
		Key: "gizmo", Letter: "G", Model: "claude-opus-5-5",
		Stations: []factory.Station{{
			Name: "plan", StartsOn: factory.StartsOn{Label: "ready"},
			Tools: []factory.Tool{{Name: "Read"}, {Name: "Grep"}},
			Next:  factory.Next{Station: factory.End}, Prompt: "Choose the repo.",
		}},
	}}})
	out := t.TempDir()
	fakeClaude(t, f.engine, `find . -name .git -prune -o -type f -print | sort > '`+out+`/files'
git -C Acme/Widgets rev-parse HEAD > '`+out+`/widgets'
git -C acme/other rev-parse HEAD > '`+out+`/other'`)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done, its folder held each served repo at its origin's main and is gone, and no branch is recorded
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunDone {
		t.Fatalf("run = %+v, want done", d.Run)
	}
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(data))
	}
	if diff := cmp.Diff("./Acme/Widgets/widgets.txt\n./acme/other/other.txt", read("files")); diff != "" {
		t.Errorf("files in the run's folder (-want +got):\n%s", diff)
	}
	if got := read("widgets"); got != widgetsHead {
		t.Errorf("Acme/Widgets HEAD = %s, want origin's main %s", got, widgetsHead)
	}
	if got := read("other"); got != otherHead {
		t.Errorf("acme/other HEAD = %s, want origin's main %s", got, otherHead)
	}
	if _, err := os.Stat(work.ReadPath(d.Run.ID)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the run's read folder: %v, want it gone", err)
	}
	if made, err := f.store.BranchMade(t.Context(), d.Run.ID); err != nil || made {
		t.Errorf("branch made = %v, %v, want none", made, err)
	}
	if d.Item.Repo != "" {
		t.Errorf("work item repo = %q, want none", d.Item.Repo)
	}
}
