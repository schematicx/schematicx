package factory

import "time"

// RunGrant is what the gateway lets a running run reach until the run ends or Until passes: its work item's repo
// (owner/repo), branch and PR, its station's tools as the definition names them, MCP ones included, and the identity
// it posts as, "" for the main token. A run on a work item with no repo yet has an empty Repo and may only fetch the
// ReadRepos.
type RunGrant struct {
	RunID int64
	Repo  string
	// ReadRepos are the repos (owner/repo) a run with an empty Repo may fetch and nothing more.
	ReadRepos []string
	// Branch is the work item's branch, the one its runs push to.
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
