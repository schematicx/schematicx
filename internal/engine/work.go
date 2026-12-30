package engine

import (
	"strings"
)

// repo is the configured name of repo, which GitHub treats case-insensitively, and whether it has a clone.
func (r *Engine) repo(repo string) (string, bool) {
	for _, name := range r.Repos {
		if strings.EqualFold(name, repo) {
			return name, true
		}
	}
	return "", false
}
