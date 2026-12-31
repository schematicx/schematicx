package jira

import (
	"testing"
	"time"
)

func TestRetryAfter_IsTheDefaultForTextBehindTooManyDigits(t *testing.T) {
	// Given a Retry-After above 64 bits that ends in a letter
	const header = "99999999999999999999x"

	// When reading the wait it asks for
	wait := retryAfter(header, time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC))

	// Then it is the default of five seconds
	if wait != 5*time.Second {
		t.Errorf("retryAfter(%q) = %v, want 5s", header, wait)
	}
}
