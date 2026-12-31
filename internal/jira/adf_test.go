package jira_test

import (
	"encoding/json"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/jira"
)

// decoded is doc as plain JSON values, so that documents compare regardless of key order and spacing.
func decoded(t *testing.T, doc []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(doc, &v); err != nil {
		t.Fatalf("document %s: %v", doc, err)
	}
	return v
}

func TestADF_WritesEachMarkdownKindAsJirasNodes(t *testing.T) {
	tests := []struct {
		name     string
		markdown string
		content  string
	}{
		{
			name:     "a link",
			markdown: "Pull request: [acme/widgets#5](https://github.com/acme/widgets/pull/5)",
			content: `[{"type":"paragraph","content":[
				{"type":"text","text":"Pull request: "},
				{"type":"text","text":"acme/widgets#5","marks":[{"type":"link","attrs":{"href":"https://github.com/acme/widgets/pull/5"}}]}]}]`,
		},
		{
			name:     "a bullet list and a numbered list starting at 3",
			markdown: "- one\n- two\n\n3. three\n4. four",
			content: `[
				{"type":"bulletList","content":[
					{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"one"}]}]},
					{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"two"}]}]}]},
				{"type":"orderedList","attrs":{"order":3},"content":[
					{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"three"}]}]},
					{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"four"}]}]}]}]`,
		},
		{
			name:     "a nested list",
			markdown: "- first\n  1. a\n- second",
			content: `[{"type":"bulletList","content":[
				{"type":"listItem","content":[
					{"type":"paragraph","content":[{"type":"text","text":"first"}]},
					{"type":"orderedList","content":[
						{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"a"}]}]}]}]},
				{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"second"}]}]}]}]`,
		},
		{
			name:     "a heading, a rule and a quote in list items, which may hold none",
			markdown: "- # Why\n- ***\n- > quoted",
			content: `[{"type":"bulletList","content":[
				{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"Why"}]}]},
				{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"---"}]}]},
				{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"quoted"}]}]}]}]`,
		},
		{
			name:     "a list item starting with a list, which must start with a paragraph",
			markdown: "- - a",
			content: `[{"type":"bulletList","content":[{"type":"listItem","content":[
				{"type":"paragraph"},
				{"type":"bulletList","content":[
					{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"a"}]}]}]}]}]}]`,
		},
		{
			name:     "a heading in a quote",
			markdown: "> # Why",
			content:  `[{"type":"blockquote","content":[{"type":"paragraph","content":[{"type":"text","text":"Why"}]}]}]`,
		},
		{
			name:     "a code span",
			markdown: "run `go test ./...` now",
			content: `[{"type":"paragraph","content":[
				{"type":"text","text":"run "},
				{"type":"text","text":"go test ./...","marks":[{"type":"code"}]},
				{"type":"text","text":" now"}]}]`,
		},
		{
			name:     "emphasis and strong",
			markdown: "a *soft* and **loud** word",
			content: `[{"type":"paragraph","content":[
				{"type":"text","text":"a "},
				{"type":"text","text":"soft","marks":[{"type":"em"}]},
				{"type":"text","text":" and "},
				{"type":"text","text":"loud","marks":[{"type":"strong"}]},
				{"type":"text","text":" word"}]}]`,
		},
		{
			name:     "headings and paragraphs",
			markdown: "# Why\n\nBecause.\n\n###### Small",
			content: `[
				{"type":"heading","attrs":{"level":1},"content":[{"type":"text","text":"Why"}]},
				{"type":"paragraph","content":[{"type":"text","text":"Because."}]},
				{"type":"heading","attrs":{"level":6},"content":[{"type":"text","text":"Small"}]}]`,
		},
		{
			name:     "a code block with its language",
			markdown: "```go\nfunc main() {}\n  // *not* emphasis\n```",
			content: `[{"type":"codeBlock","attrs":{"language":"go"},"content":[
				{"type":"text","text":"func main() {}\n  // *not* emphasis"}]}]`,
		},
		{
			name:     "lines of a paragraph",
			markdown: "one\ntwo",
			content: `[{"type":"paragraph","content":[
				{"type":"text","text":"one"},{"type":"hardBreak"},{"type":"text","text":"two"}]}]`,
		},
		{
			name:     "plain text with characters special to Jira and loose Markdown marks",
			markdown: `{"a": [1]} <b>&amp; @ann :smile: a * b snake_case_name [not a link] 2 < 3 ~ | \`,
			content: `[{"type":"paragraph","content":[
				{"type":"text","text":"{\"a\": [1]} <b>&amp; @ann :smile: a * b snake_case_name [not a link] 2 < 3 ~ | \\"}]}]`,
		},
		{
			name:     "escaped Markdown marks",
			markdown: `\*not em\* and \[x\]`,
			content:  `[{"type":"paragraph","content":[{"type":"text","text":"*not em* and [x]"}]}]`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Given Markdown of one kind

			// When it is written as a Jira document
			got := jira.ADF(tc.markdown)

			// Then the document is version 1 holding the kind's nodes
			want := `{"type":"doc","version":1,"content":` + tc.content + `}`
			if diff := cmp.Diff(decoded(t, []byte(want)), decoded(t, got)); diff != "" {
				t.Errorf("ADF(%q) (-want +got):\n%s", tc.markdown, diff)
			}
		})
	}
}

func TestADF_ReadsBackAsTheSameMarkdown(t *testing.T) {
	for _, markdown := range []string{
		"Pull request: [acme/widgets#5](https://github.com/acme/widgets/pull/5)",
		"# Why\n\nIt **must** be *quick*, see `make check`.\n\n- one\n- two\n  1. a\n  2. b",
		"```sh\nmake check\n```",
		"> quoted words\n\n---\n\nafter",
		"plain {text} with <angles> & [brackets] and a * star",
	} {
		// Given Markdown the engine writes

		// When it is written as a Jira document and read back
		got := jira.Markdown(jira.ADF(markdown))

		// Then it reads as it was written
		if got != markdown {
			t.Errorf("Markdown(ADF(%q)) = %q", markdown, got)
		}
	}
}
