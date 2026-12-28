package mcpclient

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/process"
)

// startEnv is what any program needs to start; nothing else of this process's environment is passed on unless named.
var startEnv = []string{"PATH", "HOME", "USER", "LANG", "TMPDIR"}

// program is an MCP server started as a program, spoken to with newline-delimited JSON-RPC on its stdin and stdout.
// Responses are matched to requests by id, so requests may overlap and a late answer is never taken for another's.
type program struct {
	name   string
	log    *slog.Logger
	cmd    *exec.Cmd
	cancel context.CancelFunc
	stdin  io.WriteCloser
	stderr stderrTail
	// reading is closed when reading stdout has ended.
	reading chan struct{}
	// writing is held while a line is written to stdin; a channel rather than a mutex, so waiting for it can end.
	writing chan struct{}

	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan rpcMessage
	// stopped is why the program can no longer answer; it is set once, just before done is closed.
	stopped error
	done    chan struct{}
}

func environment(allowed []string) []string {
	// Never nil: a command with a nil Env is given all of this process's environment.
	env := []string{}
	for _, name := range slices.Concat(startEnv, allowed) {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}

func startProgram(ctx context.Context, log *slog.Logger, s Server) (*program, error) {
	// The program outlives the ctx it is started with, so only close ends it.
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	cmd := exec.CommandContext(ctx, s.Command[0], s.Command[1:]...) //nolint:gosec // the command is the operator's config
	cmd.Env = environment(s.Env)
	process.KillGroupOnCancel(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("server %q: %w", s.Name, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("server %q: %w", s.Name, err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("server %q: %w", s.Name, err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start server %q: %w", s.Name, err)
	}
	p := &program{
		name: s.Name, log: log, cmd: cmd, cancel: cancel, stdin: stdin,
		stderr:  stderrTail{done: make(chan struct{})},
		reading: make(chan struct{}), writing: make(chan struct{}, 1),
		pending: map[int64]chan rpcMessage{}, done: make(chan struct{}),
	}
	go p.stderr.read(stderr)
	go p.read(ctx, stdout)
	return p, nil
}

// stderrTail keeps the last maxDetail bytes of a program's stderr, for the error of a program that stopped. Stderr is
// never logged: it is the server's own text and may hold anything.
type stderrTail struct {
	// done is closed when stderr has ended.
	done chan struct{}
	mu   sync.Mutex
	tail []byte
}

// read reads stderr to its end, so that the program never blocks writing to it.
func (t *stderrTail) read(stderr io.Reader) {
	defer close(t.done)
	buf := make([]byte, 32*1024)
	for {
		n, err := stderr.Read(buf)
		t.mu.Lock()
		t.tail = append(t.tail, buf[:n]...)
		if len(t.tail) > maxDetail {
			t.tail = append(t.tail[:0], t.tail[len(t.tail)-maxDetail:]...)
		}
		t.mu.Unlock()
		if err != nil {
			return
		}
	}
}

// lines is the tail's whole lines, without a first line that may be cut.
func (t *stderrTail) lines() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	tail := string(t.tail)
	if len(t.tail) == maxDetail {
		if _, rest, ok := strings.Cut(tail, "\n"); ok {
			tail = rest
		}
	}
	return strings.TrimRight(strings.ToValidUTF8(tail, ""), "\n")
}

// stderrGrace is how long a program that closed its stdout is given to end its stderr; a child it started may keep
// stderr open long after.
const stderrGrace = time.Second

// read hands each response on stdout to the request waiting for it, until stdout ends. Answers to the program's own
// requests are given up on when ctx ends.
func (p *program) read(ctx context.Context, stdout io.Reader) {
	defer close(p.reading)
	lines := bufio.NewReader(stdout)
	for {
		line, err := lines.ReadBytes('\n')
		if len(line) > 0 {
			p.handle(ctx, line)
		}
		if err != nil {
			select {
			case <-p.stderr.done:
			case <-time.After(stderrGrace):
			}
			p.stop(&ServerError{Detail: p.stderr.lines(), what: ErrServerStopped.Error(), cause: ErrServerStopped})
			return
		}
	}
}

func (p *program) handle(ctx context.Context, line []byte) {
	var msg rpcMessage
	if err := json.Unmarshal(line, &msg); err != nil {
		p.log.Warn("mcp server wrote a line that is not JSON-RPC", "server", p.name)
		return
	}
	if msg.isRequest() {
		// Answered aside, so that reading stdout goes on while the program is slow to read its stdin.
		go func() {
			if err := p.write(ctx, answer(msg)); err != nil {
				p.log.Warn("mcp server: answer its request", "server", p.name, "error", err)
			}
		}()
		return
	}
	id, ok := msg.responseID()
	if !ok {
		return
	}
	p.mu.Lock()
	waiting, ok := p.pending[id]
	delete(p.pending, id)
	p.mu.Unlock()
	if ok {
		waiting <- msg
	}
}

func (p *program) stop(reason error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped == nil {
		p.stopped = reason
		close(p.done)
	}
}

// request sends method and returns the result of its response. When the server's own time limit ends ctx, the
// program is ended, so that it is never asked again while still busy with an earlier request.
func (p *program) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	p.mu.Lock()
	if p.stopped != nil {
		p.mu.Unlock()
		return nil, fmt.Errorf("%s: %w", method, p.stopped)
	}
	p.nextID++
	id := p.nextID
	answer := make(chan rpcMessage, 1)
	p.pending[id] = answer
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.pending, id)
		p.mu.Unlock()
	}()

	if err := p.write(ctx, map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, p.failed(ctx, method, err)
	}
	select {
	case msg := <-answer:
		return result(method, msg)
	case <-p.done:
		select {
		case msg := <-answer:
			return result(method, msg)
		default:
			return nil, fmt.Errorf("%s: %w", method, p.stopped)
		}
	case <-ctx.Done():
		return nil, p.failed(ctx, method, ctx.Err())
	}
}

