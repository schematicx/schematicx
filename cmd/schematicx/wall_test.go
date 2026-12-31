package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

// wallEnv holds the port a test binary started with it, and every program it starts, may not open a TCP connection to.
const wallEnv = "SCHEMATICX_TEST_WALL"

// wallProbeEnv holds an address the walled test binary dials first, and a file it writes what came of it to, as
// <address>=<file>.
const wallProbeEnv = "SCHEMATICX_TEST_WALL_PROBE"

const wallConnected = "connected"

// standBehindWall puts the process behind the wall wallEnv names, if any, and probes it as wallProbeEnv says.
func standBehindWall() {
	if port := os.Getenv(wallEnv); port != "" {
		if err := raiseWall(port); err != nil {
			fmt.Fprintln(os.Stderr, "raise the test's wall:", err)
			os.Exit(1)
		}
	}
	address, file, ok := strings.Cut(os.Getenv(wallProbeEnv), "=")
	if !ok {
		return
	}
	_ = os.Unsetenv(wallProbeEnv)
	outcome := wallConnected
	conn, err := dialOnce(context.Background(), address)
	if err != nil {
		outcome = err.Error()
	} else {
		_ = conn.Close()
	}
	//nolint:gosec // the test that started this process names the file
	if err := os.WriteFile(file, []byte(outcome), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "write what the wall's probe found:", err)
		os.Exit(1)
	}
}

func dialOnce(ctx context.Context, address string) (net.Conn, error) {
	d := net.Dialer{Timeout: 5 * time.Second}
	return d.DialContext(ctx, "tcp", address)
}

// walled is the environment that keeps a child from address, and probes it into file, or none on a machine that
// cannot, which CI may not be. It fails the test when address does not answer this process, which has no wall.
func walled(t *testing.T, address, file string) []string {
	t.Helper()
	conn, err := dialOnce(t.Context(), address)
	if err != nil {
		t.Fatalf("%s does not answer without a wall: %v", address, err)
	}
	_ = conn.Close()
	if err := wallSupported(); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("this machine cannot keep a process from an address: %v", err)
		}
		t.Logf("runs without a wall in front of %s: %v", address, err)
		return nil
	}
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	return []string{wallEnv + "=" + port, wallProbeEnv + "=" + address + "=" + file}
}

// wantWalled fails the test unless the probe of a child started with env wrote to file that its address was refused.
func wantWalled(t *testing.T, who string, env []string, file string) {
	t.Helper()
	if env == nil {
		return
	}
	if outcome, err := os.ReadFile(file); err != nil || !strings.Contains(string(outcome), "permission denied") {
		t.Errorf("the %s's own dial past its wall = %q, %v; want permission denied", who, outcome, err)
	}
}
