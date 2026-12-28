package mcpclient_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
)

// serverArg as the first argument makes the test binary act as a small MCP server instead of running the tests.
const serverArg = "mcp-test-server"

var testTools = []map[string]any{
	{
		"name":        "echo",
		"description": "Answers with the text it was given.",
		"inputSchema": map[string]any{
			"type":       "object",
			"properties": map[string]any{"text": map[string]any{"type": "string"}},
			"required":   []string{"text"},
		},
	},
	{
		"name":        "add",
		"description": "Adds two numbers.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"a": map[string]any{"type": "number"},
				"b": map[string]any{"type": "number"},
			},
		},
	},
	{
		"name":        "secret",
		"description": "Tells a secret.",
		"inputSchema": map[string]any{"type": "object"},
	},
	{
		"name":        "env",
		"description": "Prints the server's environment.",
		"inputSchema": map[string]any{"type": "object"},
	},
}

// toolsPerPage is below the number of tools, so listing them all takes more than one page.
const toolsPerPage = 3

// The test server's modes, which change how it answers tools/call; any other mode answers normally.
const (
	modeHang = "hang"
	modeExit = "exit"
	modeSlow = "slow"
	// modeChild starts a child process, writes the server's and the child's pids to
	// pidsFile(record), and never answers a tools/call.
	modeChild = "child"
)

// pidsFile is where the child mode writes "<server pid> <child pid>".
func pidsFile(record string) string {
	return record + ".pids"
}

// slowDelay is how long the slow mode waits before answering a tools/call.
const slowDelay = 500 * time.Millisecond

// runTestServer speaks MCP on stdin and stdout, appending every line it receives to the file at record.
func runTestServer(record, mode string) {
	fmt.Fprintln(os.Stderr, "test server starting")
	//nolint:gosec // record is a path in the test's own temporary folder
	f, err := os.OpenFile(record, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	if mode == modeChild {
		startChild(record)
	}

	in := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	for in.Scan() {
		line := in.Bytes()
		if _, err := f.Write(append(append([]byte{}, line...), '\n')); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(line, &msg); err != nil || msg.ID == nil {
			continue
		}
		if msg.Method == "tools/call" {
			switch mode {
			case modeHang, modeChild:
				continue
			case modeExit:
				os.Exit(3)
			case modeSlow:
				time.Sleep(slowDelay)
			}
		}
		result, rpcErr := answer(msg.Method, msg.Params)
		reply := map[string]any{"jsonrpc": "2.0", "id": msg.ID}
		if rpcErr != nil {
			reply["error"] = rpcErr
		} else {
			reply["result"] = result
		}
		if err := out.Encode(reply); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}

// startChild starts a long sleep and writes both pids, renaming the file into place so it is never read half written.
func startChild(record string) {
	child := exec.CommandContext(context.Background(), "sleep", "300")
	if err := child.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	tmp := pidsFile(record) + ".tmp"
	pids := fmt.Sprintf("%d %d", os.Getpid(), child.Process.Pid)
	//nolint:gosec // record is a path in the test's own temporary folder
	if err := os.WriteFile(tmp, []byte(pids), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	//nolint:gosec // record is a path in the test's own temporary folder
	if err := os.Rename(tmp, pidsFile(record)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func answer(method string, params json.RawMessage) (any, map[string]any) {
	switch method {
	case "initialize":
		return map[string]any{
			"protocolVersion": "2025-06-18",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "test", "version": "1"},
		}, nil
	case "tools/list":
		var p struct {
			Cursor string `json:"cursor"`
		}
		_ = json.Unmarshal(params, &p)
		start := 0
		if p.Cursor != "" {
			start, _ = strconv.Atoi(p.Cursor)
		}
		end := min(start+toolsPerPage, len(testTools))
		result := map[string]any{"tools": testTools[start:end]}
		if end < len(testTools) {
			result["nextCursor"] = strconv.Itoa(end)
		}
		return result, nil
	case "tools/call":
		var p struct {
			Name      string `json:"name"`
			Arguments struct {
				Text string  `json:"text"`
				A    float64 `json:"a"`
				B    float64 `json:"b"`
			} `json:"arguments"`
		}
		_ = json.Unmarshal(params, &p)
		var text string
		switch p.Name {
		case "echo":
			text = p.Arguments.Text
		case "add":
			text = strconv.FormatFloat(p.Arguments.A+p.Arguments.B, 'f', -1, 64)
		case "secret":
			text = "the secret"
		case "env":
			env := os.Environ()
			sort.Strings(env)
			text = strings.Join(env, "\n")
		default:
			return nil, map[string]any{"code": -32602, "message": "unknown tool " + p.Name}
		}
		return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": false}, nil
	default:
		return nil, map[string]any{"code": -32601, "message": "method not found: " + method}
	}
}
