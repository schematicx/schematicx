package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/workitem"
	"github.com/schematicx/schematicx/internal/worktree"
)

const reviewPRName = "review_pr"

var reviewPRTool = mcpTool{
	name:   reviewPRName,
	listed: true,
	info: func(definition.Station) ToolInfo {
		return ToolInfo{
			Name: reviewPRName,
			Description: "Post one review on the work item's pull request, on the commit your last read_pr read: " +
				"approve, request_changes or comment, with a text and comments on lines of the diff's new side. It " +
				"only posts; finish still decides where the work item goes.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"verdict":{"type":"string","enum":["approve","request_changes","comment"]},` +
				`"text":{"type":"string","description":"The review's text, plain Markdown."},` +
				`"comments":{"type":"array","items":{"type":"object","properties":{` +
				`"path":{"type":"string","description":"The file, as the diff names it."},` +
				`"line":{"type":"integer","minimum":1,"description":"The line on the diff's new side."},` +
				`"text":{"type":"string"}},"required":["path","line","text"],"additionalProperties":false}}},` +
				`"required":["verdict","text"],"additionalProperties":false}`),
		}
	},
	call: callReviewPR,
}

// reviewEvents are GitHub's review events of review_pr's verdicts.
var reviewEvents = map[string]string{
	"approve":         "APPROVE",
	"request_changes": "REQUEST_CHANGES",
	"comment":         "COMMENT",
}

// PostedReview is a review a run posted on its work item's PR, as the engine keeps it: GitHub may dismiss its own copy
// once the PR moves on.
type PostedReview struct {
	// Identity is the posts_as name it was posted as, "" for the main token.
	Identity string
	Login    string
	// Verdict is review_pr's: approve, request_changes or comment.
	Verdict  string
	Commit   string
	ReviewID int64
	URL      string
	At       time.Time
}

type reviewPRInput struct {
	Verdict  string
	Text     string
	Comments []reviewPRComment
}

type reviewPRComment struct {
	Path string
	Line int
	Text string
}

const reviewPRShape = "it takes {\"verdict\": string, \"text\": string, \"comments\": [{\"path\": string, " +
	"\"line\": integer, \"text\": string}]}"

// reviewPRArgs reads review_pr's arguments as its schema allows, or why they are refused: its keys exactly, each of
// its type, the verdict one of three, a text that is not blank, and each comment a path, a line of at least 1 and a
// text.
func reviewPRArgs(args json.RawMessage) (reviewPRInput, string) {
	in, err := decodeReviewPRArgs(args)
	if err != nil {
		return reviewPRInput{}, fmt.Sprintf("review_pr: the arguments are malformed (%v); %s.", err, reviewPRShape)
	}
	if _, ok := reviewEvents[in.Verdict]; !ok {
		return reviewPRInput{}, fmt.Sprintf("review_pr: the verdict %q is none of approve, request_changes and "+
			"comment.", in.Verdict)
	}
	if strings.TrimSpace(in.Text) == "" {
		return reviewPRInput{}, "review_pr: the text is empty; the review needs a text."
	}
	var problems []string
	for i, c := range in.Comments {
		place := fmt.Sprintf("comment %d (%s:%d)", i+1, c.Path, c.Line)
		switch {
		case c.Path == "":
			problems = append(problems, place+" has no path")
		case c.Line < 1:
			problems = append(problems, place+" has a line less than 1")
		case strings.TrimSpace(c.Text) == "":
			problems = append(problems, place+" has an empty text")
		}
	}
	if len(problems) > 0 {
		return reviewPRInput{}, "review_pr: " + strings.Join(problems, "; ") + ". Nothing was posted."
	}
	return in, ""
}

// decodeReviewPRArgs decodes args by their keys as sent: decoding into a struct would ignore unknown keys and match
// keys in another case.
func decodeReviewPRArgs(args json.RawMessage) (reviewPRInput, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(args, &fields); err != nil {
		return reviewPRInput{}, err
	}
	var in reviewPRInput
	for key, value := range fields {
		var err error
		switch key {
		case "verdict":
			err = json.Unmarshal(value, &in.Verdict)
		case "text":
			err = json.Unmarshal(value, &in.Text)
		case "comments":
			if strings.TrimSpace(string(value)) == "null" {
				err = errors.New("it is null, not a list")
				break
			}
			var comments []json.RawMessage
			if err = json.Unmarshal(value, &comments); err != nil {
				break
			}
			for i, raw := range comments {
				c, cerr := decodeReviewPRComment(raw)
				if cerr != nil {
					err = fmt.Errorf("comment %d: %w", i+1, cerr)
					break
				}
				in.Comments = append(in.Comments, c)
			}
		default:
			return reviewPRInput{}, fmt.Errorf("it takes no property %q", key)
		}
		if err != nil {
			return reviewPRInput{}, fmt.Errorf("%s: %w", key, err)
		}
	}
	return in, nil
}

