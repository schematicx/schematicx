package jira_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/jira"
)

func TestMarkdown_WritesEachNodeKindAsMarkdown(t *testing.T) {
	tests := []struct {
		name string
		doc  string
		want string
	}{
		{name: "no document", doc: `null`, want: ""},
		{name: "a plain string", doc: `"Just text"`, want: "Just text"},
		{
			name: "paragraphs",
			doc: `{"type":"doc","version":1,"content":[
				{"type":"paragraph","content":[{"type":"text","text":"one"}]},
				{"type":"paragraph","content":[]},
				{"type":"paragraph","content":[{"type":"text","text":"two"}]}]}`,
			want: "one\n\ntwo",
		},
		{
			name: "headings of levels 1 and 6",
			doc: `{"type":"doc","version":1,"content":[
				{"type":"heading","attrs":{"level":1},"content":[{"type":"text","text":"Why"}]},
				{"type":"heading","attrs":{"level":6},"content":[{"type":"text","text":"Small"}]}]}`,
			want: "# Why\n\n###### Small",
		},
		{
			name: "a nested list",
			doc: `{"type":"doc","version":1,"content":[{"type":"bulletList","content":[
				{"type":"listItem","content":[
					{"type":"paragraph","content":[{"type":"text","text":"first"}]},
					{"type":"orderedList","attrs":{"order":3},"content":[
						{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"a"}]}]},
						{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"b"}]}]}]}]},
				{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"second"}]}]}]}]}`,
			want: "- first\n  3. a\n  4. b\n- second",
		},
		{
			name: "a link",
			doc: `{"type":"doc","version":1,"content":[{"type":"paragraph","content":[
				{"type":"text","text":"see "},
				{"type":"text","text":"the docs","marks":[{"type":"link","attrs":{"href":"https://example.com/docs"}}]}]}]}`,
			want: "see [the docs](https://example.com/docs)",
		},
		{
			name: "a link whose text has brackets and whose address a parenthesis and a space",
			doc: `{"type":"doc","version":1,"content":[{"type":"paragraph","content":[
				{"type":"text","text":"[old] a\\b","marks":[{"type":"link","attrs":{"href":"https://example.com/a)b c"}}]}]}]}`,
			want: `[\[old\] a\\b](https://example.com/a%29b%20c)`,
		},
		{
			name: "inline code",
			doc: `{"type":"doc","version":1,"content":[{"type":"paragraph","content":[
				{"type":"text","text":"run "},{"type":"text","text":"go test","marks":[{"type":"code"}]},
				{"type":"text","text":" and "},{"type":"text","text":"a ` + "`" + `b","marks":[{"type":"code"}]}]}]}`,
			want: "run `go test` and ``a `b``",
		},
		{
			name: "strong and em",
			doc: `{"type":"doc","version":1,"content":[{"type":"paragraph","content":[
				{"type":"text","text":"Add "},{"type":"text","text":"bold ","marks":[{"type":"strong"}]},
				{"type":"text","text":"and "},{"type":"text","text":"slanted","marks":[{"type":"em"}]}]}]}`,
			want: "Add **bold** and *slanted*",
		},
		{
			name: "a line break",
			doc: `{"type":"doc","version":1,"content":[{"type":"paragraph","content":[
				{"type":"text","text":"one"},{"type":"hardBreak"},{"type":"text","text":"two"}]}]}`,
			want: "one\\\ntwo",
		},
		{
			name: "a code block with its language",
			doc: `{"type":"doc","version":1,"content":[{"type":"codeBlock","attrs":{"language":"go"},"content":[
				{"type":"text","text":"func main() {\n}"}]}]}`,
			want: "```go\nfunc main() {\n}\n```",
		},
		{
			name: "a quote",
			doc: `{"type":"doc","version":1,"content":[{"type":"blockquote","content":[
				{"type":"paragraph","content":[{"type":"text","text":"to be"}]},
				{"type":"paragraph","content":[{"type":"text","text":"or not"}]}]}]}`,
			want: "> to be\n>\n> or not",
		},
		{
			name: "a rule",
			doc: `{"type":"doc","version":1,"content":[
				{"type":"paragraph","content":[{"type":"text","text":"above"}]},{"type":"rule"},
				{"type":"paragraph","content":[{"type":"text","text":"below"}]}]}`,
			want: "above\n\n---\n\nbelow",
		},
		{
			name: "a table with a header row",
			doc: `{"type":"doc","version":1,"content":[{"type":"table","content":[
				{"type":"tableRow","content":[
					{"type":"tableHeader","content":[{"type":"paragraph","content":[{"type":"text","text":"Name"}]}]},
					{"type":"tableHeader","content":[{"type":"paragraph","content":[{"type":"text","text":"Value"}]}]}]},
				{"type":"tableRow","content":[
					{"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"a|b"}]}]},
					{"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"1"}]}]}]}]}]}`,
			want: "| Name | Value |\n| --- | --- |\n| a\\|b | 1 |",
		},
		{
			name: "a table without a header row",
			doc: `{"type":"doc","version":1,"content":[{"type":"table","content":[
				{"type":"tableRow","content":[
					{"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"a"}]}]},
					{"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"b"}]}]}]}]}]}`,
			want: "|  |  |\n| --- | --- |\n| a | b |",
		},
		{
			name: "a mention and an inline card",
			doc: `{"type":"doc","version":1,"content":[{"type":"paragraph","content":[
				{"type":"text","text":"ask "},{"type":"mention","attrs":{"id":"acc-1","text":"@Ann"}},
				{"type":"text","text":" about "},{"type":"inlineCard","attrs":{"url":"https://example.com/x"}}]}]}`,
			want: "ask @Ann about https://example.com/x",
		},
		{
			name: "a date as its day",
			doc: `{"type":"doc","version":1,"content":[{"type":"paragraph","content":[
				{"type":"text","text":"by "},{"type":"date","attrs":{"timestamp":"1798675200000"}}]}]}`,
			want: "by 2026-12-31",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a description tt.doc

			// When converting it to Markdown
			got := jira.Markdown(json.RawMessage(tt.doc))

			// Then it is tt.want
			if got != tt.want {
				t.Errorf("Markdown =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func TestMarkdown_KeepsTheTextOfAnUnknownNodeAndNamesItOnce(t *testing.T) {
	// Given a document with two panels, a node type the converter does not know, holding text
	doc := `{"type":"doc","version":1,"content":[
		{"type":"panel","attrs":{"panelType":"info"},"content":[{"type":"paragraph","content":[{"type":"text","text":"Heads up"}]}]},
		{"type":"panel","content":[{"type":"paragraph","content":[{"type":"text","text":"Again"}]}]},
		{"type":"paragraph","content":[{"type":"text","text":"x "},{"type":"sparkle","content":[{"type":"text","text":"shiny"}]}]}]}`

	// When converting it to Markdown
	got := jira.Markdown(json.RawMessage(doc))

	// Then the panels' and the inline node's text is kept, each unknown type named once
	want := "<!-- Jira node panel, kept as its text -->\nHeads up\n\nAgain\n\n" +
		"x <!-- Jira node sparkle, kept as its text -->shiny"
	if got != want {
		t.Errorf("Markdown =\n%s\nwant\n%s", got, want)
	}
}

func TestMarkdown_KeepsTheTextInAnUnknownNodesAttributes(t *testing.T) {
	// Given an expand with a title and a card holding only an address, types the converter does not know
	doc := `{"type":"doc","version":1,"content":[
		{"type":"expand","attrs":{"title":"Steps"},"content":[{"type":"paragraph","content":[{"type":"text","text":"Do it"}]}]},
		{"type":"blockCard","attrs":{"url":"https://example.com/spec"}}]}`

	// When converting it to Markdown
	got := jira.Markdown(json.RawMessage(doc))

	// Then the title, the text and the address are kept
	want := "<!-- Jira node expand, kept as its text -->\nSteps\n\nDo it\n\n" +
		"<!-- Jira node blockCard, kept as its text -->\nhttps://example.com/spec"
	if got != want {
		t.Errorf("Markdown =\n%s\nwant\n%s", got, want)
	}
}

func TestMarkdown_NamesEachNodeThatHasNoText(t *testing.T) {
	const image = `{"type":"mediaSingle","content":[{"type":"media","attrs":{"type":"file","id":"1"}}]}`
	tests := []struct {
		name string
		doc  string
		want string
	}{
		{
			name: "two images",
			doc:  `{"type":"doc","version":1,"content":[` + image + `,` + image + `]}`,
			want: "<!-- Jira node mediaSingle, kept as its text -->\n<!-- Jira node media, which has no text -->\n\n" +
				"<!-- Jira node media, which has no text -->",
		},
		{
			name: "a mention with only an id and a card with only data",
			doc: `{"type":"doc","version":1,"content":[{"type":"paragraph","content":[
				{"type":"text","text":"ask "},{"type":"mention","attrs":{"id":"acc-1"}},
				{"type":"text","text":" about "},{"type":"inlineCard","attrs":{"data":{"@type":"Document"}}}]}]}`,
			want: "ask <!-- Jira node mention, which has no text --> about <!-- Jira node inlineCard, which has no text -->",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a description holding tt.name

			// When converting it to Markdown
			got := jira.Markdown(json.RawMessage(tt.doc))

			// Then a comment stands for each node without text
			if got != tt.want {
				t.Errorf("Markdown =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func TestMarkdown_KeepsADocumentItCannotReadAsItCame(t *testing.T) {
	// Given a document whose content is not a list
	doc := `{"type":"doc","content":"odd text"}`

	// When converting it to Markdown
	got := jira.Markdown(json.RawMessage(doc))

	// Then the document is there as it came
	if !strings.Contains(got, doc) {
		t.Errorf("Markdown = %q, want it to hold %s", got, doc)
	}
}

func TestMarkdown_KeepsANodeThatIsNoDocumentAsItCame(t *testing.T) {
	// Given a description that is a text node alone
	node := `{"type":"text","text":"Please add it."}`

	// When converting it to Markdown
	got := jira.Markdown(json.RawMessage(node))

	// Then the node is there as it came
	if !strings.Contains(got, node) {
		t.Errorf("Markdown = %q, want it to hold %s", got, node)
	}
}
