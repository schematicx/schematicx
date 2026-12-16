package github_test

import (
	"testing"

	"github.com/schematicx/schematicx/internal/github"
)

const ownMarker = "<!-- schematicx kind=plan ref=G-16 -->"

func TestTrust_IsOwnCommentOnlyForTheMarkerAsLastLineByTheTokensLogin(t *testing.T) {
	cases := []struct {
		name       string
		tokenLogin string
		author     string
		body       string
		want       bool
	}{
		{"marker as last line by the token's login", "schematicx-bot", "schematicx-bot", "Plan ready.\n\n" + ownMarker, true},
		{"marker followed by trailing newlines", "schematicx-bot", "schematicx-bot", "Plan ready.\n" + ownMarker + "\n\n", true},
		{"marker alone as the whole body", "schematicx-bot", "schematicx-bot", ownMarker, true},
		{"author in a different case", "schematicx-bot", "Schematicx-Bot", "Plan ready.\n" + ownMarker, true},
		{"different author", "schematicx-bot", "mallory", "Plan ready.\n" + ownMarker, false},
		{"Kotlin factory marker", "schematicx-bot", "schematicx-bot", "Plan ready.\n<!-- factory -->", false},
		{"marker without ref", "schematicx-bot", "schematicx-bot", "Plan ready.\n<!-- schematicx kind=plan -->", false},
		{"marker with a space in kind", "schematicx-bot", "schematicx-bot", "x\n<!-- schematicx kind=pl an ref=G-16 -->", false},
		{"marker with text before it on the line", "schematicx-bot", "schematicx-bot", "Plan ready. " + ownMarker, false},
		{"marker not on the last line", "schematicx-bot", "schematicx-bot", ownMarker + "\nmore text", false},
		{"no marker", "schematicx-bot", "schematicx-bot", "Plan ready.", false},
		{"token's login unknown", "", "schematicx-bot", "Plan ready.\n" + ownMarker, false},
		{"token's login unknown and author empty", "", "", "Plan ready.\n" + ownMarker, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given trust in the token's login
			trust := github.NewTrust(tc.tokenLogin, nil)

			// When asking whether the comment is schematicx's own
			got := trust.IsOwnComment(tc.author, tc.body)

			// Then it is own only for the marker as last line by the token's login
			if got != tc.want {
				t.Errorf("IsOwnComment(%q, %q) = %v, want %v", tc.author, tc.body, got, tc.want)
			}
		})
	}
}

func TestTrust_IsOwnCommentIsFalseForAListedLoginThatIsNotTheTokens(t *testing.T) {
	// Given trust in the token's login and a listed login
	trust := github.NewTrust("schematicx-bot", []string{"alice"})

	// When the listed login posts a comment ending in the marker
	got := trust.IsOwnComment("alice", "Hi\n"+ownMarker)

	// Then it is not schematicx's own
	if got {
		t.Error("IsOwnComment by a listed login = true, want false")
	}
}

func TestCommentMarker_BuildsALineIsOwnCommentRecognises(t *testing.T) {
	// Given trust in the token's login
	trust := github.NewTrust("schematicx-bot", nil)

	// When building a marker and ending a comment with it
	marker, err := github.CommentMarker("review", "owner/repo#123")
	if err != nil {
		t.Fatalf("CommentMarker: %v", err)
	}

	// Then it is the documented line and the comment is recognised as own
	if want := "<!-- schematicx kind=review ref=owner/repo#123 -->"; marker != want {
		t.Errorf("marker = %q, want %q", marker, want)
	}
	if !trust.IsOwnComment("schematicx-bot", "Looks good.\n"+marker) {
		t.Error("IsOwnComment of a comment ending in CommentMarker = false, want true")
	}
}

func TestCommentMarker_RefusesKindsAndRefsThatWouldBreakTheMarker(t *testing.T) {
	cases := []struct {
		name, kind, ref string
	}{
		{"empty kind", "", "G-16"},
		{"empty ref", "plan", ""},
		{"space in kind", "pl an", "G-16"},
		{"space in ref", "plan", "G 16"},
		{"comment end in ref", "plan", "G-16-->"},
		{"comment end in kind", "-->", "G-16"},
		{"newline in ref", "plan", "G\n16"},
		{"equals sign in kind", "plan=x", "G-16"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given a kind or ref with a character the marker cannot hold

			// When building the marker
			_, err := github.CommentMarker(tc.kind, tc.ref)

			// Then it is refused
			if err == nil {
				t.Errorf("CommentMarker(%q, %q) succeeded, want an error", tc.kind, tc.ref)
			}
		})
	}
}
