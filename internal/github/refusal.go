package github

import (
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

// refusalBodyBytes bounds how much of a refusal's body is read: enough for GitHub's message and many errors.
const refusalBodyBytes = 64 << 10

// maxRefusalErrors bounds how many of a refusal's errors are kept.
const maxRefusalErrors = 20

// tokenLeftOut stands for a message of GitHub that held the token in a form other than as written.
const tokenLeftOut = "[left out: it held the token]"

// refusalMessages is GitHub's message and its errors' messages in body, a refusal's JSON, as JSON of the same two
// fields, or "" when body holds neither. Each is cut to refusalDetailBytes; one holding token as written has it taken
// out, one holding it in another form (escaped again, percent-encoded, base64) is left out.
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
	if len(token) >= minRedactedToken {
		message = strings.ReplaceAll(message, token, "[token]")
		if holdsTokenInAnotherForm(message, token) {
			return tokenLeftOut
		}
	}
	if len(message) > refusalDetailBytes {
		cut := refusalDetailBytes
		for cut > 0 && !utf8.RuneStart(message[cut]) {
			cut--
		}
		message = message[:cut]
	}
	return strings.ToValidUTF8(message, "")
}

// base64Run is a run of characters of standard or URL-safe base64 long enough to hold a token.
var base64Run = regexp.MustCompile(`[A-Za-z0-9+/_=-]{8,}`)

func holdsTokenInAnotherForm(message, token string) bool {
	for range jsonEscapeBytes {
		unescaped := withoutJSONEscapes(message)
		if unescaped == message {
			break
		}
		message = unescaped
		if strings.Contains(message, token) {
			return true
		}
	}
	if strings.Contains(percentDecoded(message), token) {
		return true
	}
	for _, run := range base64Run.FindAllString(message, -1) {
		run = strings.TrimRight(run, "=")
		// The run may start inside a word before the encoded text, so each of the 4 places a quantum can start is tried.
		for skip := 0; skip < 4 && skip < len(run); skip++ {
			part := run[skip:]
			if len(part)%4 == 1 {
				part = part[:len(part)-1]
			}
			for _, encoding := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
				if decoded, err := encoding.DecodeString(part); err == nil && strings.Contains(string(decoded), token) {
					return true
				}
			}
		}
	}
	return false
}
