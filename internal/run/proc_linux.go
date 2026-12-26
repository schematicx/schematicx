//go:build linux

package run

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// killProcessesIn SIGKILLs every process other than this one whose working directory is dir or below it. Tools an
// agent runs may leave its process group, and would otherwise go on writing into dir after it is removed. A symbolic
// link at dir is not followed, so the processes of the folder it points to are left alone.
func killProcessesIn(dir string, log *slog.Logger) {
	parent, err := filepath.EvalSymlinks(filepath.Dir(dir))
	if err != nil {
		parent = filepath.Dir(dir)
	}
	killProcessesAt(filepath.Join(parent, filepath.Base(dir)), log)
}

// killProcessesAt SIGKILLs every process other than this one whose working directory is root or below it, comparing
// root as given: nothing in it is resolved.
func killProcessesAt(root string, log *slog.Logger) {
	prefix := strings.TrimSuffix(root, string(filepath.Separator)) + string(filepath.Separator)
	entries, err := os.ReadDir("/proc")
	if err != nil {
		log.Error("list processes", "err", err)
		return
	}
	self := os.Getpid()
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		cwd, err := os.Readlink(filepath.Join("/proc", e.Name(), "cwd"))
		if err != nil {
			continue
		}
		if cwd != root && !strings.HasPrefix(cwd, prefix) {
			continue
		}
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
			if !errors.Is(err, syscall.ESRCH) {
				log.Error("kill process in worktree", "pid", pid, "dir", root, "err", err)
			}
			continue
		}
		log.Info("killed process in worktree", "pid", pid, "dir", root)
	}
}
