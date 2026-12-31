package gateway

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/jira"
)

// leftOut stands for GitHub's own words in an error when they hold no message of a refusal: they may echo the token.
const leftOut = "GitHub's detail is left out by the gateway"

// The kinds of error the gateway answers; the client rebuilds each as the Go error the github package gives.
const (
	kindKeyRefused        = "key_refused"
	kindNoToken           = "no_token"
	kindNoSuchPullRequest = "no_such_pull_request"
	kindTooManySubIssues  = "too_many_sub_issues"
	kindTooManyBlockers   = "too_many_blockers"
	kindRateLimited       = "rate_limited"
	kindTokenRefused      = "token_refused"
	kindAccountChanged    = "account_changed"
	kindTokenSource       = "token_source"
	kindUnknownIdentity   = "unknown_identity"
	kindNotGranted        = "not_granted"
	kindUnknownRun        = "unknown_run"
	kindRefused           = "refused"
	kindUnreadable        = "unreadable"
	kindUnreachable       = "unreachable"
	kindOutcomeUnknown    = "outcome_unknown"
	kindBadRequest        = "bad_request"
	kindFailed            = "failed"
	kindNotWorkItemBranch = "not_work_item_branch"
	kindNotRunCommit      = "not_run_commit"
	kindPushRejected      = "push_rejected"
	kindRepoUnreachable   = "repo_unreachable"
	kindNoAccess          = "no_access"
	kindUnknownRepo       = "unknown_repo"
	kindMergeNotAllowed   = "merge_not_allowed"
	kindNoJira            = "no_jira"
	kindOtherJiraSite     = "other_jira_site"
	kindJiraRefused       = "jira_refused"
	kindJiraUnreadable    = "jira_unreadable"
	kindJiraUnreachable   = "jira_unreachable"
)

// errorWire is an error as the gateway answers it. Of GitHub's text it holds only a refusal's messages.
type errorWire struct {
	Kind   string `json:"kind"`
	Method string `json:"method,omitempty"`
	Path   string `json:"path,omitempty"`
	Code   int    `json:"code,omitempty"`
	Source string `json:"source,omitempty"`
	// Detail is GitHub's refusal as JSON holding only its message and errors' messages, "" when it has none.
	Detail string `json:"detail,omitempty"`
	// WaitMillis is a rate limit's wait.
	WaitMillis int64 `json:"waitMillis,omitempty"`
	// Timeout tells that GitHub's answer did not come in time, so the rebuilt error is context.DeadlineExceeded too.
	Timeout bool `json:"timeout,omitempty"`
	// Message is the gateway's own words, for a request it refused or could not carry out.
	Message string `json:"message,omitempty"`
	// Identity is the identity a request named; Login and Other are an identity's first login and its new token's.
	Identity string `json:"identity,omitempty"`
	Login    string `json:"login,omitempty"`
	Other    string `json:"other,omitempty"`
	// Run is the run whose grant did not cover a request, or that the gateway holds no grant for.
	Run int64 `json:"run,omitempty"`
	// Repo, Ref, Branch, Commit and Output are what a push or a read of a copy names: git's output, which holds no key.
	Repo   string `json:"repo,omitempty"`
	Ref    string `json:"ref,omitempty"`
	Branch string `json:"branch,omitempty"`
	Commit string `json:"commit,omitempty"`
	Output string `json:"output,omitempty"`
	// Site is the Jira site the gateway reads, and OtherSite the one a request named instead.
	Site      string `json:"site,omitempty"`
	OtherSite string `json:"otherSite,omitempty"`
}

