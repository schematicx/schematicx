package github

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// CheckFailure is a failed check on a commit with what GitHub tells of why it failed.
type CheckFailure struct {
	Name string
	// URL is the check's page on GitHub, "" when it names none.
	URL string
	// Step is the first failed step of a GitHub Actions job, "" when there is none or it is unknown.
	Step string
	// Log is the part of a GitHub Actions job's log around its first error, "" when it has no log or it was not read.
	Log string
	// CutBefore and CutAfter are how many lines of the log were left out before and after Log.
	CutBefore int
	CutAfter  int
	// Summary is a check run's output title and summary, or a commit status's description, cut to MaxExcerptChars.
	Summary string
	// LogUnreadable says why a GitHub Actions job's log could not be read, "" when it was or the check has none.
	LogUnreadable string
}

// FailedCheckList is the failed checks of a commit, and why its commit statuses could not be read.
type FailedCheckList struct {
	Checks []CheckFailure
	// StatusesUnreadable says why the commit statuses could not be read, "" when they were.
	StatusesUnreadable string
}

// PermissionError is GitHub refusing a read with a 403 that is not a rate limit: the token lacks Permission.
type PermissionError struct {
	Permission string
	Err        error
}

func (e *PermissionError) Error() string {
	return fmt.Sprintf("the token needs the %s permission: %v", e.Permission, e.Err)
}

func (e *PermissionError) Unwrap() error { return e.Err }

// NeedsPermission answers err as a *PermissionError naming permission when it is GitHub's 403 that is not a rate
// limit, and err itself otherwise.
func NeedsPermission(err error, permission string) error {
	var limited *RateLimitError
	var status *StatusError
	if err == nil || errors.As(err, &limited) || !errors.As(err, &status) || status.Code != http.StatusForbidden {
		return err
	}
	return &PermissionError{Permission: permission, Err: err}
}

// The permissions FailedChecks needs, as a fine-grained token or GitHub App names them.
const (
	PermissionChecks         = "Checks: read"
	PermissionCommitStatuses = "Commit statuses: read"
	PermissionActions        = "Actions: read"
)

// MaxExcerptLines and MaxExcerptChars cap what FailedChecks keeps of each check's log or summary.
const (
	MaxExcerptLines = 200
	MaxExcerptChars = 16000
	// linesBeforeError is how many lines before a log's first error its excerpt keeps.
	linesBeforeError = 5
	// MaxLogReads is how many GitHub Actions jobs' steps and logs FailedChecks reads; the later ones are only named.
	MaxLogReads = 5
	// logEndBytes bounds the gateway's memory: of a longer log only its first and last logEndBytes are read.
	logEndBytes = 4 << 20
)

const rateLimitSpent = "not read: GitHub's rate limit is spent"

