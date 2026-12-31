package jira_test

import (
	"encoding/json"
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
