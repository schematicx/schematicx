//go:build !linux

package run

import "log/slog"

func killProcessesIn(string, *slog.Logger) {}

func killProcessesAt(string, *slog.Logger) {}
