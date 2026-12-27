//go:build linux

package process

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// KillProcessesIn SIGKILLs every process other than this one whose working directory is dir or below it. Tools an
// agent runs may leave its process group, and would otherwise go on writing into dir after it is removed. A symbolic
// link at dir is not followed, so the processes of the folder it points to are left alone.
func KillProcessesIn(dir string, log *slog.Logger) {
	parent, err := filepath.EvalSymlinks(filepath.Dir(dir))
	if err != nil {
		parent = filepath.Dir(dir)
	}
	KillProcessesAt(filepath.Join(parent, filepath.Base(dir)), log)
}

// exitWait bounds how long KillProcessesAt waits for the processes it killed to exit.
const exitWait = 5 * time.Second

// KillProcessesAt SIGKILLs every process other than this one whose working directory is root or below it, comparing
// root as given: nothing in it is resolved. It returns once they have all exited, or after exitWait, logging those left.
func KillProcessesAt(root string, log *slog.Logger) {
	prefix := strings.TrimSuffix(root, string(filepath.Separator)) + string(filepath.Separator)
	entries, err := os.ReadDir("/proc")
	if err != nil {
		log.Error("list processes", "err", err)
		return
	}
	self := os.Getpid()
	var killed []process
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
		p, ok := readProcess(pid)
		if !ok {
			continue
		}
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
			if !errors.Is(err, syscall.ESRCH) {
				log.Error("kill process in worktree", "pid", pid, "dir", root, "err", err)
			}
			continue
		}
		log.Info("killed process in worktree", "pid", pid, "dir", root)
		killed = append(killed, p)
	}
	deadline := time.Now().Add(exitWait)
	for len(killed) > 0 && time.Now().Before(deadline) {
		killed = slices.DeleteFunc(killed, process.exited)
		if len(killed) > 0 {
			time.Sleep(10 * time.Millisecond)
		}
	}
	for _, p := range slices.DeleteFunc(killed, process.exited) {
		log.Error("killed process still runs", "pid", p.pid, "dir", root, "waited", exitWait)
	}
}

// process is a process as /proc shows it; its start time tells it apart from a later process given the same pid.
type process struct {
	pid   int
	start string
}

// readProcess reads pid's start time from /proc/<pid>/stat, false when pid is gone.
func readProcess(pid int) (process, bool) {
	state, start, ok := procStat(pid)
	if !ok || state == "Z" || state == "X" {
		return process{}, false
	}
	return process{pid: pid, start: start}, true
}

// exited reports whether p is gone, a zombie, or its pid now names another process.
func (p process) exited() bool {
	state, start, ok := procStat(p.pid)
	return !ok || start != p.start || state == "Z" || state == "X"
}

// procStat returns the state letter and start time of pid from /proc/<pid>/stat. The command name in it is in
// parentheses and may hold spaces or parentheses itself, so the fields are counted from the last ')'.
func procStat(pid int) (state, start string, ok bool) {
	stat, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return "", "", false
	}
	fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
	// fields[0] is field 3 of proc(5), the state; field 22 is the start time.
	if len(fields) < 20 {
		return "", "", false
	}
	return fields[0], fields[19], true
}
