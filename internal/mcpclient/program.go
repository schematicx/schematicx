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
type program struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	stdin  io.WriteCloser
	stdout *bufio.Reader
	stderr sync.WaitGroup

	mu     sync.Mutex
	nextID int64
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
	p := &program{cmd: cmd, cancel: cancel, stdin: stdin, stdout: bufio.NewReader(stdout)}
	p.stderr.Add(1)
	go func() {
		defer p.stderr.Done()
		lines := bufio.NewScanner(stderr)
		for lines.Scan() {
			log.Info("mcp server stderr", "server", s.Name, "line", lines.Text())
		}
	}()
	return p, nil
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return fmt.Sprintf("JSON-RPC error %d: %s", e.Code, e.Message) }

// request sends method and returns the result of its response. It is not yet bounded by ctx.
func (p *program) request(_ context.Context, method string, params any) (json.RawMessage, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.nextID++
	id := p.nextID
	if err := p.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	for {
		line, err := p.stdout.ReadBytes('\n')
		if err != nil {
			return nil, fmt.Errorf("read the answer to %s: %w", method, err)
		}
		var msg struct {
			ID     *int64          `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  *rpcError       `json:"error"`
		}
		if err := json.Unmarshal(line, &msg); err != nil {
			return nil, fmt.Errorf("read the answer to %s: %w", method, err)
		}
		if msg.Method != "" {
			// A notification or a request from the server; this client offers no capabilities to answer it with.
			if msg.ID != nil {
				refusal := map[string]any{"jsonrpc": "2.0", "id": *msg.ID, "error": rpcError{Code: -32601, Message: "method not found"}}
				if err := p.write(refusal); err != nil {
					return nil, err
				}
			}
			continue
		}
		if msg.ID == nil || *msg.ID != id {
			continue
		}
		if msg.Error != nil {
			return nil, fmt.Errorf("%s: %w", method, msg.Error)
		}
		return msg.Result, nil
	}
}

func (p *program) notify(_ context.Context, method string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.write(map[string]any{"jsonrpc": "2.0", "method": method})
}

func (p *program) write(msg any) error {
	line, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if _, err := p.stdin.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("write to the server: %w", err)
	}
	return nil
}

// close kills the program's process group and waits for it; being killed is how it is meant to end.
func (p *program) close() error {
	killErr := process.KillGroup(p.cmd)
	p.cancel()
	p.stderr.Wait()
	err := p.cmd.Wait()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		err = nil
	}
	return errors.Join(killErr, err)
}
