package factory

import "fmt"

// NotWorkItemBranchError is a push refused before anything was sent because Branch is not the work item Ref's own.
type NotWorkItemBranchError struct {
	Ref    string
	Branch string
}

func (e *NotWorkItemBranchError) Error() string {
	return fmt.Sprintf("%s is not the branch of %s, so it is not pushed", e.Branch, e.Ref)
}

// PushError is a push origin rejected; Output is git's trimmed message.
type PushError struct {
	Branch string
	Output string
}

func (e *PushError) Error() string { return "git push was rejected: " + e.Output }

// UpstreamError is a push origin accepted, so the commit is on origin, whose upstream setting failed afterwards.
type UpstreamError struct {
	Branch string
	Output string
}

func (e *UpstreamError) Error() string { return "push " + e.Branch + ": set its upstream: " + e.Output }

// NoAccessError is GitHub refusing the key for Repo, or not having Repo.
type NoAccessError struct {
	Repo   string
	Output string
}

func (e *NoAccessError) Error() string {
	return fmt.Sprintf("the key has no access to %s, or it does not exist: %s", e.Repo, e.Output)
}

// UnreachableError is GitHub not answering for Repo; the same call may be tried again.
type UnreachableError struct {
	Repo   string
	Output string
}

func (e *UnreachableError) Error() string {
	return fmt.Sprintf("GitHub cannot be reached for %s, try again: %s", e.Repo, e.Output)
}

// NotRunCommitError is a push refused before anything was sent because Commit was not handed in by run RunID.
type NotRunCommitError struct {
	RunID  int64
	Commit string
}

func (e *NotRunCommitError) Error() string {
	return fmt.Sprintf("%s was not handed in by run %d, so it is not pushed", e.Commit, e.RunID)
}

// UnknownRunError is the gateway refusing run RunID's valid key because it holds no grant for the run and no word of
// its end, as after the gateway restarted; nothing reached GitHub, so the run's grant may be sent again and the call
// tried again.
type UnknownRunError struct {
	RunID int64
}

func (e *UnknownRunError) Error() string {
	return fmt.Sprintf("the gateway holds no grant for run %d and knows of no end of it", e.RunID)
}
