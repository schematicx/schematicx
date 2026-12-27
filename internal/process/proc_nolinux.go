//go:build !linux

package process

import "log/slog"

// KillProcessesIn does nothing without /proc to find the processes working in a folder.
func KillProcessesIn(string, *slog.Logger) {}

// KillProcessesAt does nothing without /proc to find the processes working in a folder.
func KillProcessesAt(string, *slog.Logger) {}
