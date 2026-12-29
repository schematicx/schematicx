package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"

	"go.yaml.in/yaml/v3"
)

// AddMCPServer adds server name to mcp_servers in the config at path, leaving every byte outside the new entry as it
// was. It appends the entry to the end of a block mcp_servers mapping, or an mcp_servers block to the end of the file
// when the key is missing, and refuses a flow-style mcp_servers. The result must load with Load's rules and read the
// same as before besides the new server, or nothing is written.
func AddMCPServer(path, name string, server MCPServer) error {
	err := editFile(path, func(data []byte) ([]byte, error) { return spliceMCPServer(data, name, server) })
	if err != nil {
		return fmt.Errorf("add mcp server %s to %s: %w", name, path, err)
	}
	return nil
}

// editFile replaces the file at path, or the file a link at path leads to, with edit's result, keeping its
// permissions. Edits hold a lock on a file beside it from the read to the rename, so two at once never lose one.
func editFile(path string, edit func(data []byte) ([]byte, error)) error {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	lockPath := filepath.Join(filepath.Dir(resolved), "."+filepath.Base(resolved)+".lock")
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // beside the operator's config
	if err != nil {
		return fmt.Errorf("open lock %s: %w", lockPath, err)
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("lock %s: %w", lockPath, err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return err
	}
	updated, err := edit(data)
	if err != nil {
		return err
	}
	return writeAtomically(resolved, updated, info.Mode().Perm())
}

func spliceMCPServer(data []byte, name string, server MCPServer) ([]byte, error) {
	before, err := parse(data)
	if err != nil {
		return nil, err
	}
	if _, taken := before.MCPServers[name]; taken {
		return nil, fmt.Errorf("mcp_servers already has %s", name)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	var updated []byte
	switch {
	case len(doc.Content) == 0:
		updated, err = appendBlock(data, name, server)
	case doc.Content[0].Kind != yaml.MappingNode:
		return nil, errors.New("the file is not a mapping of settings")
	default:
		updated, err = insertEntry(data, doc.Content[0], name, server)
	}
	if err != nil {
		return nil, err
	}
	if err := checkOnlyAdded(before, updated, name, server); err != nil {
		return nil, err
	}
	return updated, nil
}

// insertEntry adds the entry within root's mcp_servers, or a new block at the end of the file when root has none.
func insertEntry(data []byte, root *yaml.Node, name string, server MCPServer) ([]byte, error) {
	for i := 0; i+1 < len(root.Content); i += 2 {
		key, value := root.Content[i], root.Content[i+1]
		if key.Value != "mcp_servers" {
			continue
		}
		lines := splitLines(data)
		switch {
		case value.Kind == yaml.MappingNode && value.Style&yaml.FlowStyle != 0:
			return nil, errors.New("mcp_servers is written in flow style ({…}); write it as a block mapping, one " +
				"server per line, and add again")
		case value.Kind == yaml.ScalarNode && value.ShortTag() == "!!null" && value.Value == "":
			entry, err := entryText(name, server, key.Column-1+2, 2)
			if err != nil {
				return nil, err
			}
			return insertAfterLine(lines, key.Line, entry), nil
		case value.Kind != yaml.MappingNode || len(value.Content) == 0:
			return nil, errors.New("mcp_servers is not a mapping of servers")
		}
		indent := value.Content[0].Column - 1
		step := indent - (key.Column - 1)
		if step <= 0 {
			step = 2
		}
		entry, err := entryText(name, server, indent, step)
		if err != nil {
			return nil, err
		}
		end := len(lines)
		if i+2 < len(root.Content) {
			end = root.Content[i+2].Line - 1
		}
		// Blank lines and comments at the servers' indentation or less before the next key belong to that key or the
		// file's end; a deeper comment belongs to the last server.
		for end > key.Line && isBlankOrComment(lines[end-1]) && !isDeeperComment(lines[end-1], indent) {
			end--
		}
		return insertAfterLine(lines, end, entry), nil
	}
	return appendBlock(data, name, server)
}

func appendBlock(data []byte, name string, server MCPServer) ([]byte, error) {
	entry, err := entryText(name, server, 2, 2)
	if err != nil {
		return nil, err
	}
	out := bytes.Clone(data)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	out = append(out, "mcp_servers:\n"...)
	return append(out, entry...), nil
}

// entryText is the YAML of the one server, each line indented by indent, nested levels by step.
func entryText(name string, server MCPServer, indent, step int) (string, error) {
	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(step)
	if err := encoder.Encode(map[string]MCPServer{name: server}); err != nil {
		return "", fmt.Errorf("encode mcp server %s: %w", name, err)
	}
	if err := encoder.Close(); err != nil {
		return "", fmt.Errorf("encode mcp server %s: %w", name, err)
	}
	var out strings.Builder
	for line := range strings.Lines(buf.String()) {
		out.WriteString(strings.Repeat(" ", indent) + line)
	}
	return out.String(), nil
}

// splitLines splits data into lines that keep their line ends.
func splitLines(data []byte) []string {
	var lines []string
	for line := range strings.Lines(string(data)) {
		lines = append(lines, line)
	}
	return lines
}

// insertAfterLine puts text after the first n lines, ending line n with a line end when it has none.
func insertAfterLine(lines []string, n int, text string) []byte {
	var out strings.Builder
	for _, line := range lines[:n] {
		out.WriteString(line)
	}
	if n > 0 && !strings.HasSuffix(lines[n-1], "\n") {
		out.WriteString("\n")
	}
	out.WriteString(text)
	for _, line := range lines[n:] {
		out.WriteString(line)
	}
	return []byte(out.String())
}

// isDeeperComment is whether line is a comment indented more than indent spaces.
func isDeeperComment(line string, indent int) bool {
	trimmed := strings.TrimLeft(line, " ")
	return strings.HasPrefix(trimmed, "#") && len(line)-len(trimmed) > indent
}

func isBlankOrComment(line string) bool {
	trimmed := strings.TrimSpace(line)
	return trimmed == "" || strings.HasPrefix(trimmed, "#")
}

// checkOnlyAdded refuses an updated file that does not load, or that reads differently from before besides the server.
func checkOnlyAdded(before Config, updated []byte, name string, server MCPServer) error {
	after, err := parse(updated)
	if err != nil {
		return fmt.Errorf("the file with the server added does not read: %w", err)
	}
	if !reflect.DeepEqual(after.MCPServers[name], server) {
		return errors.New("the file with the server added reads another server than the one given")
	}
	delete(after.MCPServers, name)
	if len(after.MCPServers) == 0 {
		after.MCPServers = nil
	}
	if !reflect.DeepEqual(before, after) {
		return errors.New("the file with the server added reads other settings than before")
	}
	return nil
}

// RemoveMCPServer takes server name out of mcp_servers in the config at path, leaving every byte outside the entry as
// it was. The entry is its key's line and the lines under it. Every comment stays, as only the person knows whether
// one is about it: those above and inside it as they were, an inline one as a line of its own. Removing the last
// server leaves mcp_servers empty. It refuses a flow-style mcp_servers. The result must load with Load's rules and
// read the same as before besides the server, or nothing is written.
func RemoveMCPServer(path, name string) error {
	if err := editFile(path, func(data []byte) ([]byte, error) { return spliceOutMCPServer(data, name) }); err != nil {
		return fmt.Errorf("remove mcp server %s from %s: %w", name, path, err)
	}
	return nil
}

func spliceOutMCPServer(data []byte, name string) ([]byte, error) {
	before, err := parse(data)
	if err != nil {
		return nil, err
	}
	if _, ok := before.MCPServers[name]; !ok {
		return nil, fmt.Errorf("mcp_servers has no %s", name)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("the file is not a mapping of settings")
	}
	lines := splitLines(data)
	comments := commentTexts(&doc)
	key, value, err := findMCPServer(doc.Content[0], name)
	if err != nil {
		return nil, err
	}
	start, end := serverLines(lines, comments, doc.Content[0], key)
	kept := keptComments(lines[start:end], start, comments, key, value)
	updated := []byte(strings.Join(lines[:start], "") + kept + strings.Join(lines[end:], ""))
	after, err := parse(updated)
	if err != nil {
		return nil, fmt.Errorf("the file with the server removed does not read: %w", err)
	}
	delete(before.MCPServers, name)
	if len(before.MCPServers) == 0 {
		before.MCPServers = nil
	}
	if len(after.MCPServers) == 0 {
		after.MCPServers = nil
	}
	if !reflect.DeepEqual(before, after) {
		return nil, errors.New("the file with the server removed reads other settings than before")
	}
	return updated, nil
}

// findMCPServer gives the key and value nodes of server name in root's mcp_servers.
func findMCPServer(root *yaml.Node, name string) (key, value *yaml.Node, err error) {
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != "mcp_servers" {
			continue
		}
		servers := root.Content[i+1]
		if servers.Kind != yaml.MappingNode {
			return nil, nil, errors.New("mcp_servers is not a mapping of servers")
		}
		if servers.Style&yaml.FlowStyle != 0 {
			return nil, nil, errors.New("mcp_servers is written in flow style ({…}); write it as a block mapping, one " +
				"server per line, and remove again")
		}
		for j := 0; j+1 < len(servers.Content); j += 2 {
			if servers.Content[j].Value == name {
				return servers.Content[j], servers.Content[j+1], nil
			}
		}
	}
	return nil, nil, fmt.Errorf("mcp_servers has no %s", name)
}

// serverLines gives the 0-based lines [start, end) of the server whose key is key, from its key's line to the line
// before the next node of the file. Blank and comment lines at its end belong to what follows.
func serverLines(lines []string, comments map[string]bool, root, key *yaml.Node) (start, end int) {
	end = len(lines)
	if next := nextSibling(root, key); next != nil {
		end = next.Line - 1
	}
	for end > key.Line && (strings.TrimSpace(lines[end-1]) == "" || isComment(lines[end-1], comments)) {
		end--
	}
	return key.Line - 1, end
}

// nextSibling is the key after key in its mapping, or else the key after mcp_servers in root, or nil.
func nextSibling(root, key *yaml.Node) *yaml.Node {
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != "mcp_servers" {
			continue
		}
		servers := root.Content[i+1].Content
		for j := 0; j+2 < len(servers); j += 2 {
			if servers[j] == key {
				return servers[j+2]
			}
		}
		if i+2 < len(root.Content) {
			return root.Content[i+2]
		}
	}
	return nil
}

