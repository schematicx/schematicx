//go:build unix

package process

import (
	"errors"
	"os/exec"
	"syscall"
)

// KillGroupOnCancel starts cmd in its own process group and kills the whole group on cancel, so a script's children
// die with it.
func KillGroupOnCancel(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return KillGroup(cmd)
	}
}

// KillGroup kills every process still in the group of cmd, which KillGroupOnCancel made; an empty group is no error.
func KillGroup(cmd *exec.Cmd) error {
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}