// wireOf is err, from a *github.Client, as the gateway answers it.
func wireOf(err error) errorWire {
	var limited *github.RateLimitError
	var unauthorized *github.UnauthorizedError
	var changed *github.AccountChangedError
	var status *github.StatusError
	var unreadable *github.BodyReadError
	var unreachable *url.Error
	var source *github.TokenSourceError
	switch {
	case errors.As(err, &changed):
		return errorWire{Kind: kindAccountChanged, Identity: changed.Identity, Login: changed.Login, Other: changed.Other}
	case errors.Is(err, github.ErrNoToken):
		return errorWire{Kind: kindNoToken}
	case errors.As(err, &source):
		return errorWire{Kind: kindTokenSource, Message: source.Text, Source: source.Env}
	case errors.Is(err, github.ErrNoSuchPullRequest) && errors.As(err, &status):
		return errorWire{
			Kind: kindNoSuchPullRequest, Method: status.Method, Path: status.Path, Code: status.Code,
			Detail: status.Messages,
		}
	case errors.Is(err, github.ErrTooManySubIssues):
		return errorWire{Kind: kindTooManySubIssues}
	case errors.Is(err, github.ErrTooManyBlockers):
		return errorWire{Kind: kindTooManyBlockers}
	case errors.As(err, &limited):
		wire := errorWire{Kind: kindRateLimited, WaitMillis: limited.Wait.Milliseconds()}
		if limited.Status != nil {
			wire.Method, wire.Path, wire.Code = limited.Status.Method, limited.Status.Path, limited.Status.Code
			wire.Detail = limited.Status.Messages
		}
		return wire
	case errors.As(err, &unauthorized):
		return errorWire{Kind: kindTokenRefused, Source: unauthorized.Source}
	case errors.As(err, &status):
		return errorWire{
			Kind: kindRefused, Method: status.Method, Path: status.Path, Code: status.Code,
			Detail: status.Messages,
		}
	case errors.As(err, &unreadable):
		return errorWire{
			Kind: kindUnreadable, Method: unreadable.Method, Path: unreadable.Path, Timeout: isTimeout(err),
		}
	case errors.As(err, &unreachable):
		return errorWire{Kind: kindUnreachable, Method: unreachable.Op, Path: unreachable.URL, Timeout: isTimeout(err)}
	}
	return errorWire{Kind: kindFailed, Message: "GitHub could not be read"}
}

// copyWireOf is err, from Copies' push or read of origin, as the gateway answers it.
func copyWireOf(err error) errorWire {
	var notOwn *factory.NotWorkItemBranchError
	var notRun *factory.NotRunCommitError
	var rejected *factory.PushError
	var unreachable *factory.UnreachableError
	var noAccess *factory.NoAccessError
	var unknownRun *factory.UnknownRunError
	var notGranted *NotGrantedError
	var unknownRepo *UnknownRepoError
	switch {
	case errors.As(err, &notOwn):
		return errorWire{Kind: kindNotWorkItemBranch, Ref: notOwn.Ref, Branch: notOwn.Branch}
	case errors.As(err, &notRun):
		return errorWire{Kind: kindNotRunCommit, Run: notRun.RunID, Commit: notRun.Commit}
	case errors.As(err, &rejected):
		return errorWire{Kind: kindPushRejected, Branch: rejected.Branch, Output: rejected.Output}
	case errors.As(err, &unreachable):
		return errorWire{Kind: kindRepoUnreachable, Repo: unreachable.Repo, Output: unreachable.Output}
	case errors.As(err, &noAccess):
		return errorWire{Kind: kindNoAccess, Repo: noAccess.Repo, Output: noAccess.Output}
	case errors.As(err, &unknownRun):
		return errorWire{Kind: kindUnknownRun, Run: unknownRun.RunID}
	case errors.As(err, &notGranted):
		return errorWire{
			Kind: kindNotGranted, Run: notGranted.Run, Method: notGranted.Method, Path: notGranted.Path,
			Message: notGranted.Missing,
		}
	case errors.As(err, &unknownRepo):
		return errorWire{Kind: kindUnknownRepo, Repo: unknownRepo.Repo}
	}
	return errorWire{Kind: kindFailed, Message: err.Error()}
}

