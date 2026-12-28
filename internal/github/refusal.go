package github

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"
)

// refusalBodyBytes bounds how much of a refusal's body is read: enough for GitHub's message and many errors.
const refusalBodyBytes = 64 << 10

// maxRefusalErrors bounds how many of a refusal's errors are kept.
const maxRefusalErrors = 20

// refusalMessages is GitHub's message and its errors' messages in body, a refusal's JSON, as JSON of the same two
// fields, or "" when body holds neither. Each has token, as written once decoded, taken out and is then cut to
// refusalDetailBytes.
func refusalMessages(body []byte, token string) string {
	var parsed struct {
		Message string            `json:"message"`
		Errors  []json.RawMessage `json:"errors"`
	}
	if json.Unmarshal(body, &parsed) != nil {
		return ""
	}
	kept := struct {
		Message string   `json:"message,omitempty"`
		Errors  []string `json:"errors,omitempty"`
	}{Message: safeMessage(parsed.Message, token)}
	for _, raw := range parsed.Errors {
		if len(kept.Errors) == maxRefusalErrors {
			break
		}
		var text string
		var object struct {
			Message string `json:"message"`
		}
		switch {
		case json.Unmarshal(raw, &text) == nil && text != "":
			kept.Errors = append(kept.Errors, safeMessage(text, token))
		case json.Unmarshal(raw, &object) == nil && object.Message != "":
			kept.Errors = append(kept.Errors, safeMessage(object.Message, token))
		}
	}
	if kept.Message == "" && len(kept.Errors) == 0 {
		return ""
	}
	encoded, err := json.Marshal(kept)
	if err != nil {
		return ""
	}
	return string(encoded)
}

// safeMessage is message, decoded from GitHub's JSON, cut to refusalDetailBytes and without token.
func safeMessage(message, token string) string {
	message = withoutToken(message, token)
	if len(message) > refusalDetailBytes {
		cut := refusalDetailBytes
		for cut > 0 && !utf8.RuneStart(message[cut]) {
			cut--
		}
		message = message[:cut]
	}
	return strings.ToValidUTF8(message, "")
}

// refusalMessage is GitHub's message of status, taken from its Messages, else its errors' messages, else the text of
// its status code.
func refusalMessage(status *StatusError) string {
	var messages struct {
		Message string   `json:"message"`
		Errors  []string `json:"errors"`
	}
	_ = json.Unmarshal([]byte(status.Messages), &messages)
	switch {
	case messages.Message != "":
		return messages.Message
	case len(messages.Errors) > 0:
		return strings.Join(messages.Errors, "; ")
	}
	return http.StatusText(status.Code)
}
