package mcpclient

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// Hidden replaces a secret in what a server said.
const Hidden = "[hidden]"

// Hide is text with each non-empty one of values replaced by Hidden, as it is and as written inside a JSON string,
// longest first, so a shorter value that is part of a longer one cannot leave the rest of it showing. Other forms, such
// as \u0026 for &, are not covered.
func Hide(text string, values ...string) string {
	for _, form := range hiddenForms(values) {
		text = strings.ReplaceAll(text, form, Hidden)
	}
	return text
}

// hiddenForms are the forms of values that Hide replaces, longest first.
func hiddenForms(values []string) []string {
	var forms []string
	for _, value := range values {
		if value == "" {
			continue
		}
		forms = append(forms, value)
		if escaped := jsonStringBody(value); escaped != value {
			forms = append(forms, escaped)
		}
	}
	slices.SortFunc(forms, func(a, b string) int { return len(b) - len(a) })
	return slices.Compact(forms)
}

// jsonStringBody is s as JSON writes it between a string's quotes, leaving &, < and > as they are.
func jsonStringBody(s string) string {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return s
	}
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimSuffix(out.String(), "\n"), `"`), `"`)
}

// HiddenDetail is Detail with values hidden as Hide does. When Detail is the end of a longer text, a start that is the
// end of one of values, whose beginning was cut off, is hidden too.
func (e *ServerError) HiddenDetail(values ...string) string {
	detail := Hide(e.Detail, values...)
	if !e.cut {
		return detail
	}
	longest := 0
	for _, form := range hiddenForms(values) {
		for n := len(form) - 1; n > longest; n-- {
			if strings.HasPrefix(detail, form[len(form)-n:]) {
				longest = n
				break
			}
		}
	}
	if longest == 0 {
		return detail
	}
	return Hidden + detail[longest:]
}

// hideInError hides values in the Detail of err's ServerError, the only part of err that holds what a server said.
// Without values it changes nothing, so that an error several requests share, such as a stopped program's, is not
// written to.
func hideInError(err error, values []string) {
	if len(values) == 0 {
		return
	}
	if serverErr, ok := errors.AsType[*ServerError](err); ok {
		serverErr.Detail = serverErr.HiddenDetail(values...)
	}
}

// contentTypes are MCP's content block types, left as they are in a block so that a value that is also one of them
// leaves the block readable.
var contentTypes = []string{"text", "image", "audio", "resource_link", "resource"}

// blockFields are the field names MCP gives a content block, left as they are in the block's own keys for the same
// reason.
var blockFields = []string{
	"type", "text", "data", "mimeType", "uri", "name", "title", "description", "size", "resource", "blob",
	"annotations", "audience", "priority", "lastModified", "icons", "src", "sizes", "theme", "_meta",
}

// hideInResult is result with values hidden in each string of its content, structured content and meta as decoded,
// object keys included, so that an escape such as \/ cannot keep a value whole; a content block's MCP field names and
// type stay as they are, but not the keys of the objects in a block.
func hideInResult(result Result, values []string) Result {
	if len(values) == 0 {
		return result
	}
	result.Content = hideInJSON(result.Content, values, true)
	result.StructuredContent = hideInJSON(result.StructuredContent, values, false)
	result.Meta = hideInJSON(result.Meta, values, false)
	return result
}

// hideInJSON is raw decoded, with values hidden in its strings, numbers and object keys, and encoded again even when none held
// one: raw itself may hold a value in a duplicate member that decoding drops. With blocks,
// each object in a top-level array keeps its MCP field names, and its type when it is one of contentTypes.
func hideInJSON(raw json.RawMessage, values []string, blocks bool) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return json.RawMessage(Hide(string(raw), values...))
	}
	h := hider{values: values}
	if list, ok := v.([]any); ok && blocks {
		for i, item := range list {
			block, ok := item.(map[string]any)
			if !ok {
				list[i] = h.hide(item)
				continue
			}
			kind, _ := block["type"].(string)
			if !slices.Contains(contentTypes, kind) {
				list[i] = h.hideObject(block, blockFields)
				continue
			}
			delete(block, "type")
			hidden := h.hideObject(block, blockFields)
			hidden["type"] = kind
			list[i] = hidden
		}
	} else {
		v = h.hide(v)
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return json.RawMessage(Hide(string(raw), values...))
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n"))
}

type hider struct {
	values []string
}

// hide is v with values hidden in each of its strings, numbers and object keys, changing v's arrays in place. A number
// that holds a value becomes the string Hidden, as no number can stand for it.
func (h *hider) hide(v any) any {
	switch v := v.(type) {
	case string:
		return h.hideString(v)
	case json.Number:
		if h.hideString(v.String()) != v.String() {
			return Hidden
		}
	case []any:
		for i, item := range v {
			v[i] = h.hide(item)
		}
	case map[string]any:
		return h.hideObject(v, nil)
	}
	return v
}

// hideObject is object with values hidden as hide does, except in its own keys that are one of keep; the objects in it
// get no keep, since a key there that is also an MCP field name may still be a secret.
func (h *hider) hideObject(object map[string]any, keep []string) map[string]any {
	hidden := make(map[string]any, len(object))
	for key, item := range object {
		if !slices.Contains(keep, key) {
			key = h.hideString(key)
		}
		hidden[key] = h.hide(item)
	}
	return hidden
}

func (h *hider) hideString(s string) string {
	return Hide(s, h.values...)
}
