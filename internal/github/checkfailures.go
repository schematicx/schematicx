package github

import (
	"bufio"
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
	// CutBefore and CutAfter are how many lines of the whole log were left out before and after Log.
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
	// RunsUnreadable says why the check runs after those in Checks could not be read, "" when every page was.
	RunsUnreadable string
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
	// maxLogLineBytes bounds the gateway's memory: of a longer log line only its first maxLogLineBytes are kept.
	maxLogLineBytes = 4 * MaxExcerptChars
)

const (
	rateLimitSpentReason = "GitHub's rate limit is spent"
	rateLimitSpent       = "not read: " + rateLimitSpentReason
)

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
// or GitHub's rate limit is spent, is a check whose LogUnreadable says why. Once the rate limit is spent, nothing more
// is asked: the later pages of runs and the statuses are the list's RunsUnreadable and StatusesUnreadable, as they
// are after any other failure to read them. Only ctx ending or the first page of runs failing fails the whole read. A
// 403 on the list of runs is a *PermissionError; on the list of statuses it is the list's StatusesUnreadable.
func (c *Client) FailedChecks(ctx context.Context, repo, sha string) (FailedCheckList, error) {
	var failures []CheckFailure
	jobsRead, limited := 0, false
	next := c.base() + "/repos/" + repo + "/commits/" + sha + "/check-runs?per_page=100"
	for first := true; next != ""; first = false {
		var page failedRunsWire
		link, err := c.get(ctx, next, &page)
		switch {
		case err == nil:
		case !first && ctx.Err() == nil:
			reason := unreadableReason(err)
			return FailedCheckList{Checks: failures, RunsUnreadable: reason, StatusesUnreadable: reason}, nil
		default:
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
		if limited {
			list := FailedCheckList{Checks: failures, StatusesUnreadable: rateLimitSpentReason}
			if next != "" {
				list.RunsUnreadable = rateLimitSpentReason
			}
			return list, nil
		}
	}
	next = c.base() + "/repos/" + repo + "/commits/" + sha + "/status?per_page=100"
	for next != "" {
		var page failedStatusesWire
		link, err := c.get(ctx, next, &page)
		if err != nil {
			if ctx.Err() != nil {
				return FailedCheckList{}, fmt.Errorf("read commit statuses of %s in %s: %w", sha, repo, err)
			}
			var permission *PermissionError
			reason := unreadableReason(err)
			if errors.As(NeedsPermission(err, PermissionCommitStatuses), &permission) {
				reason = "the token needs the " + PermissionCommitStatuses + " permission"
			}
			return FailedCheckList{Checks: failures, StatusesUnreadable: reason}, nil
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

// unreadableReason says why a list could not be read when err, a failure other than ctx ending, stopped it.
func unreadableReason(err error) string {
	var rateLimit *RateLimitError
	if errors.As(err, &rateLimit) {
		return rateLimitSpentReason
	}
	return "they could not be read"
}

// readJob sets failure's step and log from GitHub Actions job id, whose id is its check run's. A refusal of the job, or
// a refusal or break-off of its log other than a rate limit or ctx ending, sets LogUnreadable; any other failure is the
// error. The log is read line by line, keeping only what its excerpt can show.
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
	var scan logScan
	_, err := c.getRawOffHost(context.WithValue(ctx, logScanKey{}, &scan), jobURL+"/logs", "application/vnd.github+json")
	if err != nil {
		return unreadableLogOffHost(ctx, err, failure)
	}
	excerpt := scan.excerpt()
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
	return excerptOf(lines)
}

// excerptOf is ExcerptLog of lines, which are without their timestamps.
func excerptOf(lines []string) LogExcerpt {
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
		if isErrorLine(line) {
			return i
		}
	}
	return -1
}

func isErrorLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	for _, marker := range errorMarkers {
		if strings.Contains(line, marker) {
			return true
		}
	}
	for _, prefix := range errorPrefixes {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	return false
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

// logScanKey marks a context under which an answer's body is read into the *logScan the key holds, not kept whole.
type logScanKey struct{}

// logScan holds, of a log read line by line, the window of lines its excerpt can show: lines, which follow the first
// before lines, of total lines. Before the first error line it keeps the last lines that lastLines would keep; after
// that error line, the lines that ExcerptLog could show; after an exit code error, none.
type logScan struct {
	lines         []string
	before, total int
	chars         int
	errorAt       int
	done          bool
}

// read reads r's lines without their timestamps, each cut to maxLogLineBytes and then passed through clean.
func (s *logScan) read(r io.Reader, clean func(string) string) error {
	br := bufio.NewReaderSize(r, 64<<10)
	s.errorAt = -1
	for {
		line, err := readLogLine(br)
		if len(line) > 0 || err == nil {
			s.add(clean(actionsTimestamp.ReplaceAllString(strings.TrimSuffix(line, "\r"), "")))
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (s *logScan) add(line string) {
	s.total++
	switch {
	case s.done:
		return
	case s.errorAt >= 0:
		s.keep(line)
		s.done = len(s.lines)-s.errorAt > MaxExcerptLines || len(s.lines)-s.errorAt > 2 && s.chars > MaxExcerptChars
		return
	case isErrorLine(line) && strings.Contains(line, exitCodeError):
		s.keep(line)
		s.trimStart()
		s.done = true
		return
	case isErrorLine(line):
		for len(s.lines) > linesBeforeError {
			s.drop()
		}
		s.chars = 0
		s.errorAt = len(s.lines)
		s.lines = append(s.lines, line)
		return
	}
	s.keep(line)
	s.trimStart()
}

// keep appends line, counting the characters of the lines kept after the error line, or of all before there is one.
func (s *logScan) keep(line string) {
	s.lines = append(s.lines, line)
	s.chars += utf8.RuneCountInString(line) + 1
}

// trimStart drops the first lines that lastLines would leave out of an excerpt ending at the last line.
func (s *logScan) trimStart() {
	for len(s.lines) > MaxExcerptLines || len(s.lines) > 2 && s.chars-1 > MaxExcerptChars {
		s.drop()
	}
}

func (s *logScan) drop() {
	s.chars -= utf8.RuneCountInString(s.lines[0]) + 1
	s.lines = s.lines[1:]
	s.before++
}

// excerpt is ExcerptLog of the whole log, counting the lines left out of all of it.
func (s *logScan) excerpt() LogExcerpt {
	if len(s.lines) == 0 {
		return LogExcerpt{}
	}
	excerpt := excerptOf(s.lines)
	excerpt.CutBefore += s.before
	excerpt.CutAfter += s.total - s.before - len(s.lines)
	return excerpt
}

// readLogLine reads br's next line without its newline. Of a line over maxLogLineBytes it keeps the first ones, less a
// word cut through, so no part of a token is kept, and says on the line how many bytes it left out.
func readLogLine(br *bufio.Reader) (string, error) {
	var line []byte
	cut := 0
	for {
		chunk, err := br.ReadSlice('\n')
		chunk = bytes.TrimSuffix(chunk, []byte("\n"))
		keep := min(len(chunk), max(0, maxLogLineBytes-len(line)))
		line = append(line, chunk[:keep]...)
		cut += len(chunk) - keep
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if cut > 0 {
			whole := bytes.LastIndexFunc(line, func(r rune) bool { return !isWordRune(r) })
			if whole >= 0 {
				_, size := utf8.DecodeRune(line[whole:])
				whole += size
			} else {
				whole = 0
			}
			cut += len(line) - whole
			line = fmt.Appendf(line[:whole], "… (%d bytes of the line cut)", cut)
		}
		return string(line), err
	}
}

func isWordRune(r rune) bool {
	return r == '_' || r == utf8.RuneError || r == '-' || '0' <= r && r <= '9' || 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z'
}
