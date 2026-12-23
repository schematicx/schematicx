// Package github reads GitHub: the token to read it with, its login, and the issues of a repository and their label
// events. It never writes.
package github

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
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

// ForgettingTokenSource is a TokenSource that keeps its token between requests and can drop it, so the next Token
// fetches a fresh one.
type ForgettingTokenSource interface {
	TokenSource
	Forget()
}

// CommandTokenKeep is how long a CommandToken keeps a token: an app installation token lasts an hour.
const CommandTokenKeep = 50 * time.Minute

// CommandToken is an identity's token from token_command: the trimmed standard output of Argv[0] run with Argv[1:]
// and no shell, kept for CommandTokenKeep. Use it through a pointer; the zero Now means time.Now.
type CommandToken struct {
	Argv []string
	Now  func() time.Time

	mu      sync.Mutex
	token   string
	fetched time.Time
}

// Token returns the kept token while it is younger than CommandTokenKeep, else runs the command again. A failed run
// is an error naming the command, its exit status and the end of its standard error, never its standard output.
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

// Forget drops the kept token, so the next Token runs the command.
func (s *CommandToken) Forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = ""
}

func (s *CommandToken) now() time.Time {
	if s.Now == nil {
		return time.Now()
	}
	return s.Now()
}

func (s *CommandToken) run(ctx context.Context) (string, error) {
	if len(s.Argv) == 0 {
		return "", errors.New("no GitHub token: token_command is empty")
	}
	name := s.Argv[0]
	ctx, cancel := context.WithTimeout(ctx, ghTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, s.Argv[1:]...) //nolint:gosec // the operator's token_command from config.yaml, no shell
	// A grandchild holding stdout open must not keep Wait blocked past the timeout.
	cmd.WaitDelay = time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		// The error is built from the status and stderr only: stdout may hold a token.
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
		if tail := stderrTail(stderr.Bytes()); tail != "" {
			return "", fmt.Errorf("no GitHub token: token_command %s: %s: %s", name, status, tail)
		}
		return "", fmt.Errorf("no GitHub token: token_command %s: %s", name, status)
	}
	token := strings.TrimSpace(string(out))
	if token == "" {
		return "", fmt.Errorf("no GitHub token: token_command %s printed nothing", name)
	}
	return token, nil
}

const stderrTailBytes = 200

func stderrTail(stderr []byte) string {
	text := strings.TrimSpace(string(stderr))
	if len(text) > stderrTailBytes {
		text = "…" + strings.ToValidUTF8(text[len(text)-stderrTailBytes:], "")
	}
	return text
}
