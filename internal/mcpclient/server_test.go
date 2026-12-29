package mcpclient_test

import (
	"bufio"
	"bytes"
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
	// modeNoisy writes a line to stderr longer than any line buffer, then more than a pipe holds, before answering.
	modeNoisy = "noisy"
	// modeLeak writes the value of leakVar to stderr on start, and answers tools/call with an error holding it.
	modeLeak = "leak"
	// modeDeaf, once the client has listed the tools twice, at connect and before a call, reads one byte of the next
	// message, creates callStarted(record) and stops reading stdin.
	modeDeaf = "deaf"
	// modePing pings the client with a string id and a numeric id before answering a tools/call, and answers it
	// only once both pings are answered with an empty result.
	modePing = "ping"
	// modeLeakVersion answers initialize with the value of leakVar as its protocol version.
	modeLeakVersion = "leak-version"
	// modeLeakMethod, at a tools/call, closes its stdin, sends a request whose method is the value of leakVar and exits.
	modeLeakMethod = "leak-method"
	// modeExitLong, followed by a length, at a tools/call writes a stderr line of that many bytes ending in exitLine,
	// then exits.
	modeExitLong = "exit-long-"
	// modeExitLeakLong at a tools/call writes a stderr line of leakVar's value, filler and exitLine, so long that only
	// the second half of the value is in its last maxDetail bytes, then exits.
	modeExitLeakLong = "exit-leak-long"
	// modeToolError answers a tools/call with toolErrorResult.
	modeToolError = "tool-error"
	// modeClosesStdin closes stdin before the final list reply so the next write fails while stdout stays open.
	modeClosesStdin = "closes-stdin"
	// modeFlood, at a tools/call, writes floodSize bytes without a newline and never answers.
	modeFlood = "flood"
	// modePingFlood, at a tools/call, stops reading stdin, sends pingFloodCount pings and never answers.
	modePingFlood = "ping-flood"
)

// floodSize is more than the client takes in one message.
const floodSize = 17 * 1024 * 1024

// pingFloodCount is far more pings than the client keeps unanswered, or than a pipe holds the answers of.
const pingFloodCount = 10000

// toolErrorResult is a tool result marked as an error, with every field MCP gives a result.
const toolErrorResult = `{"content":[{"type":"text","text":"no such city"}],"structuredContent":{"code":"E_CITY"},` +
	`"isError":true,"_meta":{"trace":"t-1"}}`

// leakVar is the variable whose value the leak mode writes out.
const leakVar = "MCPCLIENT_TEST_MARKER"

// exitLeakFiller is the length of the exit-leak-long mode's filler for value.
func exitLeakFiller(value string) int {
	return 4*1024 - (len(value) - len(value)/2) - len(exitLine) - len("\n")
}

// exitLine is the stderr line the exit mode writes before it exits.
const exitLine = "the exiting server gives up"

// lastNoisyLine is the stderr line the noisy mode writes after all the others.
const lastNoisyLine = "the noisy server is done"

// The ids of the ping mode's pings, one of each type JSON-RPC allows.
const (
	pingStringID = `"ping-1"`
	pingNumberID = `7`
)

// pidsFile is where the child mode writes "<server pid> <child pid>".
func pidsFile(record string) string {
	return record + ".pids"
}

