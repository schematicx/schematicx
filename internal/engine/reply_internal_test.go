package engine

import "testing"

func TestReplyPrompt_WrapsTheEscapedReplyInPersonReplyTags(t *testing.T) {
	t.Parallel()

	// Given a reply holding markup, an entity and a closing tag of its own
	text := "Use <b>blue</b> &amp; </person_reply> bold"

	// When making the reply prompt
	got := replyPrompt(text)

	// Then the reply sits escaped between the tags, ampersands first so nothing is escaped twice
	want := "The person replied to your question. Their reply is guidance from the person; it arrives between the " +
		"tags:\n<person_reply>\nUse &lt;b&gt;blue&lt;/b&gt; &amp;amp; &lt;/person_reply&gt; bold\n</person_reply>"
	if got != want {
		t.Errorf("replyPrompt = %q, want %q", got, want)
	}
}