// writeWireOf is err, from a *github.Client's write, as the gateway answers it: GitHub's answer lost after the
// request may have gone out, or a successful answer that cannot be decoded, leaves the write's outcome unknown.
func writeWireOf(err error) errorWire {
	var undecoded *github.DecodeError
	if errors.As(err, &undecoded) {
		return errorWire{Kind: kindOutcomeUnknown, Method: undecoded.Method, Path: undecoded.Path}
	}
	wire := wireOf(err)
	var notSent *github.NotSentError
	if wire.Kind == kindUnreadable || (wire.Kind == kindUnreachable && !errors.As(err, &notSent)) {
		wire.Kind = kindOutcomeUnknown
	}
	return wire
}

func isTimeout(err error) bool {
	var timeout interface{ Timeout() bool }
	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout())
}

// httpStatus is the gateway's own status for an answer of kind: GitHub's refusals are a bad gateway, not the
// gateway's.
func (w errorWire) httpStatus() int {
	switch w.Kind {
	case kindKeyRefused:
		return http.StatusUnauthorized
	case kindNotGranted, kindNotWorkItemBranch, kindNotRunCommit, kindMergeNotAllowed:
		return http.StatusForbidden
	case kindUnknownRun:
		return http.StatusPreconditionRequired
	case kindBadRequest, kindUnknownIdentity:
		return http.StatusBadRequest
	}
	return http.StatusBadGateway
}

// err rebuilds the Go error the wire stands for, so that errors.Is and errors.As see the github package's errors.
func (w errorWire) err() error {
	statusOf := func() *github.StatusError {
		return &github.StatusError{
			Method: w.Method, Path: w.Path, Code: w.Code, Status: fmt.Sprintf("%d %s", w.Code, http.StatusText(w.Code)),
			Detail: cmp.Or(w.Detail, leftOut),
		}
	}
	switch w.Kind {
	case kindNoToken:
		return github.ErrNoToken
	case kindNoSuchPullRequest:
		return fmt.Errorf("%w: %w", github.ErrNoSuchPullRequest, statusOf())
	case kindTooManySubIssues:
		return github.ErrTooManySubIssues
	case kindTooManyBlockers:
		return github.ErrTooManyBlockers
	case kindRateLimited:
		return &github.RateLimitError{Wait: time.Duration(w.WaitMillis) * time.Millisecond, Status: statusOf()}
	case kindTokenRefused:
		return &github.UnauthorizedError{Source: w.Source, Detail: leftOut}
	case kindTokenSource:
		return &github.TokenSourceError{Text: w.Message, Env: w.Source}
	case kindAccountChanged:
		return &github.AccountChangedError{Identity: w.Identity, Login: w.Login, Other: w.Other}
	case kindUnknownIdentity:
		return &UnknownIdentityError{Name: w.Identity}
	case kindRefused:
		return statusOf()
	case kindUnreadable:
		return &github.BodyReadError{Method: w.Method, Path: w.Path, Err: w.cause("GitHub's answer broke off")}
	case kindUnreachable:
		return &url.Error{Op: w.Method, URL: w.Path, Err: w.cause("GitHub could not be reached")}
	case kindOutcomeUnknown:
		return &OutcomeUnknownError{
			Method: w.Method, Path: w.Path, Err: w.cause("GitHub's answer to the gateway was lost"),
		}
	case kindKeyRefused:
		return ErrKeyRefused
	case kindUnknownRun:
		return &factory.UnknownRunError{RunID: w.Run}
	case kindNotGranted:
		return &NotGrantedError{Run: w.Run, Method: w.Method, Path: w.Path, Missing: w.Message}
	case kindNotWorkItemBranch:
		return &factory.NotWorkItemBranchError{Ref: w.Ref, Branch: w.Branch}
	case kindNotRunCommit:
		return &factory.NotRunCommitError{RunID: w.Run, Commit: w.Commit}
	case kindPushRejected:
		return &factory.PushError{Branch: w.Branch, Output: w.Output}
	case kindRepoUnreachable:
		return &factory.UnreachableError{Repo: w.Repo, Output: w.Output}
	case kindNoAccess:
		return &factory.NoAccessError{Repo: w.Repo, Output: w.Output}
	case kindUnknownRepo:
		return &UnknownRepoError{Repo: w.Repo}
	case kindMergeNotAllowed:
		return &MergeNotAllowedError{Repo: w.Repo}
	case kindNoJira:
		return ErrNoJira
	case kindOtherJiraSite:
		return &OtherJiraSiteError{Site: w.Site, Asked: w.OtherSite}
	case kindJiraRefused:
		status := &jira.StatusError{Method: w.Method, Path: w.Path, Code: w.Code, Messages: w.Detail}
		if w.Timeout {
			return fmt.Errorf("%w: %w", status, context.DeadlineExceeded)
		}
		return status
	case kindJiraUnreadable:
		return &jira.BodyReadError{Method: w.Method, Path: w.Path, Err: w.cause("Jira's answer broke off")}
	case kindJiraUnreachable:
		return &url.Error{Op: w.Method, URL: w.Path, Err: w.cause("Jira could not be reached")}
	}
	if w.Message == "" {
		return fmt.Errorf("the gateway answered an error of kind %q", w.Kind)
	}
	return errors.New("the gateway answered: " + w.Message)
}

