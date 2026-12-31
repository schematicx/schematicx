package github

import (
	"fmt"
	"regexp"
	"strings"
)

// markerPart is what kind and ref may hold: no spaces, no '>' (so no "-->"), nothing that ends the HTML comment early.
const markerPart = `[A-Za-z0-9._/#:-]+`

var (
	markerPartPattern = regexp.MustCompile(`^` + markerPart + `$`)
	markerLinePattern = regexp.MustCompile(`^<!-- schematicx kind=` + markerPart + ` ref=` + markerPart + ` -->$`)
)

// CommentMarker builds the line that ends every comment schematicx writes, `<!-- schematicx kind=<kind> ref=<ref> -->`.
// kind and ref must be non-empty and hold only ASCII letters, digits and the characters . _ / # : -.
func CommentMarker(kind, ref string) (string, error) {
	if !markerPartPattern.MatchString(kind) {
		return "", fmt.Errorf("comment marker kind %q: want only letters, digits and . _ / # : -", kind)
	}
	if !markerPartPattern.MatchString(ref) {
		return "", fmt.Errorf("comment marker ref %q: want only letters, digits and . _ / # : -", ref)
	}
	return "<!-- schematicx kind=" + kind + " ref=" + ref + " -->", nil
}

// IsOwnComment reports whether a comment is one schematicx wrote: its body's last line, ignoring trailing whitespace,
// is a CommentMarker line and author is the token's login or an identity's login in any case. It is false for the
// token's login while that is unknown.
// Like the Kotlin engine's FactoryBot marker check, the marker alone is not enough, since anyone can type it.
func (t *Trust) IsOwnComment(author, body string) bool {
	if t == nil || author == "" {
		return false
	}
	if !markerLinePattern.MatchString(lastLine(body)) {
		return false
	}
	login := t.tokenLogin(t.ctx)
	return (login != "" && strings.EqualFold(login, author)) || t.isIdentity(author)
}

// lastLine is body's last line, ignoring trailing whitespace.
func lastLine(body string) string {
	body = strings.TrimRight(body, " \t\r\n")
	return body[strings.LastIndex(body, "\n")+1:]
}
