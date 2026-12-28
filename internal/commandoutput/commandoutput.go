// Package commandoutput turns what a failed command printed into a short message.
package commandoutput

import (
	"errors"
	"os/exec"
	"strings"
)

// FirstLine is the first non-blank line of a command's output, or err's own text when the output has none.
func FirstLine(output string, err error) string {
	line, _, _ := strings.Cut(strings.TrimSpace(output), "\n")
	if line = strings.TrimSpace(line); line != "" {
		return line
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.String()
	}
	return err.Error()
}