type failedRunsWire struct {
	CheckRuns []struct {
		ID         int64  `json:"id"`
		Name       string `json:"name"`
		HeadSHA    string `json:"head_sha"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
		DetailsURL string `json:"details_url"`
		App        struct {
			Slug string `json:"slug"`
		} `json:"app"`
		Output struct {
			Title   string `json:"title"`
			Summary string `json:"summary"`
		} `json:"output"`
	} `json:"check_runs"`
}

type failedStatusesWire struct {
	Statuses []struct {
		Context     string `json:"context"`
		State       string `json:"state"`
		Description string `json:"description"`
		TargetURL   string `json:"target_url"`
	} `json:"statuses"`
}

type jobWire struct {
	Steps []struct {
		Name       string `json:"name"`
		Conclusion string `json:"conclusion"`
	} `json:"steps"`
}

// FailedChecks returns the failed check runs of commit sha in repo (owner/repo) and then its failed commit statuses,
// following GitHub's pages. A run of another commit is left out. A GitHub Actions run carries its failed step and an
// excerpt of its log, any other its output. A job or log that cannot be read, or is not read because MaxLogReads were
// or GitHub's rate limit is spent, is a check whose LogUnreadable says why; only ctx ending fails the whole read.
// A 403 on the list of runs is a *PermissionError; on the list of statuses it is the list's StatusesUnreadable.
func (c *Client) FailedChecks(ctx context.Context, repo, sha string) (FailedCheckList, error) {
	var failures []CheckFailure
	jobsRead, limited := 0, false
	next := c.base() + "/repos/" + repo + "/commits/" + sha + "/check-runs?per_page=100"
	for next != "" {
		var page failedRunsWire
		link, err := c.get(ctx, next, &page)
		if err != nil {
			return FailedCheckList{}, fmt.Errorf("read check runs of %s in %s: %w", sha, repo, NeedsPermission(err, PermissionChecks))
		}
		for _, run := range page.CheckRuns {
			if run.Status != "completed" || passedConclusions[run.Conclusion] || run.HeadSHA != sha {
				continue
			}
			failure := CheckFailure{
				Name: run.Name, URL: run.DetailsURL, Summary: cutChars(joinNonEmpty(run.Output.Title, run.Output.Summary)),
			}
			if run.App.Slug == "github-actions" {
				switch {
				case limited:
					failure.LogUnreadable = rateLimitSpent
				case jobsRead == MaxLogReads:
					failure.LogUnreadable = fmt.Sprintf("not read: only the logs of the first %d failed jobs are read", MaxLogReads)
				default:
					jobsRead++
					var rateLimit *RateLimitError
					err := c.readJob(ctx, repo, run.ID, &failure)
					switch {
					case err == nil:
					case ctx.Err() != nil:
						return FailedCheckList{}, fmt.Errorf("read job of check %s of %s in %s: %w", run.Name, sha, repo, err)
					case errors.As(err, &rateLimit):
						limited = true
						failure.LogUnreadable = rateLimitSpent
					default:
						failure.LogUnreadable = "the log could not be read"
					}
				}
			}
			failures = append(failures, failure)
		}
		next = nextLink(link)
	}
	next = c.base() + "/repos/" + repo + "/commits/" + sha + "/status?per_page=100"
	for next != "" {
		var page failedStatusesWire
		link, err := c.get(ctx, next, &page)
		if err != nil {
			var permission *PermissionError
			if errors.As(NeedsPermission(err, PermissionCommitStatuses), &permission) {
				return FailedCheckList{
					Checks: failures, StatusesUnreadable: "the token needs the " + PermissionCommitStatuses + " permission",
				}, nil
			}
			return FailedCheckList{}, fmt.Errorf("read commit statuses of %s in %s: %w", sha, repo, err)
		}
		for _, status := range page.Statuses {
			if status.State == "failure" || status.State == "error" {
				failures = append(failures, CheckFailure{
					Name: status.Context, URL: status.TargetURL, Summary: cutChars(status.Description),
				})
			}
		}
		next = nextLink(link)
	}
	return FailedCheckList{Checks: failures}, nil
}

// readJob sets failure's step and log from GitHub Actions job id, whose id is its check run's. A refusal of the job, or
// a refusal or break-off of its log other than a rate limit or ctx ending, sets LogUnreadable; any other failure is the
// error. Of a log over 2*logEndBytes, only its first and last logEndBytes are read.
func (c *Client) readJob(ctx context.Context, repo string, id int64, failure *CheckFailure) error {
	jobURL := c.base() + "/repos/" + repo + "/actions/jobs/" + strconv.FormatInt(id, 10)
	var job jobWire
	if _, err := c.get(ctx, jobURL, &job); err != nil {
		return unreadableLog(err, failure)
	}
	for _, step := range job.Steps {
		if step.Conclusion == "failure" {
			failure.Step = step.Name
			break
		}
	}
	log, err := c.getRawOffHost(context.WithValue(ctx, bodyEndsKey{}, logEndBytes), jobURL+"/logs",
		"application/vnd.github+json")
	if err != nil {
		return unreadableLogOffHost(ctx, err, failure)
	}
	excerpt := ExcerptLog(log)
	failure.Log, failure.CutBefore, failure.CutAfter = excerpt.Text, excerpt.CutBefore, excerpt.CutAfter
	return nil
}

// unreadableLog sets failure's LogUnreadable when err is GitHub's refusal that is not a rate limit, and answers err
// otherwise.
func unreadableLog(err error, failure *CheckFailure) error {
	var permission *PermissionError
	var limited *RateLimitError
	var status *StatusError
	switch {
	case errors.As(NeedsPermission(err, PermissionActions), &permission):
		failure.LogUnreadable = "needs the " + PermissionActions + " permission"
	case errors.As(err, &limited) || !errors.As(err, &status):
		return err
	default:
		failure.LogUnreadable = "GitHub answered " + status.Status
	}
	return nil
}

// unreadableLogOffHost is unreadableLog for the log's read, which may fail at the host GitHub redirects to. That
// host's failure is no missing permission, since the job was just read with it, and its error is left out of
// LogUnreadable, since it may hold the signed URL.
func unreadableLogOffHost(ctx context.Context, err error, failure *CheckFailure) error {
	var limited *RateLimitError
	var status *StatusError
	switch {
	case errors.As(err, &limited) || ctx.Err() != nil:
		return err
	case errors.As(err, &status) && status.Redirected:
		failure.LogUnreadable = "the log's host answered " + status.Status + "; the gateway must reach it"
	case errors.As(err, &status):
		return unreadableLog(err, failure)
	default:
		failure.LogUnreadable = "the log could not be read"
	}
	return nil
}

type offHostKey struct{}

// getRawOffHost is getRaw for a URL GitHub answers with a redirect to another host, such as a signed download URL: the
// redirect is followed without the token, which only GitHub's API may get.
func (c *Client) getRawOffHost(ctx context.Context, getURL, accept string) (string, error) {
	return c.getRaw(context.WithValue(ctx, offHostKey{}, true), getURL, accept)
}

// withoutTokenOnRedirect is hc sending no Authorization header after any redirect. Go keeps the header on a redirect to
// the same host name on another port, so its own rule is not enough.
func withoutTokenOnRedirect(hc *http.Client) *http.Client {
	copied := *hc
	check := hc.CheckRedirect
	copied.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		req.Header.Del("Authorization")
		if check != nil {
			return check(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &copied
}

// LogExcerpt is the part of a log an excerpt keeps, and how many lines it left out before and after it.
type LogExcerpt struct {
	Text      string
	CutBefore int
	CutAfter  int
}

var (
	actionsTimestamp = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z `)
	errorMarkers     = []string{"--- FAIL", "##[error]", "Error:"}
	errorPrefixes    = []string{"panic:", "FAIL\t"}
)

