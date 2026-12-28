//go:build linux

package mcpclient_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/mcpclient"
)

// exitWait is how long a killed process may take to be gone, generous for the race detector.
const exitWait = 10 * time.Second

// childServer connects to a program that starts a child, and returns the client with the program's and child's pids.
func childServer(t *testing.T) (*mcpclient.Client, string, []int) {
	t.Helper()
	server, record := modeServer(t, "child", modeChild, "echo")
	client := connect(t, discard(), server)
	raw, err := os.ReadFile(pidsFile(record))
	if err != nil {
		t.Fatalf("read the pids: %v", err)
	}
	var pids []int
	for _, field := range strings.Fields(string(raw)) {
		pid, err := strconv.Atoi(field)
		if err != nil {
			t.Fatalf("pids %q: %v", raw, err)
		}
		pids = append(pids, pid)
	}
	if len(pids) != 2 {
		t.Fatalf("pids %q, want the program's and the child's", raw)
	}
	return client, record, pids
}

// running reports whether pid is a live process; a zombie has exited and only waits to be reaped.
func running(pid int) bool {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
	return len(fields) > 0 && fields[0] != "Z" && fields[0] != "X"
}

// waitGone fails the test unless every pid is gone before exitWait.
func waitGone(t *testing.T, pids []int) {
	t.Helper()
	deadline := time.Now().Add(exitWait)
	for _, pid := range pids {
		for running(pid) {
			if time.Now().After(deadline) {
				t.Errorf("process %d still runs %v after close", pid, exitWait)
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

// waitFor fails the test unless done reports true before exitWait.
func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(exitWait)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen within %v", what, exitWait)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestClose_EndsTheProgramAndTheChildItStarted(t *testing.T) {
	// Given a connected program that started a child
	client, _, pids := childServer(t)
	for _, pid := range pids {
		if !running(pid) {
			t.Fatalf("process %d is not running before close", pid)
		}
	}

	// When closing the client
	err := client.Close()
	// Then close succeeds and neither the program nor its child runs
	if err != nil {
		t.Errorf("close: %v", err)
	}
	waitGone(t, pids)
}

func TestClose_DuringABlockingCallFailsTheCallAndEndsTheProgramAndItsChild(t *testing.T) {
	// Given a call to a program with a child, which blocks because the program never answers it
	client, record, pids := childServer(t)
	calls := make(chan error, 1)
	go func() {
		_, err := client.Call(t.Context(), "child", "echo", json.RawMessage(`{"text":"x"}`))
		calls <- err
	}()
	waitFor(t, "the program receiving the call", func() bool {
		raw, err := os.ReadFile(record)
		return err == nil && bytes.Contains(raw, []byte(`"tools/call"`))
	})

	// When closing the client
	closed := make(chan error, 1)
	go func() { closed <- client.Close() }()

	// Then close returns, the call fails saying the client closed, and neither process runs
	select {
	case err := <-closed:
		if err != nil {
			t.Errorf("close: %v", err)
		}
	case <-time.After(exitWait):
		t.Fatalf("close did not return within %v", exitWait)
	}
	select {
	case err := <-calls:
		if !errors.Is(err, mcpclient.ErrClosed) {
			t.Errorf("call error = %v, want one that is ErrClosed", err)
		}
	case <-time.After(exitWait):
		t.Fatalf("the call did not return within %v", exitWait)
	}
	waitGone(t, pids)
}

func TestClose_ASecondCloseGivesNoError(t *testing.T) {
	// Given a client that was closed
	client, _, _ := childServer(t)
	if err := client.Close(); err != nil {
		t.Fatalf("first close: %v", err)
	}

	// When closing it again
	err := client.Close()
	// Then the second close gives no error
	if err != nil {
		t.Errorf("second close: %v", err)
	}
}

func TestClose_ACallAfterCloseFailsSayingTheClientClosed(t *testing.T) {
	// Given a client that was closed
	client, _, _ := childServer(t)
	if err := client.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// When calling a tool
	_, err := client.Call(t.Context(), "child", "echo", json.RawMessage(`{"text":"x"}`))

	// Then the call fails saying the client closed
	if !errors.Is(err, mcpclient.ErrClosed) {
		t.Errorf("error = %v, want one that is ErrClosed", err)
	}
}

func TestClose_DuringAWriteToAProgramThatStoppedReadingFailsTheCallSayingTheClientClosed(t *testing.T) {
	// Given a call to a program that stops reading its input, with a text larger than a pipe holds
	deaf, record := modeServer(t, "deaf", modeDeaf, "echo")
	client, err := mcpclient.Connect(t.Context(), discard(), []mcpclient.Server{deaf})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	calls := make(chan error, 1)
	go func() {
		_, err := echo(t, client, "deaf", strings.Repeat("x", 1024*1024))
		calls <- err
	}()
	waitFor(t, "the program to stop reading", func() bool {
		raw, err := os.ReadFile(record)
		return err == nil && bytes.Count(raw, []byte(`"cursor"`)) == 2
	})

	// When closing the client
	if err := client.Close(); err != nil {
		t.Errorf("close: %v", err)
	}

	// Then the call fails saying the client closed
	select {
	case err := <-calls:
		if !errors.Is(err, mcpclient.ErrClosed) {
			t.Errorf("call error = %v, want one that is ErrClosed", err)
		}
	case <-time.After(exitWait):
		t.Fatalf("the call did not return within %v", exitWait)
	}
}
