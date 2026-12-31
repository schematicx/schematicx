//go:build unix

package porttest_test

import (
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/porttest"
)

func TestReserve_RefusesDialsWhileReserved(t *testing.T) {
	// Given a reserved address
	r := porttest.Reserve(t)

	// When dialing it
	var d net.Dialer
	conn, err := d.DialContext(t.Context(), "tcp", r.Addr())

	// Then the dial is refused
	if err == nil {
		_ = conn.Close()
		t.Fatalf("a dial to %s was accepted while it was only reserved", r.Addr())
	}
}

func TestReserve_KeepsOtherListenersOffTheAddress(t *testing.T) {
	// Given a reserved address
	r := porttest.Reserve(t)

	// When another listener tries to listen there
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "tcp", r.Addr())

	// Then it fails
	if err == nil {
		_ = l.Close()
		t.Fatalf("another listener took %s while it was reserved", r.Addr())
	}
}

func TestListen_ServesAtTheReservedAddress(t *testing.T) {
	// Given a reserved address
	r := porttest.Reserve(t)

	// When listening on the reservation and serving there
	l, err := r.Listen()
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "here") })}
	go func() { _ = server.Serve(l) }()
	t.Cleanup(func() { _ = server.Close() })

	// Then the address answers
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+r.Addr()+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get %s: %v", r.Addr(), err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "here" {
		t.Errorf("body = %q, want %q", body, "here")
	}
}
