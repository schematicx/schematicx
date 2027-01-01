// Package fakeclaude lets a test's fake claude script call tools on its run's MCP endpoint as claude does, by running
// the test binary itself as the MCP client. It is for tests only.
package fakeclaude

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"syscall"
	"testing"
)

// The fake claude runs the test binary with these set to call a tool on the run's MCP endpoint.
const (
	envTool      = "SCHEMATICX_FAKE_CLAUDE_TOOL"
	envArgs      = "SCHEMATICX_FAKE_CLAUDE_ARGS"
	envOut       = "SCHEMATICX_FAKE_CLAUDE_OUT"
	envMCPConfig = "SCHEMATICX_FAKE_CLAUDE_MCP_CONFIG"
	envMCPURL    = "SCHEMATICX_FAKE_CODEX_MCP_URL"
	// envList set to 1 makes the call a tools/list instead of a tools/call.
	envList = "SCHEMATICX_FAKE_CLAUDE_LIST"
	// envStep set to stepInitialize or stepCall sends only the handshake or only the call after it; unset sends both.
	envStep = "SCHEMATICX_FAKE_CLAUDE_STEP"
)

const (
	stepInitialize = "initialize"
	stepCall       = "call"
)

// EnvPRSummary names an sh script that a fake claude runs with its arguments in place of its own script when called
// with --output-format text, as for a PR summary. Unset, such a call exits 1 with no output.
const EnvPRSummary = "SCHEMATICX_FAKE_CLAUDE_PR_SUMMARY"

// EnvRecordTmpdir names a file to which a fake claude appends the TMPDIR it got, as one line, before its own script.
const EnvRecordTmpdir = "SCHEMATICX_FAKE_CLAUDE_RECORD_TMPDIR"

// EnvRun is an sh command a fake claude runs after recording its TMPDIR and before its own script, exiting 8 when the
// command fails.
const EnvRun = "SCHEMATICX_FAKE_CLAUDE_RUN"

// OKFinishArgs are the finish arguments the header's finish_ok hands in.
const OKFinishArgs = `{"summary":"The button gets the label Save.","short":"labelled the button"}`

// Main acts as the MCP client and exits when the test binary was run by a fake claude's or codex's tool call; else it
// returns.
// Call it first in TestMain.
func Main() {
	tool := os.Getenv(envTool)
	if tool == "" {
		return
	}
	if err := callTool(tool); err != nil {
		fmt.Fprintln(os.Stderr, "fake claude:", err)
		os.Exit(1)
	}
	os.Exit(0)
}

// Header opens a fake claude's sh script. It defines `tool NAME ARGS [OUT]`, which calls the tool NAME with the JSON
// ARGS on the run's MCP endpoint as claude would, without the race detector's 1s sleep at exit, writing the JSON-RPC
// answer to OUT when given and exiting 9 when the call fails, `list OUT`, which writes the answer to tools/list to OUT
// that way, `finish ARGS [OUT]`, which calls finish that way, and `finish_ok`, which calls finish with OKFinishArgs.
// `initialize` sends only the handshake that tool sends first, and `call NAME ARGS [OUT]` is tool without it.
// $mcp_config is the --mcp-config claude got and $resume its --resume, empty without one. A call with
// --output-format text runs the script EnvPRSummary names on claude's stdin; any other call reads its stdin into
// $prompt, then does what EnvRecordTmpdir and EnvRun ask.
func Header(t testing.TB) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return `mcp_config=; resume=; prev=; summary=
for a in "$@"; do
  [ "$prev" = --mcp-config ] && mcp_config=$a
  [ "$prev" = --resume ] && resume=$a
  [ "$prev" = --output-format ] && [ "$a" = text ] && summary=1
  prev=$a
done
if [ -n "$summary" ]; then
  [ -n "$` + EnvPRSummary + `" ] && exec sh "$` + EnvPRSummary + `" "$@"
  exit 1
fi
prompt=$(cat)
[ -n "$` + EnvRecordTmpdir + `" ] && printf '%s\n' "$TMPDIR" >> "$` + EnvRecordTmpdir + `"
if [ -n "$` + EnvRun + `" ]; then sh -c "$` + EnvRun + `" || exit 8; fi
tool() { GORACE="${GORACE:+$GORACE }atexit_sleep_ms=0" ` + envTool + `="$1" ` + envArgs + `="$2" ` + envOut + `="$3" ` + envList + `="$4" ` + envStep + `="$5" ` + envMCPConfig + `="$mcp_config" '` +
		self + `' || exit 9; }
list() { tool list '' "$1" 1; }
initialize() { tool initialize '' '' '' ` + stepInitialize + `; }
call() { tool "$1" "$2" "$3" '' ` + stepCall + `; }
finish() { tool finish "$1" "$2"; }
finish_ok() { finish '` + OKFinishArgs + `'; }
`
}

