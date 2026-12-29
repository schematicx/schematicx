package engine_test

import "net/url"

// rawDSN opens path beside the engine's own pools; the busy timeout makes a write wait for the engine's background
// writes, such as a clean-up Recover sends, instead of failing with SQLITE_BUSY.
func rawDSN(path string) string {
	return (&url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: "_pragma=busy_timeout(5000)"}).String()
}
