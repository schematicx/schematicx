package commandoutput

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"testing"
)

func TestFirstLine_GivesTheFirstLineOrTheErrorsText(t *testing.T) {
	t.Parallel()

	exitErr := &exec.ExitError{ProcessState: exitedWith(t, 3)}
	tests := []struct {
		name, output string
		err          error
		want         string
	}{
		{"the first non-blank line of the output", "\n  fatal: no remote  \nhint: add one\n", exitErr, "fatal: no remote"},
		{"an exit error's text when the output is blank", " \n\t", exitErr, "exit status 3"},
		{"another error's text when the output is blank", "", errors.New("context canceled"), "context canceled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given a command that printed tt.output and failed with tt.err

			// When taking the first line of what it printed
			got := FirstLine(tt.output, tt.err)

			// Then it is tt.want
			if got != tt.want {
				t.Errorf("FirstLine(%q, %v) = %q, want %q", tt.output, tt.err, got, tt.want)
			}
		})
	}
}

func exitedWith(t *testing.T, code int) *os.ProcessState {
	t.Helper()
	err := exec.CommandContext(t.Context(), "sh", "-c", "exit "+strconv.Itoa(code)).Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("sh exit %d: %v, want an exit error", code, err)
	}
	return exitErr.ProcessState
}
