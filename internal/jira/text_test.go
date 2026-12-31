package jira_test

import (
	"encoding/json"
	"testing"

	"github.com/schematicx/schematicx/internal/jira"
)

func TestText_KeepsParagraphsAndThePlainTextOfEveryOtherNode(t *testing.T) {
	tests := []struct {
		name string
		doc  string
		want string
	}{
		{name: "no document", doc: `null`, want: ""},
		{
			name: "paragraphs with marks and a line break",
			doc: `{"type":"doc","version":1,"content":[
				{"type":"paragraph","content":[{"type":"text","text":"Add "},{"type":"text","text":"bold","marks":[{"type":"strong"}]}]},
				{"type":"paragraph","content":[{"type":"text","text":"one"},{"type":"hardBreak"},{"type":"text","text":"two"}]}]}`,
			want: "Add bold\n\none\ntwo",
		},
		{
			name: "heading, list, mention and code",
			doc: `{"type":"doc","version":1,"content":[
				{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"Why"}]},
				{"type":"bulletList","content":[
					{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"first"}]}]},
					{"type":"listItem","content":[{"type":"paragraph","content":[
						{"type":"text","text":"ask "},{"type":"mention","attrs":{"id":"acc-1","text":"@Ann"}}]}]}]},
				{"type":"codeBlock","content":[{"type":"text","text":"go test ./..."}]},
				{"type":"rule"}]}`,
			want: "Why\n\nfirst\n\nask @Ann\n\ngo test ./...",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a description tt.doc

			// When converting it to text
			got := jira.Text(json.RawMessage(tt.doc))

			// Then each block is one paragraph and every node's text is kept
			if got != tt.want {
				t.Errorf("Text = %q, want %q", got, tt.want)
			}
		})
	}
}
