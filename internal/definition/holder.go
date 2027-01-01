package definition

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/schematicx/schematicx/internal/factory"
)

// Holder is the current definition of a folder, safe for concurrent use. It keeps the last good definition when a
// reload finds problems.
type Holder struct {
	dir        string
	served     []string
	identities []string
	outside    []string
	// mcpServers is guarded by mu once the holder is made.
	mcpServers []string
	jira       map[string][]string
	logger     *slog.Logger

	current atomic.Pointer[factory.Definition]
	// mu serialises reloads, so a slower read never replaces a newer one.
	mu          sync.Mutex
	fingerprint string
}

// NewHolder reads dir with Read, CheckRepos against served, the GitHub owner/repo of each served repository,
// CheckIdentities against identities and outsideReviewers, the identity and outside reviewer names config.yaml gives,
// CheckMCPServers against mcpServers, its MCP server names, and CheckJiraStatuses against jiraStations, the station keys
// its Jira projects' statuses name by project, and holds the result; it returns the error of any of them when the
// definition does not load. Reloads log through logger.
func NewHolder(dir string, served, identities, outsideReviewers, mcpServers []string,
	jiraStations map[string][]string, logger *slog.Logger,
) (*Holder, error) {
	h := &Holder{
		dir: dir, served: served, identities: identities, outside: outsideReviewers, mcpServers: mcpServers,
		jira: jiraStations, logger: logger,
	}
	fingerprint, fingerprintErr := Fingerprint(dir)
	def, err := h.read()
	if err != nil {
		return nil, err
	}
	if fingerprintErr != nil {
		return nil, fingerprintErr
	}
	h.fingerprint = fingerprint
	h.current.Store(&def)
	return h, nil
}

// Fixed holds def with no folder behind it; its reloads keep def.
func Fixed(def factory.Definition) *Holder {
	h := &Holder{}
	h.current.Store(&def)
	return h
}

// Current is the last good definition. It is shared by every caller and must not be changed.
func (h *Holder) Current() *factory.Definition {
	return h.current.Load()
}

// Dir is the folder the definition is read from, "" for a Fixed holder.
func (h *Holder) Dir() string {
	return h.dir
}

// ReloadIfChanged reads the folder again when its Fingerprint differs from the one at the last read, as after a git
// pull. A definition with problems is logged and not taken.
func (h *Holder) ReloadIfChanged() {
	h.reload(false)
}

// Reload reads the folder again whatever its Fingerprint, as after a save into it. A definition with problems is
// logged and not taken.
func (h *Holder) Reload() {
	h.reload(true)
}

// SetMCPServers makes mcpServers the MCP server names a station's <server>/<tool> tools are checked against. When they
// differ from the last names, it reads the folder again whatever its Fingerprint, so a definition refused for naming a
// server is taken once config.yaml has it.
func (h *Holder) SetMCPServers(mcpServers []string) {
	if h.dir == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if slices.Equal(h.mcpServers, mcpServers) {
		return
	}
	h.mcpServers = slices.Clone(mcpServers)
	h.reloadLocked(true)
}

func (h *Holder) reload(force bool) {
	if h.dir == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reloadLocked(force)
}

// reloadLocked is reload with h.mu held.
func (h *Holder) reloadLocked(force bool) {
	fingerprint, err := Fingerprint(h.dir)
	if err != nil {
		h.logger.Error("definition "+h.dir+" not reloaded: "+err.Error(), "err", err)
		return
	}
	if !force && fingerprint == h.fingerprint {
		return
	}
	// Taken even when the read fails, so a broken folder is logged once rather than on every pass.
	h.fingerprint = fingerprint
	def, err := h.read()
	if err != nil {
		h.logger.Error("definition "+h.dir+" not reloaded: "+err.Error(), "err", err)
		return
	}
	h.current.Store(&def)
	h.logger.Info("definition reloaded", "dir", h.dir)
}

func (h *Holder) read() (factory.Definition, error) {
	def, err := Read(h.dir)
	if err != nil {
		return factory.Definition{}, err
	}
	if problems := CheckRepos(def, h.served); len(problems) > 0 {
		return factory.Definition{}, problems
	}
	if problems := CheckIdentities(def, h.identities, h.outside); len(problems) > 0 {
		return factory.Definition{}, problems
	}
	if problems := CheckMCPServers(def, h.mcpServers); len(problems) > 0 {
		return factory.Definition{}, problems
	}
	if problems := CheckJiraStatuses(def, h.jira); len(problems) > 0 {
		return factory.Definition{}, problems
	}
	return def, nil
}

// Fingerprint sums the path, size and modification time of every file under dir except .git, which Read never reads,
// so it changes when a file is added, removed or written. A dir that is a symbolic link is resolved on every call, so
// the folder it points to now is the one walked, and that folder's path is summed too.
func Fingerprint(dir string) (string, error) {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("fingerprint definition %s: %w", dir, err)
	}
	sum := sha256.New()
	fmt.Fprintf(sum, "%s\x00\n", resolved)
	err = filepath.WalkDir(resolved, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() == ".git" {
			return filepath.SkipDir
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(resolved, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			fmt.Fprintf(sum, "%s/\n", rel)
			return nil
		}
		fmt.Fprintf(sum, "%s\x00%d\x00%d\n", rel, info.Size(), info.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("fingerprint definition %s: %w", dir, err)
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}
