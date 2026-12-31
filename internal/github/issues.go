package github

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultBaseURL is GitHub's REST API.
const DefaultBaseURL = "https://api.github.com"

// Issue is an open issue, or a pull request when PullRequest is true, as GitHub's issues list gives it.
type Issue struct {
	// ID is GitHub's own id of the issue, unlike Number unique across repositories; 0 when not read.
	ID          int64
	Number      int
	Title       string
	Body        string
	State       string
	Author      string
	CreatedAt   time.Time
	Labels      []string
	PullRequest bool
}

// Client reads GitHub's REST API.
type Client struct {
	// BaseURL is the API's root; empty means DefaultBaseURL.
	BaseURL string
	// HTTP sends the requests; nil means http.DefaultClient.
	HTTP *http.Client
	// Tokens is asked before every request.
	Tokens TokenSource
	// Identity, when set, is the config.yaml identity the client sends as. The login of each new token is then read
	// before anything else is sent with it, the first token too. The first login read is the identity's until the
	// factory restarts: a token of another login is never sent, as each of an identity's posts must be its own.
	Identity string

	// loginSlot lets one Login read at a time, made on first use under cacheMu; cacheMu guards the kept login, which
	// a 401 on any call drops.
	loginSlot       chan struct{}
	cacheMu         sync.Mutex
	loginRead       bool
	login           string
	loginErr        error
	loginGeneration uint64
	// loginToken is the SHA-256 of the token the last kept login was read with; zero before the first.
	loginToken [sha256.Size]byte
	// identityLogin is the first login read for Identity, "" before one is read.
	identityLogin string
}

