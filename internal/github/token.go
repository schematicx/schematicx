// Package github reads GitHub: the token to read it with, its login, and the issues of a repository and their label
// events. It never writes.
package github

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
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

// The sources EnvOrGH names; an EnvToken names its variable.
const (
	SourceEnv = "GITHUB_TOKEN"
	// SourceGH holds a '=', which no variable's name can, so a variable named gh is not taken for the gh CLI.
	SourceGH = "cli=gh"
)

// SourcedTokenSource is a TokenSource that also names where each token came from: SourceGH or the
// name of an environment variable.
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

// EnvToken is an identity's token, or the main one of a gateway naming its variable: the environment variable Name, trimmed.
type EnvToken struct {
	Name string
	// LookupEnv reads an environment variable, like os.LookupEnv.
	LookupEnv func(key string) (string, bool)
}

// Token returns the trimmed value of the variable Name, and an error naming the variable when it is unset or blank.
func (s EnvToken) Token(ctx context.Context) (string, error) {
	token, _, err := s.SourcedToken(ctx)
	return token, err
}

// SourcedToken is Token, also naming the variable as the token's source.
func (s EnvToken) SourcedToken(context.Context) (token, source string, err error) {
	if s.LookupEnv != nil {
		if v, ok := s.LookupEnv(s.Name); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), s.Name, nil
		}
	}
	return "", "", &TokenSourceError{Text: fmt.Sprintf("no GitHub token: %s is unset or blank", s.Name), Env: s.Name}
}

// TokenSourceError is an EnvToken or a CommandToken giving no token. Its text names the variable, or the program and its
// exit status, and never holds a token.
type TokenSourceError struct {
	Text string
	// Env is the variable that is unset or blank, "" for a token_command.
	Env string
}

func (e *TokenSourceError) Error() string { return e.Text }

// GHAuthToken returns a func running `<gh> auth token`, where gh is the gh binary's name or path, without the variables
// hiddenEnvs in its environment.
func GHAuthToken(gh string, hiddenEnvs ...string) func(ctx context.Context) ([]byte, error) {
	return func(ctx context.Context) ([]byte, error) {
		ctx, cancel := context.WithTimeout(ctx, ghTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, gh, "auth", "token")
		cmd.Env = environWithout(hiddenEnvs)
		// A grandchild holding stdout open must not keep Wait blocked past the timeout.
		cmd.WaitDelay = time.Second
		return cmd.Output()
	}
}

const ghTimeout = 10 * time.Second

// environWithout is this program's environment without the variables names.
func environWithout(names []string) []string {
	return slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(names, name)
	})
}

// ForgettingTokenSource is a TokenSource that keeps its token between requests and can drop it, so the next Token
// fetches a fresh one.
type ForgettingTokenSource interface {
	TokenSource
	// Forget drops the kept token when it is rejected, the token GitHub refused, and keeps any other.
	Forget(rejected string)
}

// CommandTokenKeep is how long a CommandToken keeps a token: an app installation token lasts an hour.
const CommandTokenKeep = 50 * time.Minute

// CommandToken is an identity's token from token_command: the trimmed standard output of Argv[0] run with Argv[1:]
// and no shell, kept for CommandTokenKeep. Use it through a pointer; the zero Now means time.Now.
type CommandToken struct {
	Argv []string
	Now  func() time.Time
	// HiddenEnvs are the variables the command does not get.
	HiddenEnvs []string

	mu      sync.Mutex
	token   string
	fetched time.Time
}

// Token returns the kept token while it is younger than CommandTokenKeep, else runs the command again. A failed run
// is an error naming the command and its exit status, never its output: either stream may hold a token.
func (s *CommandToken) Token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.token != "" && now.Sub(s.fetched) < CommandTokenKeep {
		return s.token, nil
	}
	token, err := s.run(ctx)
	if err != nil {
		return "", err
	}
	s.token, s.fetched = token, now
	return token, nil
}

// Forget drops the kept token when it is rejected, so the next Token runs the command. A newer token is kept: a late
// 401 for a request sent with an older token says nothing about it.
func (s *CommandToken) Forget(rejected string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token == rejected {
		s.token = ""
	}
}

func (s *CommandToken) now() time.Time {
	if s.Now == nil {
		return time.Now()
	}
	return s.Now()
}

func (s *CommandToken) run(ctx context.Context) (string, error) {
	if len(s.Argv) == 0 {
		return "", &TokenSourceError{Text: "no GitHub token: token_command is empty"}
	}
	name := s.Argv[0]
	ctx, cancel := context.WithTimeout(ctx, ghTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, s.Argv[1:]...) //nolint:gosec // the operator's token_command from config.yaml, no shell
	cmd.Env = environWithout(s.HiddenEnvs)
	// A grandchild holding stdout open must not keep Wait blocked past the timeout.
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		status := "could not run"
		if errors.As(err, &exitErr) {
			status = exitErr.String()
		} else if !errors.Is(err, context.DeadlineExceeded) {
			status = err.Error()
		}
		if ctx.Err() != nil {
			status += " (" + ctx.Err().Error() + ")"
		}
		return "", &TokenSourceError{Text: fmt.Sprintf("no GitHub token: token_command %s: %s", name, status)}
	}
	token := strings.TrimSpace(string(out))
	if token == "" {
		return "", &TokenSourceError{Text: fmt.Sprintf("no GitHub token: token_command %s printed nothing", name)}
	}
	return token, nil
}
