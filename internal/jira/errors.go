package jira

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"
)

// StatusError is Jira refusing a request, or answering one with errors in its body: Code is its HTTP status, which is
// 200 for an answer whose body holds errors.
type StatusError struct {
	Method string
	Path   string
	Code   int
	// Messages is Jira's errorMessages and errors in the body as JSON of the same two fields, "" when it holds neither.
	Messages string
}

func (e *StatusError) Error() string {
	text := fmt.Sprintf("Jira answered %s %s with %d %s", e.Method, e.Path, e.Code, http.StatusText(e.Code))
	if e.Messages != "" {
		text += ": " + e.Messages
	}
	return text
}

// BodyReadError is a Jira answer whose body broke off or could not be decoded.
type BodyReadError struct {
	Method string
	Path   string
	Err    error
}

func (e *BodyReadError) Error() string {
	return fmt.Sprintf("read Jira's answer to %s %s: %v", e.Method, e.Path, e.Err)
}

func (e *BodyReadError) Unwrap() error { return e.Err }

// maxMessages bounds how many of Jira's messages an error keeps, and maxMessageBytes the length of each.
const (
	maxMessages     = 20
	maxMessageBytes = 1 << 10
)

// errorMessages is Jira's errorMessages and errors in body, as JSON holding only those two fields with each message
// cut and without secret, or "" when body holds neither.
func errorMessages(body []byte, secret string) string {
	var parsed struct {
		ErrorMessages []string          `json:"errorMessages"`
		Errors        map[string]string `json:"errors"`
	}
	if json.Unmarshal(body, &parsed) != nil {
		return ""
	}
	kept := struct {
		ErrorMessages []string          `json:"errorMessages,omitempty"`
		Errors        map[string]string `json:"errors,omitempty"`
	}{}
	for _, message := range parsed.ErrorMessages {
		if len(kept.ErrorMessages) < maxMessages && message != "" {
			kept.ErrorMessages = append(kept.ErrorMessages, safeMessage(message, secret))
		}
	}
	fields := make([]string, 0, len(parsed.Errors))
	for field := range parsed.Errors {
		fields = append(fields, field)
	}
	slices.Sort(fields)
	for _, field := range fields {
		if len(kept.Errors) == maxMessages {
			break
		}
		if kept.Errors == nil {
			kept.Errors = map[string]string{}
		}
		kept.Errors[safeMessage(field, secret)] = safeMessage(parsed.Errors[field], secret)
	}
	if len(kept.ErrorMessages) == 0 && len(kept.Errors) == 0 {
		return ""
	}
	encoded, err := json.Marshal(kept)
	if err != nil {
		return ""
	}
	return string(encoded)
}

// safeMessage is message without secret, cut to maxMessageBytes.
func safeMessage(message, secret string) string {
	if secret != "" {
		message = strings.ReplaceAll(message, secret, "[access left out]")
	}
	if len(message) > maxMessageBytes {
		cut := maxMessageBytes
		for cut > 0 && !utf8.RuneStart(message[cut]) {
			cut--
		}
		message = message[:cut]
	}
	return strings.ToValidUTF8(message, "")
}