// failed is the error of a request that failed with err; when the server's own time limit ran out, it ends the program.
func (p *program) failed(ctx context.Context, method string, err error) error {
	if errors.Is(context.Cause(ctx), errTimedOut) {
		p.end(method)
	}
	return fmt.Errorf("%s: %w", method, err)
}

func result(method string, msg rpcMessage) (json.RawMessage, error) {
	if msg.Error != nil {
		return nil, fmt.Errorf("%s: %w", method, rpcFailure(msg.Error))
	}
	return msg.Result, nil
}

// end kills the program's process group after a request to it ran out of time.
func (p *program) end(method string) {
	p.stop(fmt.Errorf("%w: ended when %s ran out of time", ErrServerStopped, method))
	p.log.Warn("mcp server ended: a request ran out of time", "server", p.name, "method", method)
	if err := process.KillGroup(p.cmd); err != nil {
		p.log.Warn("mcp server: kill its process group", "server", p.name, "error", err)
	}
}

func (p *program) initialize(ctx context.Context) error {
	return handshake(ctx, p)
}

func (p *program) notify(ctx context.Context, method string) error {
	p.mu.Lock()
	stopped := p.stopped
	p.mu.Unlock()
	if stopped != nil {
		return fmt.Errorf("%s: %w", method, stopped)
	}
	if err := p.write(ctx, map[string]any{"jsonrpc": "2.0", "method": method}); err != nil {
		return p.failed(ctx, method, err)
	}
	return nil
}

// write writes msg as one line to stdin, giving up when ctx ends or the program stops, with the reason it stopped. A
// write given up on goes on until it is done or the program is ended, and holds up later writes until then, so that
// lines never interleave.
func (p *program) write(ctx context.Context, msg any) error {
	line, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	select {
	case p.writing <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	case <-p.done:
		return p.stopped
	}
	written := make(chan error, 1)
	go func() {
		_, err := p.stdin.Write(append(line, '\n'))
		<-p.writing
		written <- err
	}()
	select {
	case err := <-written:
		if err == nil {
			return nil
		}
		// A write fails when the program is ended, after the reason it stopped was set.
		select {
		case <-p.done:
			return p.stopped
		default:
			return fmt.Errorf("%w: write to it: %w", ErrServerStopped, err)
		}
	case <-ctx.Done():
		return ctx.Err()
	case <-p.done:
		return p.stopped
	}
}

// close kills the program's process group and waits for it; being killed is how it is meant to end. It is called
// once; requests under way fail with ErrClosed unless the program had already stopped.
func (p *program) close() error {
	p.stop(ErrClosed)
	killErr := process.KillGroup(p.cmd)
	p.cancel()
	<-p.stderr.done
	<-p.reading
	err := p.cmd.Wait()
	var exit *exec.ExitError
	// A program that exited by itself before it was killed makes Wait report the cancel.
	if errors.As(err, &exit) || errors.Is(err, context.Canceled) {
		err = nil
	}
	return errors.Join(killErr, err)
}