// exitCodeError is the error line Actions adds when a step's command fails. A tool that marks no line of its own as an
// error, such as a linter, has it as the first error line, after the lines that say what failed.
const exitCodeError = "##[error]Process completed with exit code"

// ExcerptLog answers the part of a GitHub Actions log around its first error line, without the lines' timestamps:
// linesBeforeError lines before it and what follows, at most MaxExcerptLines lines and MaxExcerptChars characters.
// Over the character cap it cuts the end down to the line after the error, then the lines before the error, then
// keeps what fits of the end again. A log whose first error line is Actions' exit code answers the lines up to it, and
// one with no error line its last lines.
func ExcerptLog(log string) LogExcerpt {
	log = strings.TrimSuffix(strings.ReplaceAll(log, "\r\n", "\n"), "\n")
	if log == "" {
		return LogExcerpt{}
	}
	lines := strings.Split(log, "\n")
	for i, line := range lines {
		lines[i] = actionsTimestamp.ReplaceAllString(line, "")
	}
	first := firstErrorLine(lines)
	if first < 0 {
		return lastLines(lines, len(lines))
	}
	if strings.Contains(lines[first], exitCodeError) {
		return lastLines(lines, first+1)
	}
	lines[first] = aroundMarker(lines[first])
	start := max(0, first-linesBeforeError)
	end := min(len(lines), start+MaxExcerptLines)
	for end > min(first+2, end) && charsOf(lines[start:end]) > MaxExcerptChars {
		end--
	}
	for start < first && charsOf(lines[start:end]) > MaxExcerptChars {
		start++
	}
	for end < min(len(lines), start+MaxExcerptLines) && charsOf(lines[start:end+1]) <= MaxExcerptChars {
		end++
	}
	return LogExcerpt{
		Text: cutChars(strings.Join(lines[start:end], "\n")), CutBefore: start, CutAfter: len(lines) - end,
	}
}

