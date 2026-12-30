package main

import (
	"crypto/rand"
	"fmt"
	"os"
)

// runnerKeyEnv holds the key runners in other programs call `schematicx engine start`'s runner API with.
const runnerKeyEnv = "SCHEMATICX_RUNNER_KEY"

// runnerKey is the key the runner API answers: for the engine alone the one in runnerKeyEnv, which must be set, else a
// random one only the program's own runner is given.
func (o startOptions) runnerKey() (string, error) {
	if !o.engineOnly {
		return rand.Text(), nil
	}
	key := os.Getenv(runnerKeyEnv)
	if key == "" {
		return "", fmt.Errorf("engine start needs the runners' key in %s, which is empty or unset", runnerKeyEnv)
	}
	return key, nil
}
