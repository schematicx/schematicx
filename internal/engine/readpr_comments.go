package engine

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/schematicx/schematicx/internal/github"
)

const (
	// maxConversationComments is how many of a PR's conversation comments read_pr shows, the newest ones.
	maxConversationComments = 50
	// maxConversationText is how many characters of comment text read_pr shows in all, so the conversation cannot crowd
	// out the diff; the newest comment is shown even when its own text, cut to maxReviewText, is longer.
	maxConversationText = 60000
)

// conversationReading is the conversation comments read_pr shows, oldest first, how many older trusted ones it skipped
// and how many it left out as untrusted.
type conversationReading struct {
	shown   []github.IssueComment
	skipped int
	left    int
}

// conversationComments answers, of comments oldest first, the newest trusted ones that fit maxConversationComments and
// maxConversationText, leaving out ownLogin's (ignoring case) and those isOwn reports as the factory's, uncounted.
func conversationComments(comments []github.IssueComment, ownLogin string, trusted func(string) bool,
	isOwn func(author, body string) bool,
) conversationReading {
	var r conversationReading
	for _, c := range comments {
		if ownLogin != "" && strings.EqualFold(c.Author, ownLogin) || isOwn(c.Author, c.Body) {
			continue
		}
		if !trusted(c.Author) {
			r.left++
			continue
		}
		r.shown = append(r.shown, c)
	}
	first, text := len(r.shown), 0
	for first > 0 && len(r.shown)-first < maxConversationComments {
		body, _ := cutReviewText(r.shown[first-1].Body)
		text += utf8.RuneCountInString(body)
		if text > maxConversationText && first < len(r.shown) {
			break
		}
		first--
	}
	r.skipped, r.shown = first, r.shown[first:]
	return r
}

// writeConversation writes r's shown comments inside a conversation tag, escaping their text so it cannot close the
// tags.
func writeConversation(b *strings.Builder, r conversationReading) {
	b.WriteString("<conversation")
	if r.skipped > 0 {
		fmt.Fprintf(b, " skipped=\"%d\"", r.skipped)
	}
	b.WriteString(">\n")
	for _, c := range r.shown {
		fmt.Fprintf(b, "<comment author=\"%s\" at=\"%s\"", attrEscaper.Replace(c.Author), attrEscaper.Replace(c.CreatedAt))
		body, cut := cutReviewText(c.Body)
		if cut > 0 {
			fmt.Fprintf(b, " cut=\"%d\"", cut)
		}
		fmt.Fprintf(b, ">\n%s\n</comment>\n", tagEscaper.Replace(body))
	}
	b.WriteString("</conversation>\n")
}
