package gatewayjobs_test

import (
	"errors"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/gatewayjobs"
)

// announcedTo is a board served by a handler that sends each announcement of settings it gets to the channel.
func announcedTo(t *testing.T) (*httptest.Server, <-chan gatewayjobs.Settings) {
	t.Helper()
	board := gatewayjobs.NewBoard()
	h := gatewayjobs.NewHandler(board, key, slog.New(slog.DiscardHandler))
	got := make(chan gatewayjobs.Settings, 1)
	h.OnSettings = func(s gatewayjobs.Settings) { got <- s }
	server := httptest.NewServer(h)
	t.Cleanup(func() {
		board.Close()
		server.Close()
	})
	return server, got
}

func TestTaker_AnnouncesTheGatewaysSettingsToTheHandlersCallbackInTheirOrder(t *testing.T) {
	// Given a board's handler whose callback records the settings announced to it
	server, got := announcedTo(t)
	settings := gatewayjobs.Settings{
		Identities: []string{"zeta", "alpha"}, MayMerge: []string{"acme/widgets"},
		Repos: []string{"acme/widgets", "acme/gadgets"},
	}

	// When a taker holding the key announces the settings
	err := takerOf(server, server.URL).Announce(t.Context(), settings)
	// Then the callback got them as they were sent, the identities in their order
	if err != nil {
		t.Fatal(err)
	}
	select {
	case announced := <-got:
		if diff := cmp.Diff(settings, announced); diff != "" {
			t.Errorf("announced settings (-want +got):\n%s", diff)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the callback got no settings")
	}
}

func TestTaker_AnnouncementWithAWrongKeyIsRefusedAndNeverReachesTheCallback(t *testing.T) {
	// Given a board's handler whose callback records the settings announced to it
	server, got := announcedTo(t)
	taker := takerOf(server, server.URL)
	taker.Key = "another-key"

	// When a taker with another key announces settings
	err := taker.Announce(t.Context(), gatewayjobs.Settings{Repos: []string{"acme/widgets"}})

	// Then the call is refused and the callback got nothing
	if !errors.Is(err, gatewayjobs.ErrCallRefused) {
		t.Errorf("Announce = %v, want gatewayjobs.ErrCallRefused", err)
	}
	select {
	case s := <-got:
		t.Errorf("the callback got %+v, want nothing", s)
	default:
	}
}

func TestTaker_AnnouncesItsSettingsAgainToAnEngineThatStartedAgainBeforeTakingItsJob(t *testing.T) {
	// Given a taker that announced settings to an engine, and the engine started again with a job on its board,
	// knowing no settings
	first, _ := announcedTo(t)
	taker := takerOf(first, first.URL)
	settings := gatewayjobs.Settings{Identities: []string{"altair"}, Repos: []string{"acme/widgets"}}
	if err := taker.Announce(t.Context(), settings); err != nil {
		t.Fatal(err)
	}
	board := gatewayjobs.NewBoard()
	h := gatewayjobs.NewHandler(board, key, slog.New(slog.DiscardHandler))
	got := make(chan gatewayjobs.Settings, 1)
	h.OnSettings = func(s gatewayjobs.Settings) { got <- s }
	again := httptest.NewServer(h)
	t.Cleanup(func() {
		board.Close()
		again.Close()
	})
	send(t.Context(), board, "GET", "/gateway/v1/login", "")
	taker.BaseURL = again.URL

	// When the taker takes a job from the engine that started again
	job, ok, err := taker.Take(t.Context())

	// Then the engine got the settings again before the taker got the job
	if err != nil || !ok || job.Path != "/gateway/v1/login" {
		t.Fatalf("Take = %+v, %t, %v; want the waiting job", job, ok, err)
	}
	select {
	case announced := <-got:
		if diff := cmp.Diff(settings, announced); diff != "" {
			t.Errorf("settings announced again (-want +got):\n%s", diff)
		}
	default:
		t.Error("the engine that started again got no settings, want them announced again")
	}
}

func TestHandler_RefusesATakeUntilTheGatewayAnnouncedItsSettings(t *testing.T) {
	// Given a board's handler that wants the gateway's settings, and a taker that announced none
	server, _ := announcedTo(t)

	// When the taker takes a job
	_, ok, err := takerOf(server, server.URL).Take(t.Context())

	// Then the take is refused
	if ok || !errors.Is(err, gatewayjobs.ErrCallRefused) {
		t.Errorf("Take = %t, %v; want it refused with gatewayjobs.ErrCallRefused", ok, err)
	}
}