type issueWire struct {
	ID        int64     `json:"id"`
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
	User      struct {
		Login string `json:"login"`
	} `json:"user"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
	PullRequest json.RawMessage `json:"pull_request"`
}

// ListOpenIssues returns every open issue and pull request in repo (owner/repo) carrying label, following each page.
func (c *Client) ListOpenIssues(ctx context.Context, repo, label string) ([]Issue, error) {
	query := url.Values{"state": {"open"}, "labels": {label}, "per_page": {"100"}}
	next := c.base() + "/repos/" + repo + "/issues?" + query.Encode()
	var issues []Issue
	for next != "" {
		page, link, err := c.getPage(ctx, next)
		if err != nil {
			return nil, fmt.Errorf("list open issues of %s labelled %s: %w", repo, label, err)
		}
		issues = append(issues, page...)
		next = nextLink(link)
	}
	return issues, nil
}

// ListIssues returns up to limit issues of repo (owner/repo) in state (open, closed or all; "" means open), newest
// first, carrying label when it is not "", leaving pull requests out.
func (c *Client) ListIssues(ctx context.Context, repo, state, label string, limit int) ([]Issue, error) {
	if state == "" {
		state = "open"
	}
	query := url.Values{
		"state": {state}, "sort": {"created"}, "direction": {"desc"}, "per_page": {strconv.Itoa(min(max(limit, 1), 100))},
	}
	if label != "" {
		query.Set("labels", label)
	}
	next := c.base() + "/repos/" + repo + "/issues?" + query.Encode()
	var issues []Issue
	for next != "" && len(issues) < limit {
		page, link, err := c.getPage(ctx, next)
		if err != nil {
			return nil, fmt.Errorf("list %s issues of %s: %w", state, repo, err)
		}
		for _, issue := range page {
			if !issue.PullRequest && len(issues) < limit {
				issues = append(issues, issue)
			}
		}
		next = nextLink(link)
	}
	return issues, nil
}

// EntryPage is one page of a repo's issues and pull requests.
type EntryPage struct {
	Entries []Issue
	// More says GitHub has another page after this one.
	More bool
}

// NewestEntries returns page (from 1) of the issues and pull requests of repo (owner/repo), open and closed, 100 to a
// page, newest first.
func (c *Client) NewestEntries(ctx context.Context, repo string, page int) (EntryPage, error) {
	query := url.Values{
		"state": {"all"}, "sort": {"created"}, "direction": {"desc"}, "per_page": {"100"}, "page": {strconv.Itoa(page)},
	}
	entries, link, err := c.getPage(ctx, c.base()+"/repos/"+repo+"/issues?"+query.Encode())
	if err != nil {
		return EntryPage{}, fmt.Errorf("list page %d of the newest issues of %s: %w", page, repo, err)
	}
	return EntryPage{Entries: entries, More: nextLink(link) != ""}, nil
}

// Issue returns issue number of repo (owner/repo) as GitHub has it now.
func (c *Client) Issue(ctx context.Context, repo string, number int) (Issue, error) {
	var wire issueWire
	if _, err := c.get(ctx, c.base()+"/repos/"+repo+"/issues/"+strconv.Itoa(number), &wire); err != nil {
		return Issue{}, fmt.Errorf("read issue %s#%d: %w", repo, number, err)
	}
	return wire.issue(), nil
}

func (c *Client) base() string {
	if c.BaseURL == "" {
		return DefaultBaseURL
	}
	return strings.TrimSuffix(c.BaseURL, "/")
}

// UnauthorizedError is GitHub answering 401: it refused the token, which came from Source (SourceGH, the
// name of an environment variable, or "" when the token source does not say).
type UnauthorizedError struct {
	Source string
	Detail string
}

func (e *UnauthorizedError) Error() string {
	from := ""
	switch e.Source {
	case "":
	case SourceGH:
		from = " from gh auth token"
	default:
		from = " from " + e.Source
	}
	return fmt.Sprintf("GitHub refused the token%s: 401 Unauthorized: %s", from, e.Detail)
}

// StatusError is GitHub answering a status other than 200, 201, 204 or 401 to a Method request for Path. Detail is
// the start of GitHub's answer; Messages is JSON of only its message and its errors' messages, decoded from the
// whole answer, with no form of the token, or "" when it holds neither.
type StatusError struct {
	Method   string
	Path     string
	Code     int
	Status   string
	Detail   string
	Messages string
	// Redirected says the answer came from another host than the request was sent to, after a redirect.
	Redirected bool
}

func orGET(method string) string {
	if method == "" {
		return http.MethodGet
	}
	return method
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s %s: %s: %s", orGET(e.Method), e.Path, e.Status, e.Detail)
}

// RateLimitError is GitHub answering that the token's rate limit is spent: a 429, or a 403 with no requests left or a
// Retry-After header. Wait is how long GitHub asks to wait, 0 when it does not say; Status is the refusal itself.
type RateLimitError struct {
	Wait   time.Duration
	Status *StatusError
}

func (e *RateLimitError) Error() string {
	refusal := "GitHub's rate limit is spent"
	if e.Status != nil {
		refusal = e.Status.Error()
	}
	return fmt.Sprintf("%s (rate limit: wait %s)", refusal, e.Wait)
}

func (e *RateLimitError) Unwrap() error {
	if e.Status == nil {
		return nil
	}
	return e.Status
}

func isRateLimited(resp *http.Response) bool {
	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		return true
	case http.StatusForbidden:
		return resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != ""
	}
	return false
}

// rateLimitWait is Retry-After's seconds, else the time until X-RateLimit-Reset's Unix second, else 0.
func rateLimitWait(header http.Header) time.Duration {
	if seconds, err := strconv.ParseInt(strings.TrimSpace(header.Get("Retry-After")), 10, 64); err == nil {
		return max(time.Duration(seconds)*time.Second, 0)
	}
	if reset, err := strconv.ParseInt(strings.TrimSpace(header.Get("X-RateLimit-Reset")), 10, 64); err == nil {
		return max(time.Until(time.Unix(reset, 0)), 0)
	}
	return 0
}

// BodyReadError is a response from GitHub that broke off before its body was read whole, such as a connection that
// closed mid-array; like a request that never reached GitHub, it means GitHub could not be read.
type BodyReadError struct {
	Method string
	Path   string
	Err    error
}

func (e *BodyReadError) Error() string {
	return fmt.Sprintf("read %s %s: %v", orGET(e.Method), e.Path, e.Err)
}

func (e *BodyReadError) Unwrap() error { return e.Err }

// DecodeError is a successful answer from GitHub whose whole body is not the JSON expected, wrapping the JSON syntax or
// type error; GitHub carried out the request, but what it answered is unknown.
type DecodeError struct {
	Method string
	Path   string
	Err    error
}

func (e *DecodeError) Error() string {
	return fmt.Sprintf("decode %s %s: %v", orGET(e.Method), e.Path, e.Err)
}

func (e *DecodeError) Unwrap() error { return e.Err }

func (c *Client) token(ctx context.Context) (token, source string, err error) {
	if s, ok := c.Tokens.(SourcedTokenSource); ok {
		return s.SourcedToken(ctx)
	}
	token, err = c.Tokens.Token(ctx)
	return token, "", err
}

// getPage returns one page of issues and its Link header, failing as get does.
func (c *Client) getPage(ctx context.Context, pageURL string) ([]Issue, string, error) {
	var wire []issueWire
	link, err := c.get(ctx, pageURL, &wire)
	if err != nil {
		return nil, "", err
	}
	issues := make([]Issue, 0, len(wire))
	for _, w := range wire {
		issues = append(issues, w.issue())
	}
	return issues, link, nil
}

func (w issueWire) issue() Issue {
	labels := make([]string, 0, len(w.Labels))
	for _, l := range w.Labels {
		labels = append(labels, l.Name)
	}
	return Issue{
		ID:          w.ID,
		Number:      w.Number,
		Title:       w.Title,
		Body:        w.Body,
		State:       w.State,
		Author:      w.User.Login,
		CreatedAt:   w.CreatedAt,
		Labels:      labels,
		PullRequest: len(w.PullRequest) > 0 && string(w.PullRequest) != "null",
	}
}

// get decodes the JSON GitHub answers at getURL into into and returns the Link header, failing as send does.
func (c *Client) get(ctx context.Context, getURL string, into any) (string, error) {
	return c.send(ctx, http.MethodGet, getURL, nil, into)
}

// send makes a method request to reqURL with body as JSON when it is not nil, decodes the answer into into when it is
// not nil, and returns the Link header. A 200, 201 or 204 succeeds. A 401 is an *UnauthorizedError, a spent rate limit
// a *RateLimitError wrapping a *StatusError, and any other status a *StatusError; a failure to reach GitHub stays the
// *url.Error the HTTP client gave. A body that breaks off or stalls past the client's timeout is a *BodyReadError; a
// whole body that is not the expected JSON is a *DecodeError.
func (c *Client) send(ctx context.Context, method, reqURL string, body, into any) (string, error) {
	var decode func(r io.Reader, path string) error
	if into != nil {
		decode = func(r io.Reader, path string) error {
			answer, err := io.ReadAll(r)
			if err == nil && len(bytes.TrimSpace(answer)) == 0 {
				err = io.EOF
			}
			if err != nil {
				return &BodyReadError{Method: method, Path: path, Err: err}
			}
			// Unmarshal, unlike a Decoder, refuses data after the value, as answerWithoutToken does.
			if err := json.Unmarshal(answer, into); err != nil {
				var syntax *json.SyntaxError
				var typeErr *json.UnmarshalTypeError
				if errors.As(err, &syntax) || errors.As(err, &typeErr) {
					return &DecodeError{Method: method, Path: path, Err: err}
				}
				return &BodyReadError{Method: method, Path: path, Err: err}
			}
			return nil
		}
	}
	return c.request(ctx, method, reqURL, "application/vnd.github+json", body, decode)
}

// getRaw returns the body GitHub answers at getURL asked for the media type accept, failing as send does.
func (c *Client) getRaw(ctx context.Context, getURL, accept string) (string, error) {
	var text string
	_, err := c.request(ctx, http.MethodGet, getURL, accept, nil, func(r io.Reader, path string) error {
		raw, err := io.ReadAll(r)
		if err != nil {
			return &BodyReadError{Method: http.MethodGet, Path: path, Err: err}
		}
		text = string(raw)
		return nil
	})
	return text, err
}

type exchangeTimeoutKey struct{}

// WithExchangeTimeout returns ctx under which each HTTP exchange a Client makes, its token, answer and body included,
// may take at most d. A read that follows pages, or reads more than one endpoint, gives each exchange its own d.
func WithExchangeTimeout(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, exchangeTimeoutKey{}, d)
}

// ExchangeTimeout returns the d of WithExchangeTimeout under ctx, and false when ctx has none.
func ExchangeTimeout(ctx context.Context) (time.Duration, bool) {
	d, ok := ctx.Value(exchangeTimeoutKey{}).(time.Duration)
	return d, ok
}

// request sends once more with a new token after a 401, forgetting each refused token; login reads share that retry.
func (c *Client) request(ctx context.Context, method, reqURL, accept string, body any,
	read func(r io.Reader, path string) error,
) (string, error) {
	var encoded []byte
	if body != nil {
		var err error
		if encoded, err = json.Marshal(body); err != nil {
			return "", fmt.Errorf("encode %s %s: %w", method, reqURL, err)
		}
	}
	retries, nested := ctx.Value(retryBudgetKey{}).(*int)
	if !nested {
		retries = new(int)
		*retries = 1
		ctx = context.WithValue(ctx, retryBudgetKey{}, retries)
	}
	forgetting, forgets := c.Tokens.(ForgettingTokenSource)
	for {
		link, sent, err := c.exchange(ctx, method, reqURL, accept, encoded, read)
		var unauthorized *UnauthorizedError
		if !forgets || !errors.As(err, &unauthorized) {
			return link, err
		}
		// Forgotten even when no retry is left, so the next call does not send a token GitHub refused.
		forgetting.Forget(sent)
		if *retries == 0 {
			return link, err
		}
		*retries--
	}
}

// exchange is one HTTP exchange of request, with encoded as the JSON body when it is not nil, and answers the token it
// sent. The token goes only into the Authorization header, which no error holds.
func (c *Client) exchange(ctx context.Context, method, reqURL, accept string, encoded []byte,
	read func(r io.Reader, path string) error,
) (link, token string, err error) {
	var path string
	var notSent bool
	defer func() {
		if err != nil {
			err = tokenFree(err, method, path, token)
		}
		if notSent {
			err = &NotSentError{Err: err}
		}
	}()
	if d, ok := ctx.Value(exchangeTimeoutKey{}).(time.Duration); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	token, source, err := c.token(ctx)
	if err != nil {
		return "", token, err
	}
	if sent, ok := ctx.Value(loginReadKey{}).(*[sha256.Size]byte); ok {
		*sent = sha256.Sum256([]byte(token))
	} else if token, source, err = c.readLoginOfNewToken(ctx, token, source); err != nil {
		return "", token, err
	}
	if urlHoldsToken(reqURL, token) {
		// The URL goes into errors and logs, and a next-page link GitHub sent may hold the token, even percent-encoded.
		return "", token, fmt.Errorf("%s: refused a request whose URL may hold the token", method)
	}
	var reqBody io.Reader
	if encoded != nil {
		reqBody = bytes.NewReader(encoded)
	}
	// Once a connection is had, a transport may have sent the whole request before it reports the write done (HTTP/2
	// flushes END_STREAM first), so only a failure before any connection is a request GitHub never got.
	var connected atomic.Bool
	traced := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	})
	req, err := http.NewRequestWithContext(traced, method, reqURL, reqBody)
	if err != nil {
		return "", token, err
	}
	path = req.URL.Path
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if encoded != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	if ctx.Value(offHostKey{}) != nil {
		httpClient = withoutTokenOnRedirect(httpClient)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		notSent = !connected.Load()
		return "", token, err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated, http.StatusNoContent:
	default:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, refusalBodyBytes))
		detail := refusalDetail(bytes.NewReader(body), token)
		if resp.StatusCode == http.StatusUnauthorized {
			c.forgetLogin()
			return "", token, &UnauthorizedError{Source: source, Detail: detail}
		}
		status := &StatusError{
			Method: method, Path: req.URL.Path, Code: resp.StatusCode, Status: withoutToken(resp.Status, token),
			Detail: detail, Messages: refusalMessages(body, token),
			Redirected: resp.Request != nil && resp.Request.URL.Host != req.URL.Host,
		}
		if isRateLimited(resp) {
			return "", token, &RateLimitError{Wait: rateLimitWait(resp.Header), Status: status}
		}
		return "", token, status
	}
	if read == nil || resp.StatusCode == http.StatusNoContent {
		return withoutToken(resp.Header.Get("Link"), token), token, nil
	}
	if scan, ok := ctx.Value(logScanKey{}).(*logScan); ok {
		if err := scan.read(resp.Body, func(line string) string { return withoutToken(line, token) }); err != nil {
			return "", token, &BodyReadError{Method: method, Path: req.URL.Path, Err: err}
		}
		return withoutToken(resp.Header.Get("Link"), token), token, nil
	}
	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", token, &BodyReadError{Method: method, Path: req.URL.Path, Err: err}
	}
	if err := read(bytes.NewReader(answerWithoutToken(answer, token)), req.URL.Path); err != nil {
		return "", token, err
	}
	return withoutToken(resp.Header.Get("Link"), token), token, nil
}

// NotSentError is a failure to reach GitHub before any connection to it was had, so GitHub did nothing of it.
type NotSentError struct {
	Err error
}

func (e *NotSentError) Error() string { return e.Err.Error() }

func (e *NotSentError) Unwrap() error { return e.Err }

// loginReadKey marks the context of a login read; its value is where the read's exchange puts the SHA-256 of the token
// it sent.
type loginReadKey struct{}

// retryBudgetKey holds, in the context of a request, how many more times a 401 may be answered by sending again.
type retryBudgetKey struct{}

// readLoginOfNewToken reads the login of an identity's token from GitHub when it is another token than the kept login
// was read with, before anything is sent with it: a token_command may give another account's token without any 401. It
// answers the token to send, the one whose login was read, which is a refetched one when GitHub refused token, and
// fails when no login could be read or the login is not the identity's.
func (c *Client) readLoginOfNewToken(ctx context.Context, token, source string) (string, string, error) {
	if c.Identity == "" {
		return token, source, nil
	}
	sum := sha256.Sum256([]byte(token))
	c.cacheMu.Lock()
	known := c.loginToken == sum
	if !known {
		c.loginRead, c.login, c.loginErr = false, "", nil
		c.loginGeneration++
	}
	c.cacheMu.Unlock()
	if known {
		return token, source, nil
	}
	// The login read is a request of its own, so it must not take on the log read's scan or redirect rules.
	loginCtx := context.WithValue(context.WithValue(ctx, logScanKey{}, nil), offHostKey{}, nil)
	if _, err := c.Login(loginCtx); err != nil {
		var changed *AccountChangedError
		if errors.As(err, &changed) {
			return token, source, changed
		}
		return token, source, fmt.Errorf("read the login of a new token before sending with it: %w", err)
	}
	c.cacheMu.Lock()
	read := c.loginToken
	c.cacheMu.Unlock()
	if read == sum {
		return token, source, nil
	}
	token, source, err := c.token(ctx)
	if err != nil {
		return "", "", err
	}
	if sha256.Sum256([]byte(token)) != read {
		return token, source, errors.New("the token changed while its login was read; nothing was sent")
	}
	return token, source, nil
}

// answerWithoutToken is answer with token taken out, as a GraphQL answer's error messages may echo the request's
// Authorization header and those messages go into errors. No real answer holds the token. A JSON answer that holds it
// once escapes such as \u005f are undone is written again first; any other answer is kept as GitHub sent it.
func answerWithoutToken(answer []byte, token string) []byte {
	if len(token) < minRedactedToken {
		return answer
	}
	if plain, ok := jsonWithoutEscapes(answer); ok && bytes.Contains(plain, []byte(token)) {
		answer = plain
	}
	return bytes.ReplaceAll(answer, []byte(token), []byte("[token]"))
}

// jsonWithoutEscapes is answer, one JSON value, decoded and encoded again with its numbers kept as written, so that
// every character a token may hold is written as itself; false when answer is not one JSON value.
func jsonWithoutEscapes(answer []byte) ([]byte, bool) {
	dec := json.NewDecoder(bytes.NewReader(answer))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, false
	}
	var plain bytes.Buffer
	enc := json.NewEncoder(&plain)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return nil, false
	}
	return plain.Bytes(), true
}

var nextRel = regexp.MustCompile(`<([^>]+)>\s*;\s*rel="next"`)

func nextLink(header string) string {
	for _, part := range strings.Split(header, ",") {
		if m := nextRel.FindStringSubmatch(part); m != nil {
			return m[1]
		}
	}
	return ""
}

const refusalDetailBytes = 512

const jsonEscapeBytes = 6

var jsonEscape = regexp.MustCompile(`\\u[0-9a-fA-F]{4}|\\["\\/]`)

// withoutJSONEscapes is text with each JSON escape of one character written as that character, so that a token a
// refusal's JSON body echoes escaped is found by a plain search; other text is kept as GitHub sent it.
func withoutJSONEscapes(text string) string {
	return jsonEscape.ReplaceAllStringFunc(text, func(escape string) string {
		if escape[1] != 'u' {
			return escape[1:]
		}
		r, _ := strconv.ParseInt(escape[2:], 16, 32)
		return string(rune(int32(r)))
	})
}

// urlHoldsToken reports whether rawURL may hold token: as written, once percent-decoded, or when it does not decode.
func urlHoldsToken(rawURL, token string) bool {
	if len(token) < minRedactedToken {
		return false
	}
	// A URL that does not decode whole counts as holding it: net/http may still decode a part of it, such as the path.
	decoded, err := url.PathUnescape(rawURL)
	return err != nil || strings.Contains(rawURL, token) || strings.Contains(decoded, token)
}

// tokenFree is err, or when its text may hold token, such as a header or trailer GitHub sent that the HTTP client
// quotes, an error of the same kind that holds none of err's text: a *BodyReadError, *url.Error, *RateLimitError,
// *StatusError or *UnauthorizedError stays one, and the cause it wraps still answers errors.Is for the context's and
// io's end errors and Timeout, so callers tell what failed as before.
func tokenFree(err error, method, path, token string) error {
	if len(token) < minRedactedToken {
		return err
	}
	text := err.Error()
	if !strings.Contains(text, token) && !strings.Contains(percentDecoded(text), token) {
		return err
	}
	cause := leftOutCause(err)
	var bodyErr *BodyReadError
	var urlErr *url.Error
	var limited *RateLimitError
	var status *StatusError
	var unauthorized *UnauthorizedError
	freeStatus := func(code int) *StatusError {
		return &StatusError{
			Method: method, Path: path, Code: code, Status: fmt.Sprintf("%d %s", code, http.StatusText(code)),
			Detail: cause.Error(),
		}
	}
	switch {
	case errors.As(err, &bodyErr):
		return &BodyReadError{Method: method, Path: path, Err: cause}
	case errors.As(err, &urlErr):
		return &url.Error{Op: urlErr.Op, URL: path, Err: cause}
	case errors.As(err, &limited) && limited.Status != nil:
		return &RateLimitError{Wait: limited.Wait, Status: freeStatus(limited.Status.Code)}
	case errors.As(err, &status):
		free := freeStatus(status.Code)
		free.Redirected = status.Redirected
		return free
	case errors.As(err, &unauthorized):
		return &UnauthorizedError{Source: unauthorized.Source, Detail: cause.Error()}
	}
	return fmt.Errorf("%s %s: %w", method, path, cause)
}

// leftOutError stands for an error whose text was left out because it may hold the token. It is the end errors and
// the timeout the left-out error was, so errors.Is and a Timeout check still see them.
type leftOutError struct {
	ends    []error
	timeout bool
}

func leftOutCause(err error) *leftOutError {
	cause := &leftOutError{}
	for _, end := range []error{context.Canceled, context.DeadlineExceeded, io.EOF, io.ErrUnexpectedEOF} {
		if errors.Is(err, end) {
			cause.ends = append(cause.ends, end)
		}
	}
	var timeout interface{ Timeout() bool }
	cause.timeout = errors.As(err, &timeout) && timeout.Timeout()
	return cause
}

func (e *leftOutError) Error() string {
	return "GitHub could not be read; the error is left out, as it may hold the token"
}

func (e *leftOutError) Is(target error) bool { return slices.Contains(e.ends, target) }

func (e *leftOutError) Timeout() bool { return e.timeout }

// percentDecoded is text with each valid %XX escape decoded and every other byte kept, unlike url.PathUnescape, which
// gives up on the first escape that is not valid.
func percentDecoded(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == '%' && i+2 < len(text) {
			if b, err := strconv.ParseUint(text[i+1:i+3], 16, 8); err == nil {
				out.WriteByte(byte(b))
				i += 2
				continue
			}
		}
		out.WriteByte(text[i])
	}
	return out.String()
}

// withoutToken is text with token taken out, such as a status line's reason phrase that echoes it.
func withoutToken(text, token string) string {
	if len(token) < minRedactedToken {
		return text
	}
	return strings.ReplaceAll(text, token, "[token]")
}

// minRedactedToken is shorter than any real GitHub token: taking a shorter one out would only cut letters out of words.
const minRedactedToken = 8

// refusalDetail is the start of a refused request's body with token taken out, as a proxy or server may echo the
// Authorization header back. A token across the cut is kept whole so that it is taken out too.
func refusalDetail(body io.Reader, token string) string {
	if len(token) < minRedactedToken {
		token = ""
	}
	// An escape such as \u005f takes up to 6 bytes a character, so an escaped cut and token are still read whole.
	raw, _ := io.ReadAll(io.LimitReader(body, int64(jsonEscapeBytes*(refusalDetailBytes+len(token)))))
	text := withoutJSONEscapes(string(raw))
	end := min(len(text), refusalDetailBytes)
	if token != "" {
		for from := 0; ; {
			at := strings.Index(text[from:], token)
			if at < 0 || from+at >= end {
				break
			}
			end = max(end, from+at+len(token))
			from += at + len(token)
		}
		text = strings.ReplaceAll(text[:end], token, "[token]")
	} else {
		text = text[:end]
	}
	return strings.TrimSpace(strings.ToValidUTF8(text, ""))
}
