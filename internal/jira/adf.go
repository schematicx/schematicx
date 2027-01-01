package jira

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ADF is markdown as a document in Jira's format (ADF), version 1: paragraphs, headings, bullet and numbered lists,
// quotes, rules, code blocks, and links, code, emphasis, strong and strike within a line. Markdown it does not know,
// such as a table or HTML, is kept as its plain text, so that nothing is dropped. Markdown reads it back.
func ADF(markdown string) json.RawMessage { return adfDocument(markdownBlocks(markdown)) }

// adfWithLastLine is ADF(markdown) ending in a paragraph of line as plain text, which no open code block takes in.
func adfWithLastLine(markdown, line string) json.RawMessage {
	last := adfNode{Type: "paragraph", Content: []adfNode{{Type: "text", Text: line}}}
	return adfDocument(append(markdownBlocks(markdown), last))
}

func markdownBlocks(markdown string) []adfNode {
	return adfBlocks(strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n"))
}

func adfDocument(content []adfNode) json.RawMessage {
	if content == nil {
		content = []adfNode{}
	}
	encoded, err := json.Marshal(struct {
		Type    string    `json:"type"`
		Version int       `json:"version"`
		Content []adfNode `json:"content"`
	}{"doc", 1, content})
	if err != nil {
		// Strings, numbers and maps of them always encode.
		panic(err)
	}
	return encoded
}

var (
	headingLine = regexp.MustCompile(`^ {0,3}(#{1,6})(?:[ \t]+(.*?))?[ \t]*$`)
	fenceLine   = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})[ \t]*([^`\\s]*)[^`]*$")
	ruleLine    = regexp.MustCompile(`^ {0,3}([-*_])(?:[ \t]*([-*_]))+[ \t]*$`)
	quoteLine   = regexp.MustCompile(`^ {0,3}> ?(.*)$`)
	itemLine    = regexp.MustCompile(`^( *)([-*+]|[0-9]{1,9}[.)])(?:[ \t]+(.*)|[ \t]*$)`)
)

// adfBlocks is lines as ADF blocks.
func adfBlocks(lines []string) []adfNode {
	var blocks []adfNode
	for i := 0; i < len(lines); {
		line := lines[i]
		switch {
		case strings.TrimSpace(line) == "":
			i++
		case fenceLine.MatchString(line):
			var block adfNode
			block, i = adfCodeBlock(lines, i)
			blocks = append(blocks, block)
		case headingLine.MatchString(line):
			m := headingLine.FindStringSubmatch(line)
			blocks = append(blocks, adfNode{
				Type: "heading", Attrs: map[string]any{"level": len(m[1])}, Content: adfInline(m[2]),
			})
			i++
		case isRule(line):
			blocks = append(blocks, adfNode{Type: "rule"})
			i++
		case quoteLine.MatchString(line):
			var quoted []string
			for ; i < len(lines) && quoteLine.MatchString(lines[i]); i++ {
				quoted = append(quoted, quoteLine.FindStringSubmatch(lines[i])[1])
			}
			blocks = append(blocks, adfNode{Type: "blockquote", Content: contained(adfBlocks(quoted))})
		case itemLine.MatchString(line):
			var list adfNode
			list, i = adfList(lines, i)
			blocks = append(blocks, list)
		default:
			start := i
			for i++; i < len(lines) && strings.TrimSpace(lines[i]) != "" && !startsBlock(lines[i]); i++ {
			}
			blocks = append(blocks, adfParagraph(lines[start:i]))
		}
	}
	return blocks
}

func isRule(line string) bool {
	m := ruleLine.FindStringSubmatch(line)
	return m != nil && strings.Count(line, m[1]) >= 3 && strings.Trim(line, " \t"+m[1]) == ""
}

// startsBlock reports whether line begins a block other than a paragraph, which ends the paragraph before it.
func startsBlock(line string) bool {
	return fenceLine.MatchString(line) || headingLine.MatchString(line) || isRule(line) ||
		quoteLine.MatchString(line) || itemLine.MatchString(line)
}