// lastLines is the excerpt of lines that ends at end, keeping as many lines before it as the caps allow.
func lastLines(lines []string, end int) LogExcerpt {
	start := max(0, end-MaxExcerptLines)
	for start < max(0, end-2) && charsOf(lines[start:end]) > MaxExcerptChars {
		start++
	}
	return LogExcerpt{
		Text: cutCharsFromEnd(strings.Join(lines[start:end], "\n")), CutBefore: start, CutAfter: len(lines) - end,
	}
}

// aroundMarker is an error line cut to at most half of MaxExcerptChars from its error marker on, so that the line after
// it fits too, saying on the line how many characters it cut on each side.
func aroundMarker(line string) string {
	runes := []rune(line)
	keep := MaxExcerptChars / 2
	if len(runes) <= keep {
		return line
	}
	at := len(line)
	for _, marker := range errorMarkers {
		if i := strings.Index(line, marker); i >= 0 {
			at = min(at, i)
		}
	}
	if at == len(line) {
		at = 0
	}
	start := min(utf8.RuneCountInString(line[:at]), len(runes)-keep)
	cut := string(runes[start : start+keep])
	if start > 0 {
		cut = fmt.Sprintf("(%d characters cut) …", start) + cut
	}
	if after := len(runes) - start - keep; after > 0 {
		cut += fmt.Sprintf("… (%d characters cut)", after)
	}
	return cut
}

func firstErrorLine(lines []string) int {
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		for _, marker := range errorMarkers {
			if strings.Contains(line, marker) {
				return i
			}
		}
		for _, prefix := range errorPrefixes {
			if strings.HasPrefix(trimmed, prefix) {
				return i
			}
		}
	}
	return -1
}

// charsOf is how many characters lines take joined by newlines.
func charsOf(lines []string) int {
	n := len(lines) - 1
	for _, line := range lines {
		n += utf8.RuneCountInString(line)
	}
	return n
}

// cutChars answers text's first MaxExcerptChars characters, and a last line saying how many it left out.
func cutChars(text string) string {
	runes := []rune(text)
	if len(runes) <= MaxExcerptChars {
		return text
	}
	return string(runes[:MaxExcerptChars]) + fmt.Sprintf("\n… (%d characters cut)", len(runes)-MaxExcerptChars)
}

// cutCharsFromEnd answers text's last MaxExcerptChars characters, and a first line saying how many it left out.
func cutCharsFromEnd(text string) string {
	runes := []rune(text)
	if len(runes) <= MaxExcerptChars {
		return text
	}
	return fmt.Sprintf("(%d characters cut) …\n", len(runes)-MaxExcerptChars) + string(runes[len(runes)-MaxExcerptChars:])
}

func joinNonEmpty(parts ...string) string {
	var kept []string
	for _, part := range parts {
		if strings.TrimSpace(part) != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "\n\n")
}

// bodyEndsKey marks a context under which an answer's body over twice the key's value is read as readEnds reads it.
type bodyEndsKey struct{}

// readEnds reads r whole but keeps only its first and last n bytes, less the lines cut through, with a line between
// them saying how many bytes it left out. A line cut through is left out whole, so no part of a token on it is kept.
func readEnds(r io.Reader, n int) ([]byte, error) {
	head, err := io.ReadAll(io.LimitReader(r, int64(n)))
	if err != nil || len(head) < n {
		return head, err
	}
	tail := make([]byte, 0, 2*n)
	buf := make([]byte, 32<<10)
	cut := 0
	for {
		got, err := r.Read(buf)
		tail = append(tail, buf[:got]...)
		if len(tail) > 2*n {
			drop := len(tail) - n
			cut += drop
			tail = append(tail[:0], tail[drop:]...)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if len(tail) > n {
		cut += len(tail) - n
		tail = tail[len(tail)-n:]
	}
	if cut == 0 {
		return append(head, tail...), nil
	}
	lastNewline := bytes.LastIndexByte(head, '\n')
	cut += len(head) - lastNewline - 1
	head = head[:lastNewline+1]
	if firstNewline := bytes.IndexByte(tail, '\n'); firstNewline >= 0 {
		cut += firstNewline + 1
		tail = tail[firstNewline+1:]
	} else {
		cut += len(tail)
		tail = nil
	}
	return append(fmt.Appendf(head, "… (%d bytes of the log cut) …\n", cut), tail...), nil
}
