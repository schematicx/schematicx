// Package examples carries the example factory definitions inside the binary, so init can copy one into a home.
package examples

import "embed"

// FS holds every example definition, each under a top-level folder named after the example.
//
//go:embed minimal full
var FS embed.FS
