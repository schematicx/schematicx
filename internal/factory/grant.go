package factory

import "time"

// RunGrant is what the gateway lets a running run reach until the run ends or Until passes: its work item's repo
// (owner/repo), branch and PR, its station's tools as the definition names them, MCP ones included, and the identity
// it posts as, "" for the main token.
type RunGrant struct {
	RunID int64
	Repo  string
	// Branch is the work item's branch, "" when no run has made it yet.
	Branch string
	// PR is the number of the work item's pull request, 0 when it has none.
	PR int
	// Issue is the number of the work item's GitHub issue, 0 when its ticket is none.
	Issue    int
	Tools    []string
	Identity string
	// Until is when the run's time limit ends; the zero time sets no limit.
	Until time.Time
}
