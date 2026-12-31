package main

import (
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
)

func TestThreePrograms_TheGatewayKeepsNoTextOfAnAgentsReportOrTurnOutput(t *testing.T) {
	// Given the engine alone on a home whose fake GitHub admits issue 7 as M-1, a gateway logging everything for it, a
	// runner reaching only the gateway, and a claude that reports a marker and prints it in its turn output
	const marker = "marker-7c1f-only-in-the-agents-words"
	records := t.TempDir()
	fakeClaudeOnPath(t, fakeclaude.Header(t)+
		"tool report '{\"progress\":\""+marker+"\"}' '"+records+"/report'\n"+
		"finish_ok\n"+
		`echo '{"type":"system","subtype":"init","cwd":"w","session_id":"s","tools":[],"model":"m"}'`+"\n"+
		`echo '{"type":"assistant","message":{"id":"msg_01","type":"message","role":"assistant","model":"m",`+
		`"content":[{"type":"text","text":"`+marker+`"}],"usage":{"input_tokens":1,"output_tokens":1}},"session_id":"s"}'`+
		"\n"+
		`echo '{"type":"result","subtype":"success","is_error":false,"duration_ms":1,"num_turns":1,`+
		`"result":"`+marker+`","session_id":"s","usage":{"input_tokens":1,"output_tokens":1}}'`)
	_, clone, token, opts := runHome(t)
	t.Setenv(runnerKeyEnv, "the-runners-key")
	opts.engineOnly = true
	engine, stopEngine := startWithOptions(t, opts)
	gatewayDir := gatewayFolder(t, engine, "")
	var logged syncBuffer
	gw := startGatewayLogging(t, gatewayDir, opts.github.GitHubURL, homeOrigins(t, opts.home),
		slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { stopEngine() })
	runnerDir := t.TempDir()
	placeClone(t, gitOutput(t, clone, "remote", "get-url", "origin"), runnerDir)
	startRunner(t, "--dir", runnerDir, "--gateway", gw, "--name", "laptop")

	// When the engine runs M-1 until it ends
	cookie := signInCookie(t, engine, token)
	d := getDetail(t, engine, cookie)
	for deadline := time.Now().Add(30 * time.Second); d.Status != "done" && d.Status != "failed"; {
		if time.Now().After(deadline) {
			t.Fatalf("M-1 did not end; it reads %+v", d)
		}
		time.Sleep(20 * time.Millisecond)
		d = getDetail(t, engine, cookie)
	}

	// Then the marker reached the engine through the gateway, and is in neither the gateway's log nor its folder
	if report, err := os.ReadFile(filepath.Join(records, "report")); err != nil ||
		!strings.Contains(string(report), `"result"`) || strings.Contains(string(report), `"isError":true`) {
		t.Errorf("the agent's report call answered %q, %v; want a result", report, err)
	}
	if d.Status != "done" {
		t.Errorf("M-1 = %+v, want done", d)
	}
	if strings.Contains(logged.String(), marker) {
		t.Errorf("the gateway's log holds the agent's words:\n%s", logged.String())
	}
	err := filepath.WalkDir(gatewayDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), marker) {
			t.Errorf("%s in the gateway's folder holds the agent's words", filepath.Base(path))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
