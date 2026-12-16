package access

import (
	"sync"
	"time"
)

const (
	throttleWindow   = 15 * time.Minute
	throttleFailures = 5
)

// Throttle counts wrong sign-in tokens per address in memory and locks an address after 5 of them within 15 minutes,
// until the oldest of those is 15 minutes old. It recreates the old engine's LoginThrottle.
type Throttle struct {
	mu       sync.Mutex
	failures map[string][]time.Time
	now      func() time.Time
}

// NewThrottle returns an empty throttle that reads the time from now.
func NewThrottle(now func() time.Time) *Throttle {
	return &Throttle{failures: map[string][]time.Time{}, now: now}
}

// Locked reports whether addr is locked and, if so, the minutes left until it opens, rounded up and at least 1.
func (t *Throttle) Locked(addr string) (retryAfterMinutes int, locked bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	recent := t.prune(addr, now)
	if len(recent) < throttleFailures {
		return 0, false
	}
	remaining := recent[len(recent)-throttleFailures].Add(throttleWindow).Sub(now)
	minutes := int((remaining + time.Minute - 1) / time.Minute)
	return max(minutes, 1), true
}

// RecordFailure records a wrong token from addr now, and forgets every address whose failures have all aged out.
func (t *Throttle) RecordFailure(addr string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	for a := range t.failures {
		t.prune(a, now)
	}
	t.failures[addr] = append(t.failures[addr], now)
}

// Tracked returns how many addresses have failures on record.
func (t *Throttle) Tracked() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.failures)
}

func (t *Throttle) prune(addr string, now time.Time) []time.Time {
	times := t.failures[addr]
	i := 0
	for i < len(times) && now.Sub(times[i]) >= throttleWindow {
		i++
	}
	if i == len(times) {
		delete(t.failures, addr)
		return nil
	}
	t.failures[addr] = times[i:]
	return times[i:]
}
