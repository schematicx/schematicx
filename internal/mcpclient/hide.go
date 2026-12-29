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
	for _, form := range slices.Compact(forms) {
		text = strings.ReplaceAll(text, form, Hidden)
	}
	return text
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

// hideInError hides values in the Detail of err's ServerError, the only part of err that holds what a server said.
func hideInError(err error, values []string) {
	if serverErr, ok := errors.AsType[*ServerError](err); ok {
		serverErr.Detail = Hide(serverErr.Detail, values...)
	}
}