// keptComments gives, of the removed lines from line start, the comment lines and each inline comment of the entry as
// a line of its own at its line's indentation.
func keptComments(removed []string, start int, comments map[string]bool, key, value *yaml.Node) string {
	inline := map[int][]string{}
	for _, n := range []*yaml.Node{key, value} {
		lineComments(n, inline)
	}
	var out strings.Builder
	for i, line := range removed {
		switch {
		case isComment(line, comments):
			out.WriteString(line)
		case len(inline[start+i+1]) > 0:
			indent := line[:len(line)-len(strings.TrimLeft(line, " "))]
			for _, c := range inline[start+i+1] {
				out.WriteString(indent + c + "\n")
			}
		}
	}
	return out.String()
}

// lineComments adds each inline comment under n to its node's line in source order. A flow collection's comment
// follows its closing bracket, so it goes after its children's, which can share its first line.
func lineComments(n *yaml.Node, byLine map[int][]string) {
	for _, c := range n.Content {
		lineComments(c, byLine)
	}
	if n.LineComment != "" {
		byLine[n.Line] = append(byLine[n.Line], n.LineComment)
	}
}

// commentTexts is the set of the document's comment lines, trimmed. A line that only looks like a comment, inside a
// block scalar, is data and is not in it.
func commentTexts(n *yaml.Node) map[string]bool {
	set := map[string]bool{}
	var walk func(*yaml.Node)
	walk = func(n *yaml.Node) {
		for _, c := range []string{n.HeadComment, n.LineComment, n.FootComment} {
			for _, line := range strings.Split(c, "\n") {
				if line = strings.TrimSpace(line); line != "" {
					set[line] = true
				}
			}
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(n)
	return set
}

func isComment(line string, comments map[string]bool) bool {
	trimmed := strings.TrimSpace(line)
	return strings.HasPrefix(trimmed, "#") && comments[trimmed]
}
