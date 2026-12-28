package main

import (
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"sync"

	"github.com/schematicx/schematicx/internal/config"
)

// mcpReloader is config.yaml's mcp_servers as the file is now, safe for concurrent use. It loads the file again when
// its size or modification time changes, and keeps the last good servers when the file does not load.
type mcpReloader struct {
	path   string
	logger *slog.Logger
	// namesChanged is told the sorted server names each time they change.
	namesChanged []func(names []string)

	mu      sync.Mutex
	stamp   string
	servers map[string]config.MCPServer
}

// newMCPReloader holds servers, the mcp_servers of the config.yaml at path as loaded at start.
func newMCPReloader(path string, servers map[string]config.MCPServer, logger *slog.Logger,
	namesChanged ...func(names []string),
) *mcpReloader {
	return &mcpReloader{
		path: path, logger: logger, namesChanged: namesChanged, stamp: fileStamp(path), servers: servers,
	}
}

// fileStamp is path's size and modification time, or why it has none.
func fileStamp(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return "stat: " + err.Error()
	}
	return fmt.Sprintf("%d %d", info.Size(), info.ModTime().UnixNano())
}

// Servers are the servers of config.yaml as it is now, or the last good ones when it does not load. The map is shared
// by every caller and must not be changed.
func (r *mcpReloader) Servers() map[string]config.MCPServer {
	r.mu.Lock()
	defer r.mu.Unlock()
	stamp := fileStamp(r.path)
	if stamp == r.stamp {
		return r.servers
	}
	// Taken even when the load fails, so a broken file is logged once rather than on every read.
	r.stamp = stamp
	cfg, err := config.Load(r.path)
	if err != nil {
		r.logger.Error("config.yaml's mcp_servers not reloaded: "+err.Error(), "err", err)
		return r.servers
	}
	before := mcpNames(r.servers)
	r.servers = cfg.MCPServers
	if names := mcpNames(r.servers); !slices.Equal(names, before) {
		for _, changed := range r.namesChanged {
			changed(names)
		}
		r.logger.Info("config.yaml's mcp_servers reloaded", "servers", names)
	}
	return r.servers
}

// HiddenEnvs are the variables of the servers' env and token_env as config.yaml is now.
func (r *mcpReloader) HiddenEnvs() []string {
	return config.Config{MCPServers: r.Servers()}.HiddenEnvs()
}

func mcpNames(servers map[string]config.MCPServer) []string {
	return slices.Sorted(maps.Keys(servers))
}