// contained is blocks as ADF's quotes and list items may hold them, which is paragraphs, lists and code blocks and at
// least one block: a heading becomes a paragraph, a rule its dashes, and a quote its own blocks.
func contained(blocks []adfNode) []adfNode {
	var kept []adfNode
	for _, b := range blocks {
		switch b.Type {
		case "heading":
			kept = append(kept, adfNode{Type: "paragraph", Content: b.Content})
		case "rule":
			kept = append(kept, adfNode{Type: "paragraph", Content: []adfNode{{Type: "text", Text: "---"}}})
		case "blockquote":
			kept = append(kept, b.Content...)
		default:
			kept = append(kept, b)
		}
	}
	if len(kept) == 0 {
		return []adfNode{{Type: "paragraph", Content: []adfNode{}}}
	}
	return kept
}

// listItemContent is contained, after an empty paragraph when it starts with a list, which ADF lets no item do.
func listItemContent(blocks []adfNode) []adfNode {
	kept := contained(blocks)
	if kept[0].Type == "bulletList" || kept[0].Type == "orderedList" {
		kept = append([]adfNode{{Type: "paragraph", Content: []adfNode{}}}, kept...)
	}
	return kept
}

// adfCodeBlock is the fenced code block starting at lines[start] and the index of the line after it; an unclosed one
// runs to the end.
func adfCodeBlock(lines []string, start int) (adfNode, int) {
	m := fenceLine.FindStringSubmatch(lines[start])
	fence := m[1]
	indent := len(lines[start]) - len(strings.TrimLeft(lines[start], " "))
	var code []string
	i := start + 1
	for ; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, fence[:1]) == "" {
			i++
			break
		}
		code = append(code, removeIndent(lines[i], indent))
	}
	block := adfNode{Type: "codeBlock"}
	if m[2] != "" {
		block.Attrs = map[string]any{"language": m[2]}
	}
	if text := strings.Join(code, "\n"); text != "" {
		block.Content = []adfNode{{Type: "text", Text: text}}
	}
	return block, i
}

// removeIndent is line without up to n leading spaces.
func removeIndent(line string, n int) string {
	for range n {
		if !strings.HasPrefix(line, " ") {
			break
		}
		line = line[1:]
	}
	return line
}

// adfList is the list whose first item is lines[start] and the index of the line after it. An item holds the lines
// indented to its text, as blocks of their own, and the lines that go on its paragraph; a blank line followed by a
// line of neither ends the list, as does an item of another kind of list.
func adfList(lines []string, start int) (adfNode, int) {
	first := itemLine.FindStringSubmatch(lines[start])
	indent, ordered := len(first[1]), isOrdered(first[2])
	list := adfNode{Type: "bulletList"}
	if ordered {
		list.Type = "orderedList"
		if n, _ := strconv.Atoi(first[2][:len(first[2])-1]); n != 1 {
			list.Attrs = map[string]any{"order": n}
		}
	}
	i := start
	for i < len(lines) {
		m := itemLine.FindStringSubmatch(lines[i])
		if m == nil || len(m[1]) != indent || isOrdered(m[2]) != ordered {
			break
		}
		width := indent + len(m[2]) + 1
		body := []string{m[3]}
		for i++; i < len(lines); i++ {
			line := lines[i]
			if strings.TrimSpace(line) == "" {
				if i+1 < len(lines) && leadingSpaces(lines[i+1]) >= width {
					body = append(body, "")
					continue
				}
				break
			}
			if leadingSpaces(line) >= width {
				body = append(body, removeIndent(line, width))
				continue
			}
			if leadingSpaces(line) <= indent && startsBlock(line) {
				break
			}
			// A lazy line goes on the paragraph above it.
			body = append(body, strings.TrimLeft(line, " "))
		}
		list.Content = append(list.Content, adfNode{Type: "listItem", Content: listItemContent(adfBlocks(body))})
		if i < len(lines) && strings.TrimSpace(lines[i]) == "" {
			next := i + 1
			if next < len(lines) {
				if m := itemLine.FindStringSubmatch(lines[next]); m != nil && len(m[1]) == indent &&
					isOrdered(m[2]) == ordered {
					i = next
				}
			}
		}
	}
	return list, i
}

