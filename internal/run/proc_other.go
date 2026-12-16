//go:build !unix

package run

import "os/exec"

func killGroupOnCancel(*exec.Cmd) {}
