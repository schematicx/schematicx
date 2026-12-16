package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/httpapi"
	"github.com/schematicx/schematicx/internal/store"
)

type startOptions struct {
	home string
}

const shutdownTimeout = 5 * time.Second

// start serves the home's client and API on the config's listen address until SIGINT or SIGTERM, printing only the
// address to stdout and warning on stderr when the address is not config.DefaultListen. It returns 2 when the config
// or the definition is invalid, and 1 when the home has no config or anything else fails before serving.
func start(opts startOptions, stdout, stderr io.Writer, logger *slog.Logger) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	listen := func(addr string) (net.Listener, error) {
		var lc net.ListenConfig
		return lc.Listen(ctx, "tcp", addr)
	}
	return serveHome(ctx, opts, listen, stdout, stderr, logger)
}

// workItemsSettings gives GET /api/work-items the config's repositories, the trigger label of the first labelled
// station in the first factory by key, and each factory's letter; GitHub is always readable until it is polled.
func workItemsSettings(cfg config.Config, def definition.Definition) httpapi.WorkItems {
	repos := make([]string, 0, len(cfg.Repos))
	for _, r := range cfg.Repos {
		repos = append(repos, r.GitHub)
	}
	factories := slices.SortedFunc(slices.Values(def.Factories), func(a, b definition.Factory) int {
		return strings.Compare(a.Key, b.Key)
	})
	letters := make(map[string]string, len(factories))
	for _, f := range factories {
		letters[f.Key] = f.Letter
	}
	var label string
	if len(factories) > 0 {
		for _, st := range factories[0].Stations {
			if st.StartsOn.Label != "" {
				label = st.StartsOn.Label
				break
			}
		}
	}
	return httpapi.WorkItems{
		Repos:        repos,
		TriggerLabel: label,
		Letter:       func(factory string) string { return letters[factory] },
		GitHub:       func() httpapi.GitHubStatus { return httpapi.GitHubStatus{OK: true} },
	}
}

// serveHome serves until ctx is done, then shuts the server down and returns 0; listen opens the config's address.
func serveHome(ctx context.Context, opts startOptions, listen func(addr string) (net.Listener, error),
	stdout, stderr io.Writer, logger *slog.Logger,
) int {
	home, err := resolveHome(opts.home)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	configPath := filepath.Join(home, "config.yaml")
	cfg, err := config.Load(configPath)
	if errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(stderr, "home %s has no config.yaml; run `schematicx init` first\n", home)
		return 1
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	def, err := definition.Read(cfg.Definition)
	if err != nil {
		printDefinitionError(stderr, cfg.Definition, err)
		return 2
	}
	if cfg.Listen != config.DefaultListen {
		fmt.Fprintf(stderr, "warning: listening on %s, which more than this machine may reach; sessions last %d days\n",
			cfg.Listen, cfg.SessionIdleDays)
	}
	s, err := store.Open(ctx, filepath.Join(home, "schematicx.db"))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer func() {
		if err := s.Close(); err != nil {
			logger.Error("close database", "err", err)
		}
	}()
	listener, err := listen(cfg.Listen)
	if err != nil {
		fmt.Fprintf(stderr, "listen on %s: %v\n", cfg.Listen, err)
		return 1
	}
	server := &http.Server{
		Handler: httpapi.New(logger, s, listener.Addr().String(), cfg.SessionIdleDays, time.Now,
			workItemsSettings(cfg, def)),
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	fmt.Fprintf(stdout, "http://%s/\n", listener.Addr())
	select {
	case err := <-served:
		fmt.Fprintf(stderr, "serve on %s: %v\n", listener.Addr(), err)
		return 1
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		fmt.Fprintf(stderr, "shut down: %v\n", err)
		return 1
	}
	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(stderr, "serve on %s: %v\n", listener.Addr(), err)
		return 1
	}
	return 0
}
