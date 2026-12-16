package httpapi_test

import (
	"os"
	"testing"

	"github.com/schematicx/schematicx/internal/run/fakeclaude"
)

func TestMain(m *testing.M) {
	fakeclaude.Main()
	os.Exit(m.Run())
}
