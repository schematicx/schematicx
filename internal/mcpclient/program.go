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
	"sync"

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
	stderr sync.WaitGroup
	// reading is closed when reading stdout has ended.
	reading chan struct{}

	writeMu sync.Mutex

	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan rpcMessage
	// stopped is why the program can no longer answer; it is set once, just before done is closed.
	stopped error
	done    chan struct{}
}

func environment(allowed []string) []string {
	var env []string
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
		reading: make(chan struct{}), pending: map[int64]chan rpcMessage{}, done: make(chan struct{}),
	}
	p.stderr.Add(1)
	go func() {
		defer p.stderr.Done()
		lines := bufio.NewScanner(stderr)
		for lines.Scan() {
			log.Info("mcp server stderr", "server", s.Name, "line", lines.Text())
		}
	}()
	go p.read(stdout)
	return p, nil
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return fmt.Sprintf("JSON-RPC error %d: %s", e.Code, e.Message) }

// read hands each response on stdout to the request waiting for it, until stdout ends.
func (p *program) read(stdout io.Reader) {
	defer close(p.reading)
	lines := bufio.NewReader(stdout)
	for {
		line, err := lines.ReadBytes('\n')
		if len(line) > 0 {
			p.handle(line)
		}
		if err != nil {
			p.stop(ErrServerStopped)
			return
		}
	}
}

func (p *program) handle(line []byte) {
	var msg rpcMessage
	if err := json.Unmarshal(line, &msg); err != nil {
		p.log.Warn("mcp server wrote a line that is not JSON-RPC", "server", p.name)
		return
	}
	if msg.Method != "" {
		// A notification or a request from the server; this client offers no capabilities to answer it with.
		if msg.ID != nil {
			refusal := map[string]any{"jsonrpc": "2.0", "id": *msg.ID, "error": rpcError{Code: -32601, Message: "method not found"}}
			if err := p.write(refusal); err != nil {
				p.log.Warn("mcp server: refuse its request", "server", p.name, "error", err)
			}
		}
		return
	}
	if msg.ID == nil {
		return
	}
	p.mu.Lock()
	answer, ok := p.pending[*msg.ID]
	delete(p.pending, *msg.ID)
	p.mu.Unlock()
	if ok {
		answer <- msg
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

	if err := p.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, fmt.Errorf("%s: %w", method, err)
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
		if errors.Is(context.Cause(ctx), errTimedOut) {
			p.end(method)
		}
		return nil, fmt.Errorf("%s: %w", method, ctx.Err())
	}
}

func result(method string, msg rpcMessage) (json.RawMessage, error) {
	if msg.Error != nil {
		return nil, fmt.Errorf("%s: %w", method, msg.Error)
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

func (p *program) notify(_ context.Context, method string) error {
	p.mu.Lock()
	stopped := p.stopped
	p.mu.Unlock()
	if stopped != nil {
		return fmt.Errorf("%s: %w", method, stopped)
	}
	if err := p.write(map[string]any{"jsonrpc": "2.0", "method": method}); err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	return nil
}

func (p *program) write(msg any) error {
	line, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if _, err := p.stdin.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("%w: write to it: %w", ErrServerStopped, err)
	}
	return nil
}

// close kills the program's process group and waits for it; being killed is how it is meant to end. It is called
// once; requests under way fail with ErrClosed unless the program had already stopped.
func (p *program) close() error {
	p.stop(ErrClosed)
	killErr := process.KillGroup(p.cmd)
	p.cancel()
	p.stderr.Wait()
	<-p.reading
	err := p.cmd.Wait()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		err = nil
	}
	return errors.Join(killErr, err)
}
