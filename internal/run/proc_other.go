//go:build !unix

package run

import "os/exec"

func killGroupOnCancel(*exec.Cmd) {}

func killGroup(*exec.Cmd) error { return nil }