// callStarted is the file the deaf mode creates once the call's first byte arrived.
func callStarted(record string) string {
	return record + ".call"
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
	if mode == modeLeak {
		fmt.Fprintln(os.Stderr, "starting with token", os.Getenv(leakVar))
	}

	in := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	pagedLists := 0
	var heldCall json.RawMessage
	pongs := map[string]bool{}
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
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(line, &msg); err != nil || msg.ID == nil {
			continue
		}
		if msg.Method == "" {
			pongs[string(msg.ID)] = compactEqual(msg.Result, "{}")
			if heldCall != nil && len(pongs) == 2 {
				result, rpcErr := pingCallAnswer(pongs)
				encode(out, reply(heldCall, result, rpcErr))
				heldCall = nil
			}
			continue
		}
		if msg.Method == "initialize" && mode == modeLeakVersion {
			result, _ := answer(msg.Method, msg.Params)
			if initialized, ok := result.(map[string]any); ok {
				initialized["protocolVersion"] = os.Getenv(leakVar)
			}
			encode(out, reply(msg.ID, result, nil))
			continue
		}
		if msg.Method == "tools/call" {
			if length, ok := strings.CutPrefix(mode, modeExitLong); ok {
				n, _ := strconv.Atoi(length)
				fmt.Fprintln(os.Stderr, strings.Repeat("z", n-len(exitLine))+exitLine)
				os.Exit(3)
			}
			switch mode {
			case modeHang, modeChild:
				continue
			case modeExitLeakLong:
				value := os.Getenv(leakVar)
				fmt.Fprintln(os.Stderr, value+strings.Repeat("z", exitLeakFiller(value))+exitLine)
				os.Exit(3)
			case modeExit:
				fmt.Fprintln(os.Stderr, exitLine)
				os.Exit(3)
			case modeSlow:
				time.Sleep(slowDelay)
			case modeFlood:
				_, _ = os.Stdout.Write(bytes.Repeat([]byte("x"), floodSize))
				time.Sleep(time.Hour)
			case modePingFlood:
				for i := range pingFloodCount {
					encode(out, map[string]any{"jsonrpc": "2.0", "id": 1000 + i, "method": "ping"})
				}
				time.Sleep(time.Hour)
			case modeToolError:
				encode(out, reply(msg.ID, json.RawMessage(toolErrorResult), nil))
				continue
			case modeNoisy:
				writeNoise()
			case modeLeak:
				encode(out, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{
					"code": -32000, "message": "bad credentials " + os.Getenv(leakVar),
				}})
				continue
			case modeLeakMethod:
				_ = os.Stdin.Close()
				encode(out, map[string]any{"jsonrpc": "2.0", "id": 1, "method": os.Getenv(leakVar)})
				os.Exit(0)
			case modePing:
				heldCall = msg.ID
				for _, id := range []string{pingStringID, pingNumberID} {
					encode(out, map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id), "method": "ping"})
				}
				continue
			}
		}
		result, rpcErr := answer(msg.Method, msg.Params)
		if msg.Method == "tools/list" && strings.Contains(string(msg.Params), `"cursor"`) {
			pagedLists++
		}
		if mode == modeClosesStdin && pagedLists == 2 {
			_ = os.Stdin.Close()
			encode(out, reply(msg.ID, result, rpcErr))
			time.Sleep(time.Hour)
		}
		encode(out, reply(msg.ID, result, rpcErr))
		if mode == modeDeaf && pagedLists == 2 {
			// Straight from stdin: nothing is buffered, as the client sends the call only after this answer.
			if _, err := os.Stdin.Read(make([]byte, 1)); err == nil {
				_ = os.WriteFile(callStarted(record), nil, 0o600) //nolint:gosec // record is a path in the test's own temporary folder
			}
			time.Sleep(time.Hour)
		}
	}
}

func reply(id json.RawMessage, result any, rpcErr map[string]any) map[string]any {
	r := map[string]any{"jsonrpc": "2.0", "id": id}
	if rpcErr != nil {
		r["error"] = rpcErr
	} else {
		r["result"] = result
	}
	return r
}

func encode(out *json.Encoder, msg any) {
	if err := out.Encode(msg); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// pingCallAnswer answers the held tools/call: with "pong" when both pings got an empty result, else with an error.
func pingCallAnswer(pongs map[string]bool) (any, map[string]any) {
	if !pongs[pingStringID] || !pongs[pingNumberID] {
		return nil, map[string]any{"code": -32000, "message": fmt.Sprintf("pings not answered right: %v", pongs)}
	}
	return map[string]any{"content": []map[string]any{{"type": "text", "text": "pong"}}, "isError": false}, nil
}

func compactEqual(raw json.RawMessage, want string) bool {
	var b bytes.Buffer
	return json.Compact(&b, raw) == nil && b.String() == want
}

// writeNoise writes one stderr line of 256 KiB, then 256 lines of 1 KiB, then lastNoisyLine.
func writeNoise() {
	fmt.Fprintln(os.Stderr, strings.Repeat("x", 256*1024))
	for range 256 {
		fmt.Fprintln(os.Stderr, strings.Repeat("y", 1024))
	}
	fmt.Fprintln(os.Stderr, lastNoisyLine)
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
