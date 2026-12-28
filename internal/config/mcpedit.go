package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"

	"go.yaml.in/yaml/v3"
)

// AddMCPServer adds server name to mcp_servers in the config at path, leaving every byte outside the new entry as it
// was. It appends the entry to the end of a block mcp_servers mapping, or an mcp_servers block to the end of the file
// when the key is missing, and refuses a flow-style mcp_servers. The result must load with Load's rules and read the
// same as before besides the new server, or nothing is written.
func AddMCPServer(path, name string, server MCPServer) error {
	data, err := os.ReadFile(path) //nolint:gosec // the config path comes from the operator's home or flags
	if err != nil {
		return fmt.Errorf("add mcp server %s to %s: %w", name, path, err)
	}
	updated, err := spliceMCPServer(data, name, server)
	if err != nil {
		return fmt.Errorf("add mcp server %s to %s: %w", name, path, err)
	}
	if err := writeAtomically(path, updated); err != nil {
		return fmt.Errorf("add mcp server %s to %s: %w", name, path, err)
	}
	return nil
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
		// Blank and comment lines before the next key belong to that key or the file's end, not to the last server.
		for end > key.Line && isBlankOrComment(lines[end-1]) {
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
