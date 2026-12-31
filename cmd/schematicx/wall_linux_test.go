package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"syscall"
	"unsafe"
)

// Landlock's system calls and constants, from linux/landlock.h; the numbers are the same on every architecture.
const (
	sysLandlockCreateRuleset = 444
	sysLandlockAddRule       = 445
	sysLandlockRestrictSelf  = 446
	landlockVersionFlag      = 1
	landlockNetABI           = 4
	landlockConnectTCP       = 1 << 1
	landlockRuleNetPort      = 2
	prSetNoNewPrivs          = 38
)

type landlockRuleset struct{ fs, net uint64 }

type landlockNetPort struct{ allowed, port uint64 }

func wallSupported() error {
	abi, _, errno := syscall.Syscall(sysLandlockCreateRuleset, 0, 0, landlockVersionFlag)
	if errno != 0 {
		return fmt.Errorf("the kernel has no Landlock: %w", errno)
	}
	if abi < landlockNetABI {
		return errors.New("the kernel's Landlock does not cover TCP")
	}
	return nil
}

// raiseWall runs the program again from its start under a Landlock domain that refuses a TCP connection to port, which
// every process it starts inherits. Landlock only lists what is allowed, so each other port is allowed by name.
func raiseWall(port string) error {
	forbidden, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return err
	}
	// A domain covers the thread that enters it; the exec from that thread leaves it as the program's only one.
	runtime.LockOSThread()
	if _, _, errno := syscall.RawSyscall6(syscall.SYS_PRCTL, prSetNoNewPrivs, 1, 0, 0, 0, 0); errno != 0 {
		return fmt.Errorf("give up new privileges: %w", errno)
	}
	rules := landlockRuleset{net: landlockConnectTCP}
	//nolint:gosec // the kernel reads the struct only during the call
	fd, _, errno := syscall.Syscall(sysLandlockCreateRuleset, uintptr(unsafe.Pointer(&rules)), unsafe.Sizeof(rules), 0)
	if errno != 0 {
		return fmt.Errorf("make a Landlock ruleset: %w", errno)
	}
	for p := range uint64(1 << 16) {
		if p == forbidden {
			continue
		}
		rule := landlockNetPort{allowed: landlockConnectTCP, port: p}
		//nolint:gosec // the kernel reads the struct only during the call
		if _, _, errno := syscall.Syscall6(sysLandlockAddRule, fd, landlockRuleNetPort, uintptr(unsafe.Pointer(&rule)),
			0, 0, 0); errno != 0 {
			return fmt.Errorf("allow port %d: %w", p, errno)
		}
	}
	if _, _, errno := syscall.Syscall(sysLandlockRestrictSelf, fd, 0, 0); errno != 0 {
		return fmt.Errorf("enter the Landlock domain: %w", errno)
	}
	if err := syscall.Close(int(fd)); err != nil {
		return err
	}
	if err := os.Unsetenv(wallEnv); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	return syscall.Exec(self, os.Args, os.Environ()) //nolint:gosec // the test binary itself, as it was started
}