func decodeReviewPRComment(raw json.RawMessage) (reviewPRComment, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return reviewPRComment{}, err
	}
	if fields == nil {
		return reviewPRComment{}, errors.New("it is null")
	}
	var c reviewPRComment
	for key, value := range fields {
		var err error
		switch key {
		case "path":
			err = json.Unmarshal(value, &c.Path)
		case "line":
			err = json.Unmarshal(value, &c.Line)
		case "text":
			err = json.Unmarshal(value, &c.Text)
		default:
			return reviewPRComment{}, fmt.Errorf("it takes no property %q", key)
		}
		if err != nil {
			return reviewPRComment{}, fmt.Errorf("%s: %w", key, err)
		}
	}
	return c, nil
}

// outsideDiff names each comment of comments that is not on a new-side line of diff, the diff of commit read.
func outsideDiff(comments []reviewPRComment, diff, read string) []string {
	files := newSideLines(diff)
	var problems []string
	for i, c := range comments {
		lines, changed := files[c.Path]
		switch {
		case !changed:
			problems = append(problems, fmt.Sprintf("comment %d is on %s:%d, a file the diff of %s does not change",
				i+1, c.Path, c.Line, read))
		case !lines[c.Line]:
			problems = append(problems, fmt.Sprintf("comment %d is on %s:%d, not a line on the new side of the "+
				"diff of %s", i+1, c.Path, c.Line, read))
		}
	}
	return problems
}

func callReviewPR(ctx context.Context, s ToolSet, args json.RawMessage) (ToolResult, error) {
	in, refusal := reviewPRArgs(args)
	if refusal != "" {
		return refused(refusal), nil
	}
	event := reviewEvents[in.Verdict]
	if s.runner.Pulls == nil {
		return refused("review_pr cannot reach GitHub: no GitHub client is set up."), nil
	}
	poster, ok := s.poster()
	if !ok {
		return refused(fmt.Sprintf("review_pr cannot post as %s: no such identity is set up.", s.station.PostsAs)), nil
	}
	if s.identityUnchecked() {
		return refused(fmt.Sprintf("review_pr cannot post as %s yet: %s", s.station.PostsAs, uncheckedIdentities)), nil
	}
	number, _, err := s.runner.Store.PullRequest(ctx, s.run.ID)
	if err != nil {
		return ToolResult{}, err
	}
	if number == 0 {
		return refused("review_pr: the work item has no pull request yet."), nil
	}
	pr, err := s.runner.Pulls.PullRequest(ctx, s.run.Repo, number)
	if err != nil {
		return refused("review_pr could not reach GitHub: " + worktree.FirstLine(err.Error(), err)), nil
	}
	if pr.Merged {
		return refused(fmt.Sprintf("review_pr: pull request #%d is merged.", number)), nil
	}
	if pr.State != "open" {
		return refused(fmt.Sprintf("review_pr: pull request #%d is closed.", number)), nil
	}
	if pr.HeadSHA == "" {
		return refused(fmt.Sprintf("review_pr: GitHub named no head commit for pull request #%d; call review_pr "+
			"again.", number)), nil
	}
	read, unread, err := s.readHeadIs(ctx, number, pr.HeadSHA)
	if err != nil {
		return ToolResult{}, err
	}
	if unread != "" {
		return refused("review_pr: " + unread + ", then review_pr again."), nil
	}
	unlock := s.runner.lockRef(fmt.Sprintf("review_pr %d", s.run.ID))
	defer unlock()
	ref := workitem.Ref(s.run.Letter, s.run.Number)
	marker, err := github.CommentMarker("review", ref)
	if err != nil {
		return ToolResult{}, fmt.Errorf("review PR #%d of run %d: %w", number, s.run.ID, err)
	}
	// The run's line tells its own review apart on GitHub from another run's on the same commit by the same login.
	signature := fmt.Sprintf("<!-- schematicx run=%d -->\n%s", s.run.ID, marker)
	login := s.posterLogin(ctx)
	first, stored, err := s.runner.Store.RunReview(ctx, s.run.ID, read)
	if err != nil {
		return ToolResult{}, err
	}
	if stored && first.ReviewID == 0 {
		landed, refusal := s.landedReview(ctx, number, read, first.Login, signature)
		if refusal != "" {
			return refused(refusal), nil
		}
		if landed != nil {
			first.ReviewID, first.URL = landed.ID, landed.URL
			text := strings.TrimSpace(strings.TrimSuffix(strings.TrimRight(landed.Body, " \t\r\n"), signature))
			if err := s.keepReview(ctx, number, ref, first, text); err != nil {
				return ToolResult{}, err
			}
		}
	}
	if stored && first.ReviewID != 0 {
		return ToolResult{Text: fmt.Sprintf("You already reviewed commit %s of pull request #%d (%s): %s; nothing "+
			"was posted. Call read_pr once the PR has a new commit to review that one.", read, number,
			first.Verdict, first.URL)}, nil
	}
	if len(in.Comments) > 0 {
		diff, err := s.runner.Pulls.CompareDiff(ctx, s.run.Repo, pr.BaseSHA, read)
		if err != nil {
			return refused("review_pr could not read the diff from GitHub: " + worktree.FirstLine(err.Error(), err)), nil
		}
		if problems := outsideDiff(in.Comments, diff, read); len(problems) > 0 {
			return refused("review_pr: " + strings.Join(problems, "; ") + ". Comments go on added or context " +
				"lines of the diff's new side; nothing was posted."), nil
		}
	}
	comments := make([]github.ReviewLineComment, 0, len(in.Comments))
	for _, c := range in.Comments {
		comments = append(comments, github.ReviewLineComment{Path: c.Path, Line: c.Line, Body: c.Text})
	}
	// A review GitHub may already hold must reach the store even when the agent's call is canceled meanwhile.
	ctx = context.WithoutCancel(ctx)
	review := PostedReview{
		Identity: s.station.PostsAs, Login: login, Verdict: in.Verdict, Commit: read, At: s.runner.now(),
	}
	// Stored before posting, so that a review GitHub created but whose answer was lost is found on the next call.
	if err := s.runner.Store.SaveRunReview(ctx, s.run.ID, review); err != nil {
		return ToolResult{}, err
	}
	created, err := poster.CreateReview(ctx, s.run.Repo, number, read, event, in.Text+"\n\n"+signature, comments)
	if err != nil {
		// A 4xx means GitHub created nothing; after any other failure the review may exist, and the next call looks.
		var status *github.StatusError
		if errors.As(err, &status) && status.Code < 500 {
			if err := s.runner.Store.DeleteRunReview(ctx, s.run.ID, read); err != nil {
				return ToolResult{}, err
			}
		}
		return refused("review_pr could not reach GitHub: " + worktree.FirstLine(err.Error(), err)), nil
	}
	review.ReviewID, review.URL = created.ID, created.URL
	if err := s.keepReview(ctx, number, ref, review, in.Text); err != nil {
		return ToolResult{}, err
	}
	return ToolResult{Text: fmt.Sprintf("Posted your review of pull request #%d on commit %s: %s", number, read,
		created.URL)}, nil
}

