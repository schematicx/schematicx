package oversight_test

import (
	"os"
	"regexp"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/oversight"
)

// A tool's own section in docs/factory-mcp.md, as "#### `name`".
var docTool = regexp.MustCompile("(?m)^#### `([a-z_]+)`$")

func TestFactoryMCPDoc_NamesEveryCatalogueTool(t *testing.T) {
	// Given the factory MCP doc
	src, err := os.ReadFile("../../docs/factory-mcp.md")
	if err != nil {
		t.Fatalf("read factory-mcp.md: %v", err)
	}

	// When its tool sections are read next to the catalogue
	var doc []string
	for _, m := range docTool.FindAllStringSubmatch(string(src), -1) {
		doc = append(doc, m[1])
	}
	var catalogue []string
	for _, tool := range oversight.Tools() {
		catalogue = append(catalogue, tool.Name)
	}

	// Then the doc has a section for every catalogue tool, in order, and for no other
	if diff := cmp.Diff(catalogue, doc); diff != "" {
		t.Errorf("factory-mcp.md tool sections differ from oversight.Tools() (-catalogue +doc):\n%s", diff)
	}
}
