//go:build !unix

package process

import "os/exec"

// KillGroupOnCancel does nothing where there are no process groups.
func KillGroupOnCancel(*exec.Cmd) {}

// KillGroup does nothing where there are no process groups.
func KillGroup(*exec.Cmd) error { return nil }