// cause is the error under a rebuilt one, which is context.DeadlineExceeded when GitHub's answer timed out.
func (w errorWire) cause(text string) error {
	if w.Timeout {
		return fmt.Errorf("%s: %w", text, context.DeadlineExceeded)
	}
	return errors.New(text)
}

// UnknownIdentityError is the gateway refusing a request that names an identity it holds no token for; nothing of it
// reached GitHub.
type UnknownIdentityError struct {
	Name string
}

func (e *UnknownIdentityError) Error() string {
	return fmt.Sprintf("the gateway knows no identity %q", e.Name)
}

// MergeNotAllowedError is the gateway refusing to merge a pull request of a repo its may_merge does not list; nothing
// of it reached GitHub.
type MergeNotAllowedError struct {
	Repo string
}

func (e *MergeNotAllowedError) Error() string {
	return fmt.Sprintf("the gateway may not merge pull requests of %s: its may_merge does not list it", e.Repo)
}

// MergeNotAllowed tells a caller that knows no gateway that the merge was refused before GitHub was asked.
func (e *MergeNotAllowedError) MergeNotAllowed() bool { return true }

// ErrNoJira is the gateway answering a read of Jira while it holds no Jira access: its settings name no Jira site.
var ErrNoJira = errors.New("the gateway holds no Jira access; give its settings a jira block")

// OtherJiraSiteError is the gateway refusing a read of the Jira site Asked before asking Jira, since its settings name
// Site.
type OtherJiraSiteError struct{ Site, Asked string }

func (e *OtherJiraSiteError) Error() string {
	return fmt.Sprintf("the gateway reads the Jira site %s, not %s", e.Site, e.Asked)
}

// ErrKeyRefused is the gateway refusing a request whose key is missing or wrong.
var ErrKeyRefused = errors.New("the gateway refused the key")

// OutcomeUnknownError is a request whose answer was lost after it went out, such as a connection that broke or timed
// out, between the client and the gateway or, for a write, between the gateway and GitHub: GitHub may or may not have
// carried it out. Neither the client nor the gateway sends it again.
type OutcomeUnknownError struct {
	Method string
	Path   string
	Err    error
}

func (e *OutcomeUnknownError) Error() string {
	return fmt.Sprintf("%s %s: the gateway's answer was lost, so whether GitHub carried it out is unknown: %v",
		e.Method, e.Path, e.Err)
}

func (e *OutcomeUnknownError) Unwrap() error { return e.Err }

// OutcomeUnknown tells a caller that knows no gateway that GitHub may have carried the request out.
func (e *OutcomeUnknownError) OutcomeUnknown() bool { return true }
