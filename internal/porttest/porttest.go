//go:build unix

// Package porttest gives tests a loopback address at which nothing answers and which no other server can take, until
// the test starts listening there itself.
package porttest

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"sync"
	"syscall"
	"testing"
)

// Reservation is a TCP socket bound to a port on 127.0.0.1 but not listening: dials to its address are refused, and
// no other socket can bind it.
type Reservation struct {
	addr string

	mu sync.Mutex
	fd int // -1 once Listen handed the socket on or the test ended
}

// Reserve binds a socket to a free port on 127.0.0.1 and closes it at the test's end, unless Listen handed it on.
func Reserve(t testing.TB) *Reservation {
	t.Helper()
	// A process forked between the two calls would keep the port after the test released it.
	syscall.ForkLock.RLock()
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err == nil {
		syscall.CloseOnExec(fd)
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatalf("reserve a port: socket: %v", err)
	}
	// No SO_REUSEADDR: on Linux two sockets that both set it may bind one port while neither listens.
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		_ = syscall.Close(fd)
		t.Fatalf("reserve a port: bind: %v", err)
	}
	sa, err := syscall.Getsockname(fd)
	if err != nil {
		_ = syscall.Close(fd)
		t.Fatalf("reserve a port: getsockname: %v", err)
	}
	in4, ok := sa.(*syscall.SockaddrInet4)
	if !ok {
		_ = syscall.Close(fd)
		t.Fatalf("reserve a port: socket name %T is not IPv4", sa)
	}
	r := &Reservation{addr: net.JoinHostPort("127.0.0.1", strconv.Itoa(in4.Port)), fd: fd}
	t.Cleanup(r.release)
	return r
}

// Addr is the reserved address, host and port.
func (r *Reservation) Addr() string {
	return r.addr
}

// Listen starts listening on the reserved socket itself, so the address is never free between the reservation and the
// server. The returned listener owns the socket from then on; Listen can be called once.
func (r *Reservation) Listen() (net.Listener, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fd < 0 {
		return nil, fmt.Errorf("listen at %s: %w", r.addr, errors.New("the reservation was already handed on or released"))
	}
	if err := syscall.Listen(r.fd, syscall.SOMAXCONN); err != nil {
		return nil, fmt.Errorf("listen at %s: %w", r.addr, err)
	}
	f := os.NewFile(uintptr(r.fd), "reserved "+r.addr)
	r.fd = -1
	// FileListener listens on a copy of the socket; closing f leaves the listener the only owner.
	defer func() { _ = f.Close() }()
	l, err := net.FileListener(f)
	if err != nil {
		return nil, fmt.Errorf("listen at %s: %w", r.addr, err)
	}
	return l, nil
}

func (r *Reservation) release() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fd >= 0 {
		_ = syscall.Close(r.fd)
		r.fd = -1
	}
}
