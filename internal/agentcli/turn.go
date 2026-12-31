package agentcli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/process"
)

// maxStderrBytes is how much of the end of the program's stderr is kept for the failure reason.
const maxStderrBytes = 16 << 10

// maxCodexStderr is how many characters of the end of codex's stderr a failure reason keeps.
const maxCodexStderr = 2000

// claude's stream-json lines can carry whole files, far beyond bufio's 64 KiB default.
const maxLineBytes = 10 << 20

// Turn is one start of an agent's program: Program run with Args in Dir with Env, reading Stdin when Provider is
// codex. Now dates its outputs, Log gets what the turn skips.
type Turn struct {
	Program  string
	Provider string
	Args     []string
	Dir      string
	Env      []string
	Stdin    string
	Now      func() time.Time
	Log      *slog.Logger
}

// TurnEnd is how a turn ended: StartFailure when the program never started, else what its stream reported, its exit and
// the tail of its stderr.
type TurnEnd struct {
	Provider     string
	StartFailure string
	Usage        factory.Usage
	SawResult    bool
	Session      string
	LastMessage  string
	ResultError  string
	WaitErr      error
	Stderr       string
}

// Run runs t under ctx until the program exits, calling onLine with the outputs of each line it reads and the
// session the stream has named so far. An error from onLine stops the program and is Run's error; the program's
// own failures are in TurnEnd. Children the program leaves behind are killed when it exits.
func (t Turn) Run(ctx context.Context, onLine func(outputs []Output, session string) error) (TurnEnd, error) {
	ctx, kill := context.WithCancelCause(ctx)
	defer kill(nil)
	cmd := exec.CommandContext(ctx, t.Program, t.Args...) //nolint:gosec // program is the configured claude or codex binary from Program; arguments are built by the caller, no shell
	cmd.Dir = t.Dir
	cmd.Env = t.Env
	if t.Provider == ProviderCodex {
		cmd.Stdin = strings.NewReader(t.Stdin)
	}
	process.KillGroupOnCancel(cmd)
	cmd.WaitDelay = process.DrainDelay
	// Pipes of our own, not exec's, so Wait returns when claude exits even while a child of it holds them open.
	stdout, stdoutW, err := os.Pipe()
	if err != nil {
		return TurnEnd{Provider: t.Provider, StartFailure: startFailure(t.Provider, err)}, nil
	}
	defer func() { _ = stdout.Close() }()
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdoutW.Close()
		return TurnEnd{Provider: t.Provider, StartFailure: startFailure(t.Provider, err)}, nil
	}
	defer func() { _ = stderrR.Close() }()
	cmd.Stdout, cmd.Stderr = stdoutW, stderrW
	startErr := cmd.Start()
	_, _ = stdoutW.Close(), stderrW.Close()
	if startErr != nil {
		return TurnEnd{Provider: t.Provider, StartFailure: startFailure(t.Provider, startErr)}, nil
	}
	stderr := &tailBuffer{max: maxStderrBytes}
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		_, _ = io.Copy(stderr, stderrR)
	}()
	var waitErr error
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		waitErr = cmd.Wait()
	}()
	drained := make(chan struct{})
	defer close(drained)
	go closeAfterDrain(exited, drained, stdout, stderrR)

	parser, readErr := t.read(stdout, onLine)
	if readErr != nil {
		// Nobody reads claude's stdout any more, so it would block on a full pipe until the time limit.
		kill(readErr)
	}
	<-exited
	// Background children of claude, such as a dev server, would outlive the turn and write into a removed worktree.
	if err := process.KillGroup(cmd); err != nil {
		t.Log.Warn("kill claude's process group", "err", err)
	}
	<-stderrDone
	if readErr != nil {
		return TurnEnd{Provider: t.Provider}, readErr
	}
	usage, sawResult := parser.Result()
	return TurnEnd{
		Provider: t.Provider, Usage: usage, SawResult: sawResult, Session: parser.SessionID(),
		LastMessage: parser.LastMessage(), ResultError: parser.ResultError(), WaitErr: waitErr, Stderr: stderr.String(),
	}, nil
}

