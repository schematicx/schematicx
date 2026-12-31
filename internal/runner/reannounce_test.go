package runner_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/runner"
)

// announcementJobs is drainingJobs that also keeps every announcement it was sent, in order.
type announcementJobs struct {
	*drainingJobs

	mu   sync.Mutex
	sent []runner.Announcement
}

func (a *announcementJobs) Announce(ctx context.Context, holder string, an runner.Announcement) error {
	a.mu.Lock()
	a.sent = append(a.sent, an)
	a.mu.Unlock()
	return a.drainingJobs.Announce(ctx, holder, an)
}

func (a *announcementJobs) announcements() []runner.Announcement {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]runner.Announcement(nil), a.sent...)
}

func TestLocal_AnnouncesItselfAgainSoARestartedEngineKnowsIt(t *testing.T) {
	// Given a local runner of 2 places that announces itself every 5 ms, as an engine restarted since its first
	// announcement knows it only from a later one
	jobs := &announcementJobs{drainingJobs: newDrainingJobs(runner.TurnRequest{})}
	jobs.takes = 1
	local := &runner.Local{Jobs: jobs, Work: &runner.Work{Home: t.TempDir()}, Places: 2, AnnounceEvery: 5 * time.Millisecond}
	ctx, cancel := context.WithCancel(t.Context())
	returned := make(chan error, 1)
	go func() { returned <- local.Run(ctx) }()

	// When it has run until it sent three announcements
	waitUntil(t, "a third announcement", func() bool { return len(jobs.announcements()) >= 3 })
	cancel()
	if err := <-returned; err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Then each later announcement is the first one again, of the same session and places
	sent := jobs.announcements()
	for i, a := range sent[1:] {
		if diff := cmp.Diff(sent[0], a); diff != "" {
			t.Errorf("announcement %d (-first +got):\n%s", i+2, diff)
		}
	}
}
