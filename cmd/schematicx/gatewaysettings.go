package main

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/gatewayjobs"
)

// gatewaySettings are the settings of the gateway `schematicx start` runs in its own program, from config.yaml.
func gatewaySettings(cfg config.Config) gateway.Settings {
	return gateway.Settings{
		Identities: cfg.Identities, IdentityOrder: cfg.IdentityOrder, MayMerge: cfg.MayMerge, Repos: servedRepos(cfg),
	}
}

// refuseGatewaysSettings is why config.yaml may not be served by `schematicx engine start`, "" when it may: the
// gateway holds the keys, so identities and may_merge are gateway.yaml's.
func refuseGatewaysSettings(cfg config.Config) string {
	var named []string
	if len(cfg.Identities) > 0 {
		named = append(named, "identities")
	}
	if len(cfg.MayMerge) > 0 {
		named = append(named, "may_merge")
	}
	if len(named) == 0 {
		return ""
	}
	return fmt.Sprintf("config.yaml has %s, which engine start takes from the gateway: move them to the gateway's "+
		"%s", strings.Join(named, " and "), config.GatewayFile)
}

// checkAnnounced refuses settings a gateway announced that cannot serve cfg: a repo of cfg the gateway does not serve,
// or an identity named as an outside reviewer or as the person.
func checkAnnounced(cfg config.Config, settings gatewayjobs.Settings) error {
	var problems []string
	for _, repo := range servedRepos(cfg) {
		if !slices.ContainsFunc(settings.Repos, func(served string) bool { return strings.EqualFold(served, repo) }) {
			problems = append(problems, fmt.Sprintf("the gateway does not serve %s, which config.yaml lists", repo))
		}
	}
	for _, name := range settings.Identities {
		if _, ok := cfg.OutsideReviewers[name]; ok {
			problems = append(problems, fmt.Sprintf("the gateway's identity %s is also an outside reviewer in "+
				"config.yaml; give it only one", name))
		}
		if name == config.PersonName {
			problems = append(problems, fmt.Sprintf("the gateway's identity %s stands for the person in requires",
				name))
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// firstSettings keeps the first settings a gateway announces, which the engine is built from; a gateway that announces
// others later, as after it started again with other settings, is warned of: the engine goes on with the first until
// its next start, while the gateway already applies the others.
type firstSettings struct {
	mu     sync.Mutex
	first  *gatewayjobs.Settings
	got    chan gatewayjobs.Settings
	logger *slog.Logger
}

func newFirstSettings(logger *slog.Logger) *firstSettings {
	return &firstSettings{got: make(chan gatewayjobs.Settings, 1), logger: logger}
}

func (f *firstSettings) announce(s gatewayjobs.Settings) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.first == nil {
		f.first = &s
		f.got <- s
		return
	}
	if !slices.Equal(f.first.Identities, s.Identities) || !slices.Equal(f.first.MayMerge, s.MayMerge) ||
		!slices.Equal(f.first.Repos, s.Repos) {
		f.logger.Warn("the gateway announced other settings than those the engine started with and already applies "+
			"them; the engine goes on with its own until its next start",
			"identities", s.Identities, "may_merge", s.MayMerge, "repos", s.Repos)
	}
}

// refusedUntil is h once announced is closed; before it, it answers each request at once 503 with
// factory.NotTakenHeader, as nothing says when a gateway will come.
func refusedUntil(announced <-chan struct{}, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-announced:
			h.ServeHTTP(w, r)
		default:
			w.Header().Set(factory.NotTakenHeader, "starting")
			http.Error(w, "the engine waits for its gateway; start it with `schematicx gateway start`",
				http.StatusServiceUnavailable)
		}
	})
}
