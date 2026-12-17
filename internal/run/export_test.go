package run

import (
	"slices"
	"testing"
)

// RunMergePRStations lets a station that lists merge_pr run for the rest of t, while merge_pr is still deferred.
func RunMergePRStations(t *testing.T) {
	t.Helper()
	kept := deferredTools
	deferredTools = slices.DeleteFunc(slices.Clone(kept), func(name string) bool { return name == mergePRName })
	t.Cleanup(func() { deferredTools = kept })
}
