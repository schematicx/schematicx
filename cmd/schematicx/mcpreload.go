package main

import (
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"sync"
	"syscall"

	"github.com/schematicx/schematicx/internal/config"
)

// mcpReloader is config.yaml's mcp_servers as the file is now, safe for concurrent use. It loads the file again when
// its inode, size or modification time changes, and keeps the last good servers when the file does not load.
type mcpReloader struct {
	path   string
	logger *slog.Logger
	// namesChanged is told the sorted server names each time they change.
	namesChanged []func(names []string)

	mu      sync.Mutex
	stamp   string
	servers map[string]config.MCPServer
	// hidden holds the env and token_env of every server held since start: a run connected before a server was removed
	// still holds its access until it ends.
	hidden map[string]bool
}

// newMCPReloader holds servers, the mcp_servers of the config.yaml at path as loaded at start. Its first read loads
// the file again, as it may have changed since that load.
func newMCPReloader(path string, servers map[string]config.MCPServer, logger *slog.Logger,
	namesChanged ...func(names []string),
) *mcpReloader {
	r := &mcpReloader{
		path: path, logger: logger, namesChanged: namesChanged, servers: servers,
		hidden: map[string]bool{},
	}
	r.keepHidden()
	return r
}

// keepHidden adds the variables of r.servers to r.hidden; r.mu is held or r is not shared yet.
func (r *mcpReloader) keepHidden() {
	for _, name := range (config.Config{MCPServers: r.servers}).HiddenEnvs() {
		r.hidden[name] = true
	}
}

// fileStamp is path's inode, size and modification time, or why it has none. The inode tells apart a file renamed
// over path within the modification time's resolution, as every config.yaml edit is.
func fileStamp(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return "stat: " + err.Error()
	}
	var inode uint64
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		inode = st.Ino
	}
	return fmt.Sprintf("%d %d %d", inode, info.Size(), info.ModTime().UnixNano())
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
	r.keepHidden()
	if names := mcpNames(r.servers); !slices.Equal(names, before) {
		for _, changed := range r.namesChanged {
			changed(names)
		}
		r.logger.Info("config.yaml's mcp_servers reloaded", "servers", names)
	}
	return r.servers
}

// HiddenEnvs are the variables of the env and token_env of every server config.yaml has held since start, sorted.
func (r *mcpReloader) HiddenEnvs() []string {
	r.Servers()
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Sorted(maps.Keys(r.hidden))
}

func mcpNames(servers map[string]config.MCPServer) []string {
	return slices.Sorted(maps.Keys(servers))
}
