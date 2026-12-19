//go:build unix

package run

import (
	"errors"
	"os/exec"
	"syscall"
)

// killGroupOnCancel starts cmd in its own process group and kills the whole group on cancel, so a script's children
// die with it.
func killGroupOnCancel(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return killGroup(cmd)
	}
}

// killGroup kills every process still in the group of cmd, which killGroupOnCancel made; an empty group is no error.
func killGroup(cmd *exec.Cmd) error {
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}
