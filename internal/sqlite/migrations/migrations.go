// Package migrations holds the numbered SQL migrations of the database, embedded in the binary.
package migrations

import "embed"

// Files holds every migration, named by its number (0001_init.sql, …), at the root of the file system.
//
//go:embed *.sql
var Files embed.FS