// read feeds stdout's lines to the provider's parser and hands each line's outputs to onLine, then the tool calls left
// without an answer, and returns the parser. Its error is only onLine's; a line it cannot read is logged and skipped.
// stdout closed under it ends the stream as EOF does.
func (t Turn) read(stdout io.Reader, onLine func(outputs []Output, session string) error) (Parser, error) {
	var parser Parser = NewStreamParser(t.Log)
	if t.Provider == ProviderCodex {
		parser = NewCodexParser(t.Log)
	}
	reader := bufio.NewReaderSize(stdout, 64<<10)
	for {
		line, tooLong, readErr := readLine(reader, maxLineBytes)
		var outputs []Output
		if tooLong {
			t.Log.Warn("skip a claude output line over the limit", "limit_bytes", maxLineBytes)
			outputs = parser.Skipped(line, t.Now())
		} else if len(line) > 0 {
			outputs = parser.Feed(line, t.Now())
		}
		if tooLong || len(line) > 0 {
			if err := onLine(outputs, parser.SessionID()); err != nil {
				return nil, err
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) && !errors.Is(readErr, os.ErrClosed) {
				t.Log.Warn("read claude output", "err", readErr)
				// Drain the rest so claude is not blocked writing to a full pipe.
				_, _ = io.Copy(io.Discard, stdout)
			}
			// A killed program's last calls never get their answers; they are the steps that tell why it ended.
			if unanswered := parser.Unanswered(t.Now()); len(unanswered) > 0 {
				if err := onLine(unanswered, parser.SessionID()); err != nil {
					return nil, err
				}
			}
			return parser, nil
		}
	}
}

// skippedPrefixBytes is how much of a line over the limit is kept for the parser to tell what it answered.
const skippedPrefixBytes = 64 << 10

// readLine reads up to the next newline and returns the line without it, or tooLong and the line's first
// skippedPrefixBytes when it is longer than limit, having read past it all the same so the next call starts on the
// following line.
func readLine(r *bufio.Reader, limit int) (line []byte, tooLong bool, err error) {
	for {
		chunk, err := r.ReadSlice('\n')
		if !tooLong {
			if len(line)+len(chunk) > limit+1 {
				tooLong = true
				line = append(line, chunk...)
				line = line[:min(len(line), skippedPrefixBytes)]
			} else {
				line = append(line, chunk...)
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return bytes.TrimRight(line, "\r\n"), tooLong, err
	}
}

// closeAfterDrain closes files process.DrainDelay after exited, so their readers end, unless done comes first.
func closeAfterDrain(exited, done <-chan struct{}, files ...*os.File) {
	select {
	case <-exited:
	case <-done:
		return
	}
	timer := time.NewTimer(process.DrainDelay)
	defer timer.Stop()
	select {
	case <-timer.C:
		for _, f := range files {
			_ = f.Close()
		}
	case <-done:
	}
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	max int
	buf []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.buf = append(b.buf, p...)
	if over := len(b.buf) - b.max; over > 0 {
		b.buf = append(b.buf[:0], b.buf[over:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	return string(b.buf)
}

// ExitReason is how the program exited, for a TurnEnd with a WaitErr: for claude the first non-empty line it printed to
// stderr, for codex the end of its stderr.
func (e TurnEnd) ExitReason() string {
	if e.Provider == ProviderCodex {
		return codexExitReason(e.Stderr, e.WaitErr)
	}
	return exitReason(e.Stderr, e.WaitErr)
}

// ResumeRefused reports whether the end shows the program refused to resume its session: no session or thread named,
// no result, and an error. claude's error is its exit; codex may also report it as an error line, and does not name the
// thread when it cannot resume it.
func (e TurnEnd) ResumeRefused() bool {
	if e.SawResult || e.Session != "" {
		return false
	}
	if e.Provider == ProviderCodex {
		return e.WaitErr != nil || e.ResultError != ""
	}
	return e.WaitErr != nil && e.ResultError == ""
}

// RefusalReason is why the program refused to resume, for a TurnEnd ResumeRefused accepts.
func (e TurnEnd) RefusalReason() string {
	if e.ResultError != "" {
		return e.ResultError
	}
	return e.ExitReason()
}

// exitReason is the first non-empty line claude printed to stderr, else how it exited.
func exitReason(stderr string, waitErr error) string {
	if line := firstNonEmptyLine(stderr); line != "" {
		return line
	}
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		if code := exitErr.ExitCode(); code >= 0 {
			return fmt.Sprintf("claude exited with code %d", code)
		}
		return "claude was stopped: " + exitErr.String()
	}
	return "claude failed: " + waitErr.Error()
}

// codexExitReason is how codex exited, with the end of what it printed to stderr.
func codexExitReason(stderr string, waitErr error) string {
	var exitErr *exec.ExitError
	if !errors.As(waitErr, &exitErr) {
		return "codex failed: " + waitErr.Error()
	}
	if exitErr.ExitCode() < 0 {
		return "codex was stopped: " + exitErr.String()
	}
	output := strings.TrimSpace(stderr)
	if runes := []rune(output); len(runes) > maxCodexStderr {
		output = strings.TrimSpace(string(runes[len(runes)-maxCodexStderr:]))
	}
	if output == "" {
		output = "no output"
	}
	return fmt.Sprintf("codex exited with code %d: %s", exitErr.ExitCode(), output)
}
