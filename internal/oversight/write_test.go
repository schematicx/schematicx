package oversight_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/oversight"
	"github.com/schematicx/schematicx/internal/store"
	"github.com/schematicx/schematicx/internal/workitem"
)

// cancellingRunner retries by cancelling the call's context, as a client that disconnects once the retry is queued.
type cancellingRunner struct {
	oversight.Runner
	cancel context.CancelFunc
}

func (r cancellingRunner) Retry(context.Context, string, int, string) error {
	r.cancel()
	return nil
}

func TestWriteTool_RecordsHistoryWhenTheCallerGoesAwayAfterTheAction(t *testing.T) {
	// Given work item G-1 in a real store, and a retry after which the caller's context is cancelled
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "schematicx.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if _, err := s.InsertWorkItem(ctx, workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets", Issue: 7, Title: "Label the button", Body: "Do it.",
		Author: "octocat", IssueCreatedAt: at, Station: "implement", CreatedAt: at,
	}); err != nil {
		t.Fatal(err)
	}
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	def := definition.Fixed(definition.Definition{})
	tools := oversight.New(s, def, nil, cancellingRunner{cancel: cancel}, func() time.Time { return at }).
		For("My laptop", []string{"retry"})

	// When retry is called
	if _, err := tools.Call(callCtx, "retry", json.RawMessage(`{"ref":"G-1","reason":"PR #307 is merged"}`)); err != nil {
		t.Fatalf("retry = %v", err)
	}

	// Then the retry is in G-1's history all the same
	history, err := s.WorkItemHistory(ctx, "G", 1)
	if err != nil {
		t.Fatal(err)
	}
	texts := make([]string, 0, len(history))
	for _, h := range history {
		texts = append(texts, h.Text())
	}
	if diff := cmp.Diff([]string{"via My laptop: retried — PR #307 is merged"}, texts); diff != "" {
		t.Errorf("history (-want +got):\n%s", diff)
	}
}
