package agentcli

import (
	"fmt"
	"os/exec"
)

// The providers whose programs agentcli starts, named as a station's runs_on names them.
const (
	ProviderClaude = "claude"
	ProviderCodex  = "codex"
)

// Program is the path of provider's program, or why it cannot be found. claudeCommand and codexCommand are the
// configured programs, "" to find claude or codex on PATH.
func Program(provider, claudeCommand, codexCommand string) (path, reason string) {
	if provider != ProviderCodex {
		path, err := ClaudeProgram(claudeCommand)
		if err != nil && claudeCommand == "" {
			return "", "claude is not on PATH."
		}
		if err != nil {
			return "", startFailure(provider, err)
		}
		return path, ""
	}
	command := codexCommand
	if command == "" {
		command = "codex"
	}
	path, err := exec.LookPath(command)
	if err != nil {
		return "", startFailure(provider, err)
	}
	return path, ""
}

// ClaudeProgram is the path of command, or of claude on PATH when it is "".
func ClaudeProgram(command string) (string, error) {
	if command == "" {
		command = "claude"
	}
	return exec.LookPath(command)
}

// startFailure is the failure reason of a provider's program that did not start with err.
func startFailure(provider string, err error) string {
	if provider == ProviderCodex {
		return fmt.Sprintf("cannot start codex: %v", err)
	}
	return fmt.Sprintf("Could not start claude: %v", err)
}
