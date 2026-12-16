// Package web carries the built client inside the binary, so start can serve it without files beside it.
package web

import "embed"

// FS holds the client as vite builds it, under dist/; `npm run build` in web/ must run before any Go build.
//
//go:embed dist
var FS embed.FS
