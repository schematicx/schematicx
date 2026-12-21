package oversight_test

import (
	"os"
	"regexp"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/oversight"
)

// The Allow page's tool list, as web/src/lib/allow.ts writes each entry of ALLOW_TOOLS.
var allowTool = regexp.MustCompile(`\{\s*name:\s*"([a-z_]+)",\s*group:\s*"(read|write|override)"`)

type pageTool struct {
	Name   string
	Writes bool
}

func TestAllowPage_OffersTheCatalogueToolsInItsOrder(t *testing.T) {
	// Given the client's Allow page source
	src, err := os.ReadFile("../../web/src/lib/allow.ts")
	if err != nil {
		t.Fatalf("read allow.ts: %v", err)
	}

	// When its tools are read next to the catalogue
	var page []pageTool
	for _, m := range allowTool.FindAllStringSubmatch(string(src), -1) {
		page = append(page, pageTool{Name: m[1], Writes: m[2] != "read"})
	}
	var catalogue []pageTool
	for _, tool := range oversight.Tools() {
		catalogue = append(catalogue, pageTool{Name: tool.Name, Writes: tool.Writes})
	}

	// Then the page names every catalogue tool, in order, and offers only the writing ones beyond Read
	if diff := cmp.Diff(catalogue, page); diff != "" {
		t.Errorf("allow.ts ALLOW_TOOLS differ from oversight.Tools() (-catalogue +page):\n%s", diff)
	}
}