// landedReview is the review GitHub holds on commit of PR number by login whose body ends with signature, nil when
// there is none, or why GitHub's reviews could not be read. It finds a review whose posting answered no id.
func (s ToolSet) landedReview(ctx context.Context, number int, commit, login, signature string) (*github.Review,
	string,
) {
	reviews, err := s.runner.Pulls.Reviews(ctx, s.run.Repo, number)
	if err != nil {
		return nil, "review_pr could not check whether your last review reached GitHub: " + worktree.FirstLine(err.Error(), err) +
			"; call review_pr again."
	}
	for _, r := range reviews {
		if r.CommitID == commit && login != "" && strings.EqualFold(r.Author, login) &&
			strings.HasSuffix(strings.TrimRight(r.Body, " \t\r\n"), signature) {
			return &r, ""
		}
	}
	return nil, ""
}

// keepReview stores review, which GitHub holds, as the run's, and records text as posted on PR number of ref.
func (s ToolSet) keepReview(ctx context.Context, number int, ref string, review PostedReview, text string) error {
	entry, err := NewEntry(KindComment, CommentData{PR: number, Text: text, At: formatTime(review.At)}, review.At)
	if err != nil {
		return fmt.Errorf("record review of PR #%d of run %d: %w", number, s.run.ID, err)
	}
	// One change, so that a failure leaves the review unrecorded and the next call finds it on GitHub and records it.
	unlock := s.runner.lockRef(ref)
	defer unlock()
	seq, err := s.runner.Store.KeepRunReview(ctx, s.run.ID, review, entry)
	if err != nil {
		return fmt.Errorf("record review of PR #%d of run %d: %w", number, s.run.ID, err)
	}
	entry.Seq = seq
	s.runner.Events.Publish(Event{WorkItem: ref, Seq: seq, Entry: &entry, Agent: stationRunAgent(s.run)})
	return nil
}

// posterLogin is the login the run posts as: the posts_as identity's, else the token's; "" while it is unknown.
func (s ToolSet) posterLogin(ctx context.Context) string {
	if s.station.PostsAs != "" {
		if identity, ok := s.runner.Posters[s.station.PostsAs]; ok {
			return identity.IdentityLogin(ctx)
		}
		return ""
	}
	if s.runner.Trust == nil {
		return ""
	}
	return s.runner.Trust.TokenLogin()
}
