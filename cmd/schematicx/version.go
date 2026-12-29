package main

import (
	"fmt"
	"io"
	"runtime/debug"
)

// The release build stamps version and commit with
// -ldflags "-X main.version=<tag> -X main.commit=<sha>"; a build from source leaves them empty.
var version, commit string

var readBuildInfo = debug.ReadBuildInfo

func printVersion(stdout io.Writer) int {
	if version != "" {
		if commit == "" {
			fmt.Fprintf(stdout, "schematicx %s\n", version)
		} else {
			fmt.Fprintf(stdout, "schematicx %s (commit %s)\n", version, commit)
		}
		return 0
	}
	var revision string
	var modified bool
	if info, ok := readBuildInfo(); ok {
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				revision = s.Value
			case "vcs.modified":
				modified = s.Value == "true"
			}
		}
	}
	switch {
	case revision == "":
		fmt.Fprintln(stdout, "schematicx built from source")
	case modified:
		fmt.Fprintf(stdout, "schematicx built from source (commit %s, modified)\n", revision)
	default:
		fmt.Fprintf(stdout, "schematicx built from source (commit %s)\n", revision)
	}
	return 0
}
