// Package github reads GitHub: the token to read it with, its login, and the issues of a repository and their label
// events. It never writes.
package github

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// ErrNoToken is returned when neither GITHUB_TOKEN nor `gh auth token` gives a token.
var ErrNoToken = errors.New("no GitHub token: set GITHUB_TOKEN or sign in with `gh auth login`")

// TokenSource gives the token for the next GitHub request.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
}

// EnvOrGH is the self-hoster's token: GITHUB_TOKEN when it is set and not blank, else the output of `gh auth token`.
type EnvOrGH struct {
	// LookupEnv reads an environment variable, like os.LookupEnv.
	LookupEnv func(key string) (string, bool)
	// GHToken runs `gh auth token` and returns its standard output.
	GHToken func(ctx context.Context) ([]byte, error)
}

// The sources a SourcedTokenSource names.
const (
	SourceEnv = "GITHUB_TOKEN"
	SourceGH  = "gh"
)

// SourcedTokenSource is a TokenSource that also names where each token came from: SourceEnv or SourceGH.
type SourcedTokenSource interface {
	TokenSource
	SourcedToken(ctx context.Context) (token, source string, err error)
}

// Token returns GITHUB_TOKEN, else the trimmed output of `gh auth token`, else an error wrapping ErrNoToken.
func (s EnvOrGH) Token(ctx context.Context) (string, error) {
	token, _, err := s.SourcedToken(ctx)
	return token, err
}

// SourcedToken is Token, also naming the source of the token: SourceEnv or SourceGH.
func (s EnvOrGH) SourcedToken(ctx context.Context) (token, source string, err error) {
	if s.LookupEnv != nil {
		if v, ok := s.LookupEnv("GITHUB_TOKEN"); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), SourceEnv, nil
		}
	}
	if s.GHToken == nil {
		return "", "", ErrNoToken
	}
	out, err := s.GHToken(ctx)
	if err != nil {
		return "", "", fmt.Errorf("%w (gh auth token: %w)", ErrNoToken, err)
	}
	token = strings.TrimSpace(string(out))
	if token == "" {
		return "", "", ErrNoToken
	}
	return token, SourceGH, nil
}

// EnvToken is an identity's token: the environment variable Name, trimmed.
type EnvToken struct {
	Name string
	// LookupEnv reads an environment variable, like os.LookupEnv.
	LookupEnv func(key string) (string, bool)
}

// Token returns the trimmed value of the variable Name, and an error naming the variable when it is unset or blank.
func (s EnvToken) Token(context.Context) (string, error) {
	if s.LookupEnv != nil {
		if v, ok := s.LookupEnv(s.Name); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), nil
		}
	}
	return "", fmt.Errorf("no GitHub token: %s is unset or blank", s.Name)
}

// GHAuthToken returns a func running `<gh> auth token`, where gh is the gh binary's name or path.
func GHAuthToken(gh string) func(ctx context.Context) ([]byte, error) {
	return func(ctx context.Context) ([]byte, error) {
		ctx, cancel := context.WithTimeout(ctx, ghTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, gh, "auth", "token")
		// A grandchild holding stdout open must not keep Wait blocked past the timeout.
		cmd.WaitDelay = time.Second
		return cmd.Output()
	}
}

const ghTimeout = 10 * time.Second
