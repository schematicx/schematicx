package main

import (
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestNewConns_ClosesAConnectionReportedNewAfterTheShutdownSweep(t *testing.T) {
	// Given connections whose sweep at shutdown has run
	conns := newConns{conns: map[net.Conn]struct{}{}}
	conns.closeAll()
	server, client := net.Pipe()
	t.Cleanup(func() { _ = client.Close() })

	// When the server reports a new connection after the sweep
	conns.track(server, http.StateNew)

	// Then that connection is closed
	// The deadline only turns a connection left open into a failure instead of a hang.
	if err := server.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil && !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	if _, err := server.Read(make([]byte, 1)); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("read on the connection = %v, want io.ErrClosedPipe", err)
	}
}
