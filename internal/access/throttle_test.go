package access_test

import (
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/access"
)

func failTimes(throttle *access.Throttle, c *clock, addr string, n int, gap time.Duration) {
	for range n {
		throttle.RecordFailure(addr)
		c.t = c.t.Add(gap)
	}
}

func TestThrottle_LeavesAnAddressOpenAfterFourFailures(t *testing.T) {
	// Given four failures from one address
	c := &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	throttle := access.NewThrottle(c.now)
	failTimes(throttle, c, "10.0.0.1", 4, time.Second)

	// When checking the address
	_, locked := throttle.Locked("10.0.0.1")

	// Then it is not locked
	if locked {
		t.Error("Locked = true, want false")
	}
}

func TestThrottle_LocksUntilTheOldestOfFiveFailuresIsFifteenMinutesOld(t *testing.T) {
	// Given five failures from one address, one minute apart, the last one 30 seconds ago
	c := &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	throttle := access.NewThrottle(c.now)
	failTimes(throttle, c, "10.0.0.1", 4, time.Minute)
	throttle.RecordFailure("10.0.0.1")
	c.t = c.t.Add(30 * time.Second)

	// When checking the address
	minutes, locked := throttle.Locked("10.0.0.1")

	// Then it is locked for the 10.5 minutes left on the oldest failure, rounded up to 11
	if !locked || minutes != 11 {
		t.Errorf("Locked = (%d, %v), want (11, true)", minutes, locked)
	}
}

func TestThrottle_ReportsAtLeastOneMinuteWhenSecondsRemain(t *testing.T) {
	// Given five failures from one address, the oldest 14 minutes 59 seconds ago
	c := &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	throttle := access.NewThrottle(c.now)
	failTimes(throttle, c, "10.0.0.1", 5, 0)
	c.t = c.t.Add(15*time.Minute - time.Second)

	// When checking the address
	minutes, locked := throttle.Locked("10.0.0.1")

	// Then it is locked for 1 minute
	if !locked || minutes != 1 {
		t.Errorf("Locked = (%d, %v), want (1, true)", minutes, locked)
	}
}

func TestThrottle_OpensWhenTheOldestFailureAgesOut(t *testing.T) {
	// Given five failures from one address, the oldest exactly 15 minutes ago
	c := &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	throttle := access.NewThrottle(c.now)
	failTimes(throttle, c, "10.0.0.1", 1, time.Minute)
	failTimes(throttle, c, "10.0.0.1", 4, 0)
	c.t = c.t.Add(14 * time.Minute)

	// When checking the address
	_, locked := throttle.Locked("10.0.0.1")

	// Then it is no longer locked
	if locked {
		t.Error("Locked = true, want false")
	}
}

func TestThrottle_KeepsAddressesApart(t *testing.T) {
	// Given five failures from one address
	c := &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	throttle := access.NewThrottle(c.now)
	failTimes(throttle, c, "10.0.0.1", 5, time.Second)

	// When checking another address
	_, locked := throttle.Locked("10.0.0.2")

	// Then it is not locked
	if locked {
		t.Error("Locked = true, want false")
	}
}

func TestThrottle_ForgetsAddressesWhoseFailuresAgedOut(t *testing.T) {
	// Given one failure from each of three addresses, 15 minutes ago
	c := &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	throttle := access.NewThrottle(c.now)
	for _, addr := range []string{"10.0.0.1", "10.0.0.2", "10.0.0.3"} {
		throttle.RecordFailure(addr)
	}
	c.t = c.t.Add(15 * time.Minute)

	// When a new failure is recorded from a fourth address
	throttle.RecordFailure("10.0.0.4")

	// Then only that address is still tracked
	if got := throttle.Tracked(); got != 1 {
		t.Errorf("Tracked = %d, want 1", got)
	}
}