func isOrdered(marker string) bool { return !strings.ContainsAny(marker[:1], "-*+") }

func leadingSpaces(line string) int { return len(line) - len(strings.TrimLeft(line, " ")) }

// adfParagraph is lines as one paragraph, each line after the first on a line of its own as GitHub shows them.
func adfParagraph(lines []string) adfNode {
	var content []adfNode
	for i, line := range lines {
		line = strings.TrimLeft(line, " \t")
		if i < len(lines)-1 {
			line = strings.TrimSuffix(strings.TrimRight(line, " \t"), `\`)
		} else {
			line = strings.TrimRight(line, " \t")
		}
		if i > 0 {
			content = append(content, adfNode{Type: "hardBreak"})
		}
		content = append(content, adfInline(line)...)
	}
	return adfNode{Type: "paragraph", Content: content}
}

// adfInline is one line of Markdown as ADF text nodes with marks.
func adfInline(text string) []adfNode {
	p := inlineParser{}
	p.parse(text, nil)
	return p.nodes
}

// inlineParser collects text nodes, joining those that follow each other with the same marks.
type inlineParser struct {
	nodes []adfNode
}

func (p *inlineParser) add(text string, marks []adfMark) {
	if text == "" {
		return
	}
	if n := len(p.nodes); n > 0 && slices.EqualFunc(p.nodes[n-1].Marks, marks, sameMark) {
		p.nodes[n-1].Text += text
		return
	}
	p.nodes = append(p.nodes, adfNode{Type: "text", Text: text, Marks: slices.Clone(marks)})
}

func sameMark(a, b adfMark) bool {
	return a.Type == b.Type && a.Attrs["href"] == b.Attrs["href"]
}

// markdownPunctuation are the characters a backslash keeps from being read as Markdown.
const markdownPunctuation = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"

// emphases are the Markdown marks that wrap text, longest first so that ** is not read as two *.
var emphases = []struct{ delimiter, mark string }{
	{"**", "strong"}, {"__", "strong"}, {"~~", "strike"}, {"*", "em"}, {"_", "em"},
}

// parse adds text, under marks, as nodes.
func (p *inlineParser) parse(text string, marks []adfMark) {
	var plain strings.Builder
	flush := func() {
		p.add(plain.String(), marks)
		plain.Reset()
	}
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case c == '\\' && i+1 < len(text) && strings.IndexByte(markdownPunctuation, text[i+1]) >= 0:
			plain.WriteByte(text[i+1])
			i += 2
			continue
		case c == '`':
			if code, end, ok := codeSpanAt(text, i); ok {
				flush()
				p.add(code, codeMarks(marks))
				i = end
				continue
			}
			run := i + longestRun(text[i:], '`')
			for run < len(text) && text[run] == '`' {
				run++
			}
			plain.WriteString(text[i:run])
			i = run
			continue
		case c == '[':
			if label, href, end, ok := linkAt(text, i); ok {
				flush()
				p.parse(label, append(slices.Clone(marks), adfMark{Type: "link", Attrs: map[string]any{"href": href}}))
				i = end
				continue
			}
		case c == '<':
			if end := strings.IndexByte(text[i:], '>'); end > 0 {
				href := text[i+1 : i+end]
				if (strings.HasPrefix(href, "https://") || strings.HasPrefix(href, "http://")) &&
					!strings.ContainsAny(href, " <") {
					flush()
					p.add(href, append(slices.Clone(marks), adfMark{Type: "link", Attrs: map[string]any{"href": href}}))
					i += end + 1
					continue
				}
			}
		case c == '*' || c == '_' || c == '~':
			if inner, mark, end, ok := emphasisAt(text, i); ok && !hasMark(marks, mark) {
				flush()
				p.parse(inner, append(slices.Clone(marks), adfMark{Type: mark}))
				i = end
				continue
			}
		}
		plain.WriteByte(c)
		i++
	}
	flush()
}

func hasMark(marks []adfMark, typ string) bool {
	return slices.ContainsFunc(marks, func(m adfMark) bool { return m.Type == typ })
}

// codeMarks are the marks of a code span inside marks: ADF lets code go only with a link.
func codeMarks(marks []adfMark) []adfMark {
	kept := []adfMark{}
	for _, m := range marks {
		if m.Type == "link" {
			kept = append(kept, m)
		}
	}
	return append(kept, adfMark{Type: "code"})
}

// codeSpanAt reads the code span whose backticks start at text[i]: its code and the index after it.
func codeSpanAt(text string, i int) (string, int, bool) {
	n := 0
	for i+n < len(text) && text[i+n] == '`' {
		n++
	}
	ticks := text[i : i+n]
	for from := i + n; from < len(text); {
		at := strings.Index(text[from:], ticks)
		if at < 0 {
			return "", 0, false
		}
		at += from
		end := at + n
		if end < len(text) && text[end] == '`' {
			for end < len(text) && text[end] == '`' {
				end++
			}
			from = end
			continue
		}
		code := text[i+n : at]
		if len(code) >= 2 && code[0] == ' ' && code[len(code)-1] == ' ' && strings.Trim(code, " ") != "" {
			code = code[1 : len(code)-1]
		}
		return code, end, true
	}
	return "", 0, false
}

// linkAt reads the link [label](href) starting at text[i]: its label, its address and the index after it.
func linkAt(text string, i int) (label, href string, end int, ok bool) {
	depth := 0
	close := -1
	for j := i; j < len(text) && close < 0; j++ {
		switch text[j] {
		case '\\':
			j++
		case '`':
			if _, after, isCode := codeSpanAt(text, j); isCode {
				j = after - 1
			}
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				close = j
			}
		}
	}
	if close < 0 || close+1 >= len(text) || text[close+1] != '(' {
		return "", "", 0, false
	}
	rest := text[close+2:]
	var target string
	if strings.HasPrefix(rest, "<") {
		gt := strings.IndexByte(rest, '>')
		if gt < 0 || gt+1 >= len(rest) || rest[gt+1] != ')' {
			return "", "", 0, false
		}
		target, end = rest[1:gt], close+2+gt+2
	} else {
		parens := 0
		j := 0
		for ; j < len(rest); j++ {
			switch rest[j] {
			case '(':
				parens++
			case ')':
				parens--
			case ' ':
				return "", "", 0, false
			}
			if parens < 0 {
				break
			}
		}
		if j == len(rest) {
			return "", "", 0, false
		}
		target, end = rest[:j], close+2+j+1
	}
	if target == "" {
		return "", "", 0, false
	}
	return text[i+1 : close], target, end, true
}

// emphasisAt reads the emphasis whose delimiter starts at text[i]: the text inside, its mark and the index after it.
// A delimiter opens only before a non-space and closes only after one; _ does neither inside a word.
func emphasisAt(text string, i int) (inner, mark string, end int, ok bool) {
	for _, e := range emphases {
		d := e.delimiter
		if !strings.HasPrefix(text[i:], d) {
			continue
		}
		open := i + len(d)
		if open >= len(text) || text[open] == ' ' || text[open] == '\t' || strings.HasPrefix(text[open:], d[:1]) {
			continue
		}
		if d[0] == '_' && i > 0 && isWordByte(text[i-1]) {
			continue
		}
		for from := open + 1; from <= len(text)-len(d); from++ {
			if !strings.HasPrefix(text[from:], d) {
				continue
			}
			after := from + len(d)
			if text[from-1] == ' ' || text[from-1] == '\t' || (after < len(text) && text[after] == d[0]) ||
				(len(d) == 1 && text[from-1] == d[0]) {
				continue
			}
			if d[0] == '_' && after < len(text) && isWordByte(text[after]) {
				continue
			}
			return text[open:from], e.mark, after, true
		}
	}
	return "", "", 0, false
}

func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}
