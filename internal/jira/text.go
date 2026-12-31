package jira

import (
	"encoding/json"
	"strings"
)

// adfNode is a node of Jira's document format (ADF).
type adfNode struct {
	Type    string         `json:"type"`
	Text    string         `json:"text"`
	Attrs   map[string]any `json:"attrs"`
	Content []adfNode      `json:"content"`
}

// inlineTypes are the ADF nodes that sit inside a block's line of text.
var inlineTypes = map[string]bool{
	"text": true, "hardBreak": true, "mention": true, "emoji": true, "inlineCard": true, "date": true,
	"status": true, "placeholder": true, "mediaInline": true,
}

// Text is the plain text of description, a document in Jira's format (ADF): each block that holds text, such as a
// paragraph, a heading or a list item, is one paragraph, and paragraphs are split by a blank line. Every node's text
// is kept; "" for no document.
func Text(description json.RawMessage) string {
	if len(description) == 0 || string(description) == "null" {
		return ""
	}
	var doc adfNode
	if err := json.Unmarshal(description, &doc); err != nil {
		var plain string
		if json.Unmarshal(description, &plain) == nil {
			return plain
		}
		return ""
	}
	var paragraphs []string
	collectBlocks(doc, &paragraphs)
	return strings.Join(paragraphs, "\n\n")
}

// collectBlocks adds the text of each block under node to paragraphs, in order, leaving out empty ones.
func collectBlocks(node adfNode, paragraphs *[]string) {
	if inlineTypes[node.Type] || allInline(node.Content) {
		var line strings.Builder
		if inlineTypes[node.Type] {
			line.WriteString(inlineText(node))
		}
		for _, child := range node.Content {
			line.WriteString(inlineText(child))
		}
		if text := strings.TrimSpace(line.String()); text != "" {
			*paragraphs = append(*paragraphs, text)
		}
		return
	}
	for _, child := range node.Content {
		collectBlocks(child, paragraphs)
	}
}

func allInline(nodes []adfNode) bool {
	for _, n := range nodes {
		if !inlineTypes[n.Type] {
			return false
		}
	}
	return len(nodes) > 0
}

// inlineText is what an inline node shows: its text, a line break, or the text, name or address in its attributes.
func inlineText(node adfNode) string {
	switch node.Type {
	case "text":
		return node.Text
	case "hardBreak":
		return "\n"
	}
	for _, attr := range []string{"text", "shortName", "url", "timestamp"} {
		if value, ok := node.Attrs[attr].(string); ok && value != "" {
			return value
		}
	}
	return ""
}
