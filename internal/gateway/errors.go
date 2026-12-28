package gateway

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/schematicx/schematicx/internal/github"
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
	kindRefused           = "refused"
	kindUnreadable        = "unreadable"
	kindUnreachable       = "unreachable"
	kindOutcomeUnknown    = "outcome_unknown"
	kindBadRequest        = "bad_request"
	kindFailed            = "failed"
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
		return errorWire{Kind: kindTokenSource, Message: source.Text}
	case errors.Is(err, github.ErrNoSuchPullRequest) && errors.As(err, &status):
		return errorWire{
			Kind: kindNoSuchPullRequest, Method: status.Method, Path: status.Path, Code: status.Code,
			Detail: messagesOf(status.Detail),
		}
	case errors.Is(err, github.ErrTooManySubIssues):
		return errorWire{Kind: kindTooManySubIssues}
	case errors.Is(err, github.ErrTooManyBlockers):
		return errorWire{Kind: kindTooManyBlockers}
	case errors.As(err, &limited):
		wire := errorWire{Kind: kindRateLimited, WaitMillis: limited.Wait.Milliseconds()}
		if limited.Status != nil {
			wire.Method, wire.Path, wire.Code = limited.Status.Method, limited.Status.Path, limited.Status.Code
			wire.Detail = messagesOf(limited.Status.Detail)
		}
		return wire
	case errors.As(err, &unauthorized):
		return errorWire{Kind: kindTokenRefused, Source: unauthorized.Source}
	case errors.As(err, &status):
		return errorWire{
			Kind: kindRefused, Method: status.Method, Path: status.Path, Code: status.Code,
			Detail: messagesOf(status.Detail),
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

// writeWireOf is err, from a *github.Client's write, as the gateway answers it: GitHub's answer lost after the
// request may have gone out leaves the write's outcome unknown, not refused.
func writeWireOf(err error) errorWire {
	wire := wireOf(err)
	if wire.Kind == kindUnreadable || wire.Kind == kindUnreachable {
		wire.Kind = kindOutcomeUnknown
	}
	return wire
}

// messagesOf is detail, GitHub's JSON error body with the token taken out, as JSON holding only its message and the
// messages of its errors, or "" when it holds neither: its other fields may hold the token in another form.
func messagesOf(detail string) string {
	var body struct {
		Message string            `json:"message"`
		Errors  []json.RawMessage `json:"errors"`
	}
	if json.Unmarshal([]byte(detail), &body) != nil {
		return ""
	}
	kept := struct {
		Message string   `json:"message,omitempty"`
		Errors  []string `json:"errors,omitempty"`
	}{Message: body.Message}
	for _, raw := range body.Errors {
		var text string
		var object struct {
			Message string `json:"message"`
		}
		switch {
		case json.Unmarshal(raw, &text) == nil && text != "":
			kept.Errors = append(kept.Errors, text)
		case json.Unmarshal(raw, &object) == nil && object.Message != "":
			kept.Errors = append(kept.Errors, object.Message)
		}
	}
	if kept.Message == "" && len(kept.Errors) == 0 {
		return ""
	}
	encoded, err := json.Marshal(kept)
	if err != nil {
		return ""
	}
	return string(encoded)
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
		return &github.TokenSourceError{Text: w.Message}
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
