package mcpclient

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
)

// AllTools in a Server's Tools allows every tool of the server.
const AllTools = "*"

// The time limits used when a Server leaves its own at zero.
const (
	DefaultConnectTimeout = 30 * time.Second
	DefaultCallTimeout    = 2 * time.Minute
)

// Server is an MCP server to connect to, either a program started with Command or one reached at URL.
type Server struct {
	Name string
	// Tools are the exact names of the tools that may be listed and called, or AllTools.
	Tools []string
	// Command starts the server as a program speaking MCP on stdin and stdout.
	Command []string
	// Env names the variables of this process's environment the program is given, besides what it needs to start.
	Env []string
	// URL reaches the server over HTTP.
	URL string
	// TokenEnv names the variable of this process's environment holding the token for URL.
	TokenEnv string
	// Access gives the token for URL when TokenEnv is empty, as a server signed in to through the browser has.
	Access Access
	// ConnectTimeout limits starting or reaching the server, initializing it and its first tools/list.
	ConnectTimeout time.Duration
	// CallTimeout limits each listing of the tools and each call of one.
	CallTimeout time.Duration
}

// Access gives the bearer token of a server reached at a URL, read before each request so a renewed one is used. An
// error of either method with a SignInNeeded method that answers true says that only a sign-in ends it.
type Access interface {
	Token(ctx context.Context) (string, error)
	// Renew gives new access in place of refused, the token the server refused, or the access another renewal
	// already gave in its place.
	Renew(ctx context.Context, refused string) (string, error)
	// Refuse ends the access while token, which the server refused once renewed, is still its token, so it is given
	// again only after a sign-in replaces it.
	Refuse(ctx context.Context, token string) error
}

// signInNeeder is an Access error that says whether only a sign-in ends it.
type signInNeeder interface {
	error
	SignInNeeded() bool
}

// ErrSignInNeeded is the error of a request to a server that refused its access, which could not be renewed.
var ErrSignInNeeded = errors.New("its access must be signed in to again")

// SignInNeededError names the server whose access must be signed in to: one at a URL without TokenEnv that refused a
// request sent without access, or refused its access, which could not be renewed. errors.Is matches it to
// ErrSignInNeeded.
type SignInNeededError struct {
	Server string
	err    error
}

func (e *SignInNeededError) Error() string { return e.err.Error() }

func (e *SignInNeededError) Unwrap() error { return e.err }

func (s Server) connectTimeout() time.Duration {
	if s.ConnectTimeout > 0 {
		return s.ConnectTimeout
	}
	return DefaultConnectTimeout
}

func (s Server) callTimeout() time.Duration {
	if s.CallTimeout > 0 {
		return s.CallTimeout
	}
	return DefaultCallTimeout
}

func (s Server) validate() error {
	switch {
	case s.Name == "":
		return fmt.Errorf("server %q: no name", s.Name)
	case len(s.Command) > 0 && s.URL != "":
		return fmt.Errorf("server %q: both a command and a URL", s.Name)
	case len(s.Command) == 0 && s.URL == "":
		return fmt.Errorf("server %q: neither a command nor a URL", s.Name)
	case len(s.Tools) == 0:
		return fmt.Errorf("server %q: no tools allowed", s.Name)
	}
	return nil
}

// clone returns s with slices of its own, so that a caller changing its slices later changes nothing here.
func (s Server) clone() Server {
	s.Tools = slices.Clone(s.Tools)
	s.Command = slices.Clone(s.Command)
	s.Env = slices.Clone(s.Env)
	return s
}

func (s Server) allows(tool string) bool {
	return slices.Contains(s.Tools, AllTools) || slices.Contains(s.Tools, tool)
}

// gitHubTokenEnvs are the variables GitHub's tools read the main token from.
var gitHubTokenEnvs = []string{"GITHUB_TOKEN", "GH_TOKEN", "GITHUB_ENTERPRISE_TOKEN", "GH_ENTERPRISE_TOKEN"}

// HoldsGitHubToken is whether name is one of GitHub's main token variables or among hidden, which Connect refuses a
// server to name. It reads no variable.
func HoldsGitHubToken(name string, hidden []string) bool {
	return slices.Contains(gitHubTokenEnvs, name) || slices.Contains(hidden, name)
}

func validate(servers []Server, hidden []string) error {
	seen := map[string]bool{}
	var errs []error
	for _, s := range servers {
		if err := s.validate(); err != nil {
			errs = append(errs, err)
			continue
		}
		for _, name := range slices.Concat([]string{s.TokenEnv}, s.Env) {
			if slices.Contains(hidden, name) {
				errs = append(errs, fmt.Errorf("server %q: %s holds a GitHub token, which only the gateway reads", s.Name,
					name))
			}
		}
		if seen[s.Name] {
			errs = append(errs, fmt.Errorf("server %q: named twice", s.Name))
		}
		seen[s.Name] = true
	}
	return errors.Join(errs...)
}
