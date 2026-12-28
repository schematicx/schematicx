package gateway

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/schematicx/schematicx/internal/github"
)

// leftOut stands for GitHub's own words in an error, which never cross the gateway: they may echo the token.
const leftOut = "GitHub's detail is left out by the gateway"

// The kinds of error the gateway answers; the client rebuilds each as the Go error the github package gives.
const (
	kindKeyRefused        = "key_refused"
	kindNoToken           = "no_token"
	kindNoSuchPullRequest = "no_such_pull_request"
	kindRateLimited       = "rate_limited"
	kindTokenRefused      = "token_refused"
	kindRefused           = "refused"
	kindUnreadable        = "unreadable"
	kindUnreachable       = "unreachable"
	kindBadRequest        = "bad_request"
	kindFailed            = "failed"
)

// errorWire is an error as the gateway answers it. It holds no text from GitHub, only what the kind needs.
type errorWire struct {
	Kind   string `json:"kind"`
	Method string `json:"method,omitempty"`
	Path   string `json:"path,omitempty"`
	Code   int    `json:"code,omitempty"`
	Source string `json:"source,omitempty"`
	// WaitMillis is a rate limit's wait.
	WaitMillis int64 `json:"waitMillis,omitempty"`
	// Message is the gateway's own words, for a request it refused or could not carry out.
	Message string `json:"message,omitempty"`
}

// wireOf is err, from a *github.Client, as the gateway answers it.
func wireOf(err error) errorWire {
	var limited *github.RateLimitError
	var unauthorized *github.UnauthorizedError
	var status *github.StatusError
	var unreadable *github.BodyReadError
	var unreachable *url.Error
	switch {
	case errors.Is(err, github.ErrNoToken):
		return errorWire{Kind: kindNoToken}
	case errors.Is(err, github.ErrNoSuchPullRequest) && errors.As(err, &status):
		return errorWire{Kind: kindNoSuchPullRequest, Method: status.Method, Path: status.Path, Code: status.Code}
	case errors.As(err, &limited):
		wire := errorWire{Kind: kindRateLimited, WaitMillis: limited.Wait.Milliseconds()}
		if limited.Status != nil {
			wire.Method, wire.Path, wire.Code = limited.Status.Method, limited.Status.Path, limited.Status.Code
		}
		return wire
	case errors.As(err, &unauthorized):
		return errorWire{Kind: kindTokenRefused, Source: unauthorized.Source}
	case errors.As(err, &status):
		return errorWire{Kind: kindRefused, Method: status.Method, Path: status.Path, Code: status.Code}
	case errors.As(err, &unreadable):
		return errorWire{Kind: kindUnreadable, Method: unreadable.Method, Path: unreadable.Path}
	case errors.As(err, &unreachable):
		return errorWire{Kind: kindUnreachable, Method: unreachable.Op, Path: unreachable.URL}
	}
	return errorWire{Kind: kindFailed, Message: "GitHub could not be read"}
}

// httpStatus is the gateway's own status for an answer of kind: GitHub's refusals are a bad gateway, not the
// gateway's.
func (w errorWire) httpStatus() int {
	switch w.Kind {
	case kindKeyRefused:
		return http.StatusUnauthorized
	case kindBadRequest:
		return http.StatusBadRequest
	}
	return http.StatusBadGateway
}

// err rebuilds the Go error the wire stands for, so that errors.Is and errors.As see the github package's errors.
func (w errorWire) err() error {
	statusOf := func() *github.StatusError {
		return &github.StatusError{
			Method: w.Method, Path: w.Path, Code: w.Code, Status: fmt.Sprintf("%d %s", w.Code, http.StatusText(w.Code)),
			Detail: leftOut,
		}
	}
	switch w.Kind {
	case kindNoToken:
		return github.ErrNoToken
	case kindNoSuchPullRequest:
		return fmt.Errorf("%w: %w", github.ErrNoSuchPullRequest, statusOf())
	case kindRateLimited:
		return &github.RateLimitError{Wait: time.Duration(w.WaitMillis) * time.Millisecond, Status: statusOf()}
	case kindTokenRefused:
		return &github.UnauthorizedError{Source: w.Source, Detail: leftOut}
	case kindRefused:
		return statusOf()
	case kindUnreadable:
		return &github.BodyReadError{Method: w.Method, Path: w.Path, Err: errors.New("GitHub's answer broke off")}
	case kindUnreachable:
		return &url.Error{Op: w.Method, URL: w.Path, Err: errors.New("GitHub could not be reached")}
	case kindKeyRefused:
		return ErrKeyRefused
	}
	if w.Message == "" {
		return fmt.Errorf("the gateway answered an error of kind %q", w.Kind)
	}
	return errors.New("the gateway answered: " + w.Message)
}

// ErrKeyRefused is the gateway refusing a request whose key is missing or wrong.
var ErrKeyRefused = errors.New("the gateway refused the key")

// OutcomeUnknownError is a request to the gateway whose answer was lost after the request went out, such as a
// connection that broke or timed out: GitHub may or may not have carried it out. The client does not send it again.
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
