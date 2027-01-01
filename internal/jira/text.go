package jira

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// adfNode is a node of Jira's document format (ADF).
type adfNode struct {
	Type    string         `json:"type"`
	Text    string         `json:"text,omitempty"`
	Attrs   map[string]any `json:"attrs,omitempty"`
	Marks   []adfMark      `json:"marks,omitempty"`
	Content []adfNode      `json:"content,omitempty"`
}

// adfMark is a mark on an ADF text node, such as strong or a link.
type adfMark struct {
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

// inlineTypes are the ADF nodes that sit inside a block's line of text.
var inlineTypes = map[string]bool{
	"text": true, "hardBreak": true, "mention": true, "emoji": true, "inlineCard": true, "date": true, "status": true,
}

// Markdown is description, a document in Jira's format (ADF), as Markdown: headings, lists, links, code, quotes,
// rules and tables come through as Markdown, and blocks are split by a blank line. A node of a type it does not know
// keeps its own text and that of its children, the first of each such type named in an HTML comment before it. An HTML
// comment stands for each such node, mention, card or the like that has no text, so no node is dropped silently. ""
// for no document.
func Markdown(description json.RawMessage) string {
	if len(description) == 0 || string(description) == "null" {
		return ""
	}
	var doc adfNode
	if err := json.Unmarshal(description, &doc); err != nil {
		var plain string
		if json.Unmarshal(description, &plain) == nil {
			return plain
		}
		return unreadable(description)
	}
	if doc.Type != "doc" {
		return unreadable(description)
	}
	w := markdownWriter{named: map[string]bool{}}
	return strings.Join(w.blocks(doc.Content), "\n\n")
}

// unreadable is description as it came, for one that is no document in Jira's format.
func unreadable(description json.RawMessage) string {
	return "<!-- Jira text in a form that could not be read -->\n" + codeFence("json", string(description))
}

// markdownWriter writes one document's nodes as Markdown.
type markdownWriter struct {
	named  map[string]bool
	inCell bool
}

// blocks is each block of nodes as Markdown, leaving out empty ones; a run of inline nodes is one paragraph.
func (w *markdownWriter) blocks(nodes []adfNode) []string {
	var out []string
	add := func(s string) {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	for i := 0; i < len(nodes); i++ {
		if inlineTypes[nodes[i].Type] {
			j := i
			for j < len(nodes) && inlineTypes[nodes[j].Type] {
				j++
			}
			add(strings.TrimSpace(w.inline(nodes[i:j])))
			i = j - 1
			continue
		}
		add(w.block(nodes[i]))
	}
	return out
}

func (w *markdownWriter) block(node adfNode) string {
	switch node.Type {
	case "paragraph":
		return strings.TrimSpace(w.inline(node.Content))
	case "heading":
		level := min(max(intAttr(node, "level", 1), 1), 6)
		return strings.Repeat("#", level) + " " + strings.TrimSpace(w.inline(node.Content))
	case "bulletList", "orderedList":
		return w.list(node)
	case "codeBlock":
		return codeBlock(node)
	case "blockquote":
		return prefixLines(strings.Join(w.blocks(node.Content), "\n\n"), "> ", ">")
	case "rule":
		return "---"
	case "table":
		return w.table(node)
	}
	parts := w.blocks(node.Content)
	if own := attrText(node); own != "" {
		parts = append([]string{own}, parts...)
	}
	text := strings.Join(parts, "\n\n")
	if text == "" {
		return textless(node.Type)
	}
	if mark := w.unknown(node.Type); mark != "" {
		return mark + "\n" + text
	}
	return text
}

// unknown is an HTML comment naming typ the first time a node of that type the writer does not know is met, else "".
func (w *markdownWriter) unknown(typ string) string {
	if w.named[typ] {
		return ""
	}
	w.named[typ] = true
	return nodeComment(typ, "kept as its text")
}

// textless is an HTML comment standing for a node of type typ that has no text, so that each one shows.
func textless(typ string) string { return nodeComment(typ, "which has no text") }

func nodeComment(typ, what string) string {
	return fmt.Sprintf("<!-- Jira node %s, %s -->", strings.ReplaceAll(typ, "--", "-"), what)
}

func (w *markdownWriter) list(node adfNode) string {
	number := intAttr(node, "order", 1)
	var items []string
	for _, item := range node.Content {
		marker := "- "
		if node.Type == "orderedList" {
			marker = strconv.Itoa(number) + ". "
			number++
		}
		parts := item.Content
		if item.Type != "listItem" {
			parts = []adfNode{item}
		}
		var body strings.Builder
		for i, part := range w.blocks(parts) {
			if i > 0 {
				body.WriteString("\n")
				if !strings.HasPrefix(strings.TrimLeft(part, " "), "- ") && !startsNumbered(part) {
					body.WriteString("\n")
				}
			}
			body.WriteString(part)
		}
		indent := strings.Repeat(" ", len(marker))
		items = append(items, marker+strings.TrimPrefix(prefixLines(body.String(), indent, ""), indent))
	}
	return strings.Join(items, "\n")
}

func startsNumbered(s string) bool {
	digits := strings.TrimLeft(s, "0123456789")
	return len(digits) < len(s) && strings.HasPrefix(digits, ". ")
}

func codeBlock(node adfNode) string {
	var code strings.Builder
	for _, child := range node.Content {
		code.WriteString(child.Text)
	}
	language, _ := node.Attrs["language"].(string)
	return codeFence(language, strings.TrimSuffix(code.String(), "\n"))
}

func codeFence(language, text string) string {
	fence := strings.Repeat("`", max(3, longestRun(text, '`')+1))
	return fence + language + "\n" + text + "\n" + fence
}

func (w *markdownWriter) table(node adfNode) string {
	var rows [][]string
	columns := 0
	header := false
	for i, row := range node.Content {
		var cells []string
		for _, cell := range row.Content {
			if i == 0 && cell.Type == "tableHeader" {
				header = true
			}
			cells = append(cells, w.cell(cell))
		}
		columns = max(columns, len(cells))
		rows = append(rows, cells)
	}
	if columns == 0 {
		return ""
	}
	if !header {
		rows = append([][]string{make([]string, columns)}, rows...)
	}
	separator := make([]string, columns)
	for i := range separator {
		separator[i] = "---"
	}
	lines := []string{tableLine(rows[0], columns), tableLine(separator, columns)}
	for _, row := range rows[1:] {
		lines = append(lines, tableLine(row, columns))
	}
	return strings.Join(lines, "\n")
}

// cell is a table cell's blocks on one line, split by <br>, with | escaped.
func (w *markdownWriter) cell(node adfNode) string {
	w.inCell = true
	defer func() { w.inCell = false }()
	text := strings.Join(w.blocks(node.Content), "<br>")
	return strings.ReplaceAll(strings.ReplaceAll(text, "\n", "<br>"), "|", `\|`)
}

func tableLine(cells []string, columns int) string {
	padded := make([]string, columns)
	copy(padded, cells)
	return "| " + strings.Join(padded, " | ") + " |"
}

func (w *markdownWriter) inline(nodes []adfNode) string {
	var line strings.Builder
	for _, node := range nodes {
		switch node.Type {
		case "text":
			line.WriteString(markedText(node))
		case "hardBreak":
			if w.inCell {
				line.WriteString("<br>")
			} else {
				line.WriteString("\\\n")
			}
		case "mention", "emoji", "inlineCard", "date", "status":
			line.WriteString(cmp.Or(attrText(node), textless(node.Type)))
		default:
			text := attrText(node) + w.inline(node.Content)
			if text == "" {
				line.WriteString(textless(node.Type))
				continue
			}
			line.WriteString(w.unknown(node.Type) + text)
		}
	}
	return line.String()
}

// attrText is the text, name, title or address in a node's attributes, or a date node's day.
func attrText(node adfNode) string {
	if node.Type == "date" {
		text, _ := node.Attrs["timestamp"].(string)
		if millis, err := strconv.ParseInt(text, 10, 64); err == nil {
			return time.UnixMilli(millis).UTC().Format(time.DateOnly)
		}
	}
	for _, attr := range []string{"text", "shortName", "title", "alt", "url", "timestamp"} {
		if value, ok := node.Attrs[attr].(string); ok && value != "" {
			return value
		}
	}
	return ""
}

// labelEscaper keeps a link's text from ending its label, and hrefEscaper its address from ending the link.
var (
	labelEscaper = strings.NewReplacer(`\`, `\\`, "[", `\[`, "]", `\]`)
	hrefEscaper  = strings.NewReplacer(
		"(", "%28", ")", "%29", " ", "%20", "<", "%3C", ">", "%3E", `\`, "%5C", "\n", "%0A", "\r", "%0D", "\t", "%09",
	)
)

// markedText is a text node's text with its code, strong, em, strike and link marks as Markdown. Other marks, such as
// underline or a colour, keep the plain text.
func markedText(node adfNode) string {
	text := node.Text
	var href string
	has := map[string]bool{}
	for _, mark := range node.Marks {
		has[mark.Type] = true
		if mark.Type == "link" {
			href, _ = mark.Attrs["href"].(string)
		}
	}
	if has["code"] {
		text = codeSpan(text)
	} else {
		if href != "" {
			text = labelEscaper.Replace(text)
		}
		for _, m := range []struct{ mark, wrap string }{{"strike", "~~"}, {"em", "*"}, {"strong", "**"}} {
			if has[m.mark] {
				text = wrap(text, m.wrap)
			}
		}
	}
	if href != "" {
		return "[" + text + "](" + hrefEscaper.Replace(href) + ")"
	}
	return text
}

// wrap is text between with, the spaces around it left outside, since Markdown does not close **bold ** at a space.
func wrap(text, with string) string {
	inner := strings.TrimSpace(text)
	if inner == "" {
		return text
	}
	start := strings.Index(text, inner)
	return text[:start] + with + inner + with + text[start+len(inner):]
}

func codeSpan(text string) string {
	ticks := strings.Repeat("`", longestRun(text, '`')+1)
	if strings.HasPrefix(text, "`") || strings.HasSuffix(text, "`") {
		return ticks + " " + text + " " + ticks
	}
	return ticks + text + ticks
}

func longestRun(s string, c byte) int {
	longest, run := 0, 0
	for i := range len(s) {
		if s[i] == c {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return longest
}

// prefixLines is s with prefix before each line, or blank before an empty one.
func prefixLines(s, prefix, blank string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if line == "" {
			lines[i] = blank
		} else {
			lines[i] = prefix + line
		}
	}
	return strings.Join(lines, "\n")
}

func intAttr(node adfNode, name string, fallback int) int {
	if value, ok := node.Attrs[name].(float64); ok {
		return int(value)
	}
	return fallback
}