// CodexHeader opens a fake codex's sh script. It reads codex's stdin into $prompt, takes $mcp_url from the
// -c mcp_servers.schematicx.url= argument and $resume from the argument after resume, and defines tool, list, finish
// and finish_ok as Header does, calling the endpoint at $mcp_url. When record is not "", it writes its arguments, each
// ended by a NUL, to record/args, its environment to record/env and its stdin to record/stdin.
func CodexHeader(t testing.TB, record string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	header := `mcp_url=; resume=; prev=
for a in "$@"; do
  if [ "$prev" = -c ]; then
    case "$a" in mcp_servers.schematicx.url=*) mcp_url=${a#mcp_servers.schematicx.url=}; mcp_url=${mcp_url#\"}; mcp_url=${mcp_url%\"} ;; esac
  fi
  [ "$prev" = resume ] && resume=$a
  prev=$a
done
`
	if record != "" {
		header += `for a in "$@"; do printf '%s\0' "$a"; done > '` + record + `/args'
env > '` + record + `/env'
cat > '` + record + `/stdin'
prompt=$(cat '` + record + `/stdin')
`
	} else {
		header += "prompt=$(cat)\n"
	}
	return header + `tool() { GORACE="${GORACE:+$GORACE }atexit_sleep_ms=0" ` + envTool + `="$1" ` + envArgs + `="$2" ` + envOut +
		`="$3" ` + envList + `="$4" ` + envMCPURL + `="$mcp_url" '` + self + `' || exit 9; }
list() { tool list '' "$1" 1; }
finish() { tool finish "$1" "$2"; }
finish_ok() { finish '` + OKFinishArgs + `'; }
`
}

// WriteExecutable writes an executable file at path holding body.
func WriteExecutable(t testing.TB, path, body string) {
	t.Helper()
	// A process forked while the file is open for writing would hold that descriptor until its exec, and running the
	// file then fails with "text file busy". Holding ForkLock keeps forks of parallel tests out of that window.
	syscall.ForkLock.RLock()
	err := os.WriteFile(path, []byte(body), 0o755) //nolint:gosec // the file is a test's own script and must be run
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
}

// Post posts one JSON-RPC body to an MCP endpoint, never through a proxy.
func Post(ctx context.Context, url, body string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return (&http.Client{Transport: &http.Transport{}}).Do(req)
}

// callTool initializes the server at the fake codex's MCP URL, or else the one named schematicx in the MCP config,
// then calls tool with the arguments, or lists the tools when envList is set.
func callTool(tool string) error {
	url := os.Getenv(envMCPURL)
	if url == "" {
		var config struct {
			MCPServers map[string]struct {
				URL string `json:"url"`
			} `json:"mcpServers"`
		}
		if err := json.Unmarshal([]byte(os.Getenv(envMCPConfig)), &config); err != nil {
			return fmt.Errorf("read the MCP config: %w", err)
		}
		url = config.MCPServers["schematicx"].URL
	}
	step := os.Getenv(envStep)
	if step != stepCall {
		initialize := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`
		if _, err := postRPC(url, initialize); err != nil {
			return err
		}
	}
	if step == stepInitialize {
		return nil
	}
	request := `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`
	if os.Getenv(envList) == "" {
		params, err := json.Marshal(map[string]any{"name": tool, "arguments": json.RawMessage(os.Getenv(envArgs))})
		if err != nil {
			return err
		}
		request = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":` + string(params) + `}`
	}
	answer, err := postRPC(url, request)
	if err != nil {
		return err
	}
	if out := os.Getenv(envOut); out != "" {
		return os.WriteFile(out, answer, 0o600)
	}
	return nil
}

func postRPC(url, body string) ([]byte, error) {
	resp, err := Post(context.Background(), url, body)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("POST %s: %d %s", url, resp.StatusCode, answer)
	}
	return answer, nil
}
