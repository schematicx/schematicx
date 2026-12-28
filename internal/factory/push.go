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
