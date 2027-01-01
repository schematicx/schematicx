// Package jira reads Jira Cloud's tickets through its REST API v3: a Client holding the access, which only the gateway
// builds, and a Tracker that reads tickets as a ticket.Tracker through any API, such as the gateway's client.
package jira

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultTimeout is how long one request to Jira may take when Client.Timeout is zero.
const DefaultTimeout = 30 * time.Second

// defaultRetryWait is the wait after a 429 that names no Retry-After, and minRetryWait the least one, also for a
// Retry-After of zero.
const (
	defaultRetryWait = 5 * time.Second
	minRetryWait     = time.Second
)

// A call waits out a 429 itself only while the wait is at most maxWaitInCall, and sends at most maxTries times, so that
// a longer limit is answered at once and shows.
const (
	maxWaitInCall = 5 * time.Second
	maxTries      = 3
)

// maxBodyBytes bounds how much of an answer is read: a page of issues with their descriptions is far smaller.
const maxBodyBytes = 32 << 20

// issueFields are the fields of an issue a Client asks Jira for.
const issueFields = "summary,description,labels,status,creator,reporter,created,parent,issuetype,project,issuelinks"

// Client calls Jira Cloud's REST API v3 at a site with an access, sent as Basic authorization.
type Client struct {
	site          string
	authorization string
	// http follows no redirect, which could take the access to another address.
	http *http.Client
	// Timeout bounds each request; zero means DefaultTimeout.
	Timeout time.Duration

	mu sync.Mutex
	// limitedUntil is when Jira's last 429, refused, lets c call again.
	limitedUntil time.Time
	refused      error
	// own is the access's account once read; the access never changes, so neither does it.
	own string
}

// NewClient is a Client of the Jira site (https://example.atlassian.net) sending authorization, as it is, as
// "Basic <authorization>".
func NewClient(site, authorization string) *Client {
	return &Client{
		site: strings.TrimSuffix(site, "/"), authorization: authorization,
		http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

// Issue is a Jira issue as the REST API answers it.
type Issue struct {
	ID     string `json:"id"`
	Key    string `json:"key"`
	Fields Fields `json:"fields"`
}

// Fields are the fields of an Issue a Client asks for.
type Fields struct {
	Summary string `json:"summary"`
	// Description is the issue's text in Jira's document format (ADF), null when it has none.
	Description json.RawMessage `json:"description,omitempty"`
	Labels      []string        `json:"labels"`
	Status      Status          `json:"status"`
	// Creator is who created the issue; unlike Reporter, nobody can set it to someone else.
	Creator  *User `json:"creator,omitempty"`
	Reporter *User `json:"reporter,omitempty"`
	// Created is when the issue was created, as Jira writes it (2026-12-01T10:00:00.000+0000).
	Created string `json:"created"`
	// Parent is the issue a sub-task belongs to, nil for an issue that is none.
	Parent *LinkedIssue `json:"parent,omitempty"`
	// Subtasks are the issue's own sub-tasks, without an epic's other children; only GetIssue asks for them.
	Subtasks  []LinkedIssue `json:"subtasks,omitempty"`
	IssueType *IssueType    `json:"issuetype,omitempty"`
	Project   *Project      `json:"project,omitempty"`
	// IssueLinks are the issue's links to other issues, each naming the other one.
	IssueLinks []IssueLink `json:"issuelinks,omitempty"`
}

// IssueType is a kind of Jira issue, such as Task; Subtask tells a kind whose issues each have a parent.
type IssueType struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Subtask bool   `json:"subtask"`
}

// Project is the Jira project an issue is kept in.
type Project struct {
	ID  string `json:"id,omitempty"`
	Key string `json:"key"`
}

// LinkedIssue is another issue as a field or link of an issue names it: its id, key, summary and status.
type LinkedIssue struct {
	ID     string       `json:"id,omitempty"`
	Key    string       `json:"key"`
	Fields LinkedFields `json:"fields"`
}

// LinkedFields are the fields Jira answers of a LinkedIssue.
type LinkedFields struct {
	Summary string `json:"summary,omitempty"`
	Status  Status `json:"status"`
}

// IssueLink is a link of an issue to another one: of an issue blocked by another, Type is Blocks and InwardIssue the
// blocker; of the blocker, OutwardIssue is the issue it blocks.
type IssueLink struct {
	ID           string       `json:"id,omitempty"`
	Type         LinkType     `json:"type"`
	InwardIssue  *LinkedIssue `json:"inwardIssue,omitempty"`
	OutwardIssue *LinkedIssue `json:"outwardIssue,omitempty"`
}

// LinkType is a kind of issue link, such as Blocks, with its words for each end.
type LinkType struct {
	Name    string `json:"name"`
	Inward  string `json:"inward,omitempty"`
	Outward string `json:"outward,omitempty"`
}

// BlocksLink is the name of Jira's link type of an issue that blocks another.
const BlocksLink = "Blocks"

// Status is an issue's status and the category Jira groups it in.
type Status struct {
	Name           string         `json:"name"`
	StatusCategory StatusCategory `json:"statusCategory"`
}

// StatusCategory is one of Jira's status categories, whose Key is new, indeterminate or done.
type StatusCategory struct {
	Key string `json:"key"`
}

// User is a Jira account.
type User struct {
	AccountID string `json:"accountId"`
}

// History is one change of an issue's changelog: who made it, when, and the fields it changed.
type History struct {
	Author  User          `json:"author"`
	Created string        `json:"created"`
	Items   []HistoryItem `json:"items"`
}

// Changelog is an issue's changes and the account of the access that read them.
type Changelog struct {
	// Own is the accountId of the access's account.
	Own string `json:"own"`
	// Histories are the issue's changes, oldest first.
	Histories []History `json:"histories"`
}

// HistoryItem is one field a History changed; for labels, FromString and ToString list the labels split by spaces.
type HistoryItem struct {
	Field      string `json:"field"`
	FromString string `json:"fromString"`
	ToString   string `json:"toString"`
}

// Search returns every issue jql finds, following Jira's nextPageToken from page to page.
func (c *Client) Search(ctx context.Context, jql string) ([]Issue, error) {
	var issues []Issue
	token := ""
	for {
		query := url.Values{"jql": {jql}, "fields": {issueFields}, "maxResults": {"100"}}
		if token != "" {
			query.Set("nextPageToken", token)
		}
		var page struct {
			Issues        []Issue `json:"issues"`
			NextPageToken string  `json:"nextPageToken"`
		}
		if err := c.get(ctx, "/rest/api/3/search/jql", query, &page); err != nil {
			return nil, fmt.Errorf("search Jira for %s: %w", jql, err)
		}
		issues = append(issues, page.Issues...)
		if page.NextPageToken == "" || page.NextPageToken == token {
			return issues, nil
		}
		token = page.NextPageToken
	}
}

// GetIssue returns the issue with key (ABC-12) as Jira has it now.
func (c *Client) GetIssue(ctx context.Context, key string) (Issue, error) {
	var issue Issue
	query := url.Values{"fields": {issueFields + ",subtasks"}}
	if err := c.get(ctx, "/rest/api/3/issue/"+url.PathEscape(key), query, &issue); err != nil {
		return Issue{}, fmt.Errorf("read Jira issue %s: %w", key, err)
	}
	return issue, nil
}

// Changelog returns every change of the issue with key (ABC-12), reading it page by page, with the access's account;
// it fails while that account is unknown.
func (c *Client) Changelog(ctx context.Context, key string) (Changelog, error) {
	own, err := c.Myself(ctx)
	if err != nil {
		return Changelog{}, err
	}
	var histories []History
	for {
		query := url.Values{"startAt": {strconv.Itoa(len(histories))}, "maxResults": {"100"}}
		var page struct {
			Values []History `json:"values"`
			Total  int       `json:"total"`
			IsLast bool      `json:"isLast"`
		}
		if err := c.get(ctx, "/rest/api/3/issue/"+url.PathEscape(key)+"/changelog", query, &page); err != nil {
			return Changelog{}, fmt.Errorf("read the changelog of Jira issue %s: %w", key, err)
		}
		histories = append(histories, page.Values...)
		if page.IsLast || len(page.Values) == 0 || len(histories) >= page.Total {
			return Changelog{Own: own, Histories: histories}, nil
		}
	}
}

// Transition is a move Jira offers an issue from its status: its id, the status it leads to and whether it asks for a
// field.
type Transition struct {
	ID string `json:"id"`
	To Status `json:"to"`
	// NeedsField tells that the move has a required field without a default, which a move by id alone leaves empty.
	NeedsField bool `json:"needsField"`
}

// Transitions returns the moves Jira offers the issue with key (ABC-12) from its status now.
func (c *Client) Transitions(ctx context.Context, key string) ([]Transition, error) {
	var answer struct {
		Transitions []struct {
			ID     string `json:"id"`
			To     Status `json:"to"`
			Fields map[string]struct {
				Required        bool `json:"required"`
				HasDefaultValue bool `json:"hasDefaultValue"`
			} `json:"fields"`
		} `json:"transitions"`
	}
	query := url.Values{"expand": {"transitions.fields"}}
	if err := c.get(ctx, "/rest/api/3/issue/"+url.PathEscape(key)+"/transitions", query, &answer); err != nil {
		return nil, fmt.Errorf("read the transitions of Jira issue %s: %w", key, err)
	}
	transitions := make([]Transition, 0, len(answer.Transitions))
	for _, t := range answer.Transitions {
		needsField := false
		for _, field := range t.Fields {
			needsField = needsField || field.Required && !field.HasDefaultValue
		}
		transitions = append(transitions, Transition{ID: t.ID, To: t.To, NeedsField: needsField})
	}
	return transitions, nil
}

// Transition moves the issue with key (ABC-12) by the transition with id.
func (c *Client) Transition(ctx context.Context, key, id string) error {
	body := map[string]any{"transition": map[string]string{"id": id}}
	if err := c.post(ctx, "/rest/api/3/issue/"+url.PathEscape(key)+"/transitions", body, nil); err != nil {
		return fmt.Errorf("move Jira issue %s by transition %s: %w", key, id, err)
	}
	return nil
}

// Comment is a comment on a Jira issue: its id, who wrote it, and its text in Jira's document format (ADF).
type Comment struct {
	ID     string          `json:"id"`
	Author User            `json:"author"`
	Body   json.RawMessage `json:"body"`
}

// AddComment posts body, a document in Jira's format (ADF), as a comment on the issue with key (ABC-12) and answers
// the comment's id.
func (c *Client) AddComment(ctx context.Context, key string, body json.RawMessage) (string, error) {
	var added struct {
		ID string `json:"id"`
	}
	path := "/rest/api/3/issue/" + url.PathEscape(key) + "/comment"
	if err := c.post(ctx, path, map[string]json.RawMessage{"body": body}, &added); err != nil {
		return "", fmt.Errorf("comment on Jira issue %s: %w", key, err)
	}
	if added.ID == "" {
		return "", fmt.Errorf("comment on Jira issue %s: Jira named no comment", key)
	}
	return added.ID, nil
}

// CommentPage is one page of an issue's comments and how many the issue has in all.
type CommentPage struct {
	Comments []Comment `json:"comments"`
	Total    int       `json:"total"`
}

// Comments returns a page of the comments on the issue with key (ABC-12), oldest first, from the one after the first
// startAt.
func (c *Client) Comments(ctx context.Context, key string, startAt int) (CommentPage, error) {
	query := url.Values{"startAt": {strconv.Itoa(startAt)}, "maxResults": {"100"}, "orderBy": {"created"}}
	var page CommentPage
	if err := c.get(ctx, "/rest/api/3/issue/"+url.PathEscape(key)+"/comment", query, &page); err != nil {
		return CommentPage{}, fmt.Errorf("read the comments of Jira issue %s: %w", key, err)
	}
	return page, nil
}

// IssueTypes returns the kinds of issue that can be created in project (ABC), reading them page by page.
func (c *Client) IssueTypes(ctx context.Context, project string) ([]IssueType, error) {
	var types []IssueType
	for {
		query := url.Values{"startAt": {strconv.Itoa(len(types))}, "maxResults": {"100"}}
		var page struct {
			IssueTypes []IssueType `json:"issueTypes"`
			Total      int         `json:"total"`
		}
		path := "/rest/api/3/issue/createmeta/" + url.PathEscape(project) + "/issuetypes"
		if err := c.get(ctx, path, query, &page); err != nil {
			return nil, fmt.Errorf("read the issue types of Jira project %s: %w", project, err)
		}
		types = append(types, page.IssueTypes...)
		if len(page.IssueTypes) == 0 || len(types) >= page.Total {
			return types, nil
		}
	}
}

// NewIssue is an issue to be created: its project, the id of its issue type, its parent's key for a sub-task, its
// summary and its description, a document in Jira's format (ADF).
type NewIssue struct {
	Project     string          `json:"project"`
	IssueType   string          `json:"issueType"`
	Parent      string          `json:"parent,omitempty"`
	Summary     string          `json:"summary"`
	Description json.RawMessage `json:"description,omitempty"`
}

// CreateJiraIssue creates the issue in describes and answers its id and key.
func (c *Client) CreateJiraIssue(ctx context.Context, in NewIssue) (Issue, error) {
	fields := map[string]any{
		"project": map[string]string{"key": in.Project}, "issuetype": map[string]string{"id": in.IssueType},
		"summary": in.Summary,
	}
	if in.Parent != "" {
		fields["parent"] = map[string]string{"key": in.Parent}
	}
	if len(in.Description) > 0 {
		fields["description"] = in.Description
	}
	var created Issue
	if err := c.post(ctx, "/rest/api/3/issue", map[string]any{"fields": fields}, &created); err != nil {
		return Issue{}, fmt.Errorf("create a Jira issue in %s: %w", in.Project, err)
	}
	if created.Key == "" {
		return Issue{}, fmt.Errorf("create a Jira issue in %s: Jira named no issue", in.Project)
	}
	return Issue{ID: created.ID, Key: created.Key}, nil
}

// AddBlockLink links the issue with key blocker (ABC-12) to the one with key blocked as blocking it.
func (c *Client) AddBlockLink(ctx context.Context, blocker, blocked string) error {
	// Despite the names, inwardIssue is the blocker, as in a read: github.com/atlassian/atlassian-mcp-server/issues/112.
	body := map[string]any{
		"type": map[string]string{"name": BlocksLink}, "inwardIssue": map[string]string{"key": blocker},
		"outwardIssue": map[string]string{"key": blocked},
	}
	if err := c.post(ctx, "/rest/api/3/issueLink", body, nil); err != nil {
		return fmt.Errorf("mark Jira issue %s blocked by %s: %w", blocked, blocker, err)
	}
	return nil
}

// Myself returns the accountId of the account the access belongs to, asking Jira until it has answered once.
func (c *Client) Myself(ctx context.Context) (string, error) {
	c.mu.Lock()
	own := c.own
	c.mu.Unlock()
	if own != "" {
		return own, nil
	}
	var me User
	if err := c.get(ctx, "/rest/api/3/myself", nil, &me); err != nil {
		return "", fmt.Errorf("read Jira's account of the access: %w", err)
	}
	if me.AccountID == "" {
		return "", errors.New("read Jira's account of the access: Jira named no account")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.own = me.AccountID
	return me.AccountID, nil
}

// get sends a GET of path with query and decodes the answer into into, as send does.
func (c *Client) get(ctx context.Context, path string, query url.Values, into any) error {
	return c.send(ctx, http.MethodGet, path, query, nil, into)
}

// post sends a POST of body, as JSON, to path and decodes the answer into into, which may be nil, as send does.
func (c *Client) post(ctx context.Context, path string, body, into any) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode POST %s: %w", path, err)
	}
	return c.send(ctx, http.MethodPost, path, nil, encoded, into)
}

// send sends a method request of path with query and body and decodes the answer into into, unless into is nil. After
// a 429 no call of c reaches Jira for as long as its Retry-After says: a wait of at most maxWaitInCall is waited out
// within ctx and the request sent again, at most maxTries times in all, and a longer one answers the 429 at once.
func (c *Client) send(ctx context.Context, method, path string, query url.Values, body []byte, into any) error {
	for try := 1; ; try++ {
		if err := c.waitOutLimit(ctx); err != nil {
			return err
		}
		wait, err := c.sendOnce(ctx, method, path, query, body, into)
		if wait == 0 {
			return err
		}
		c.limit(time.Now().Add(wait), err)
		if try == maxTries {
			return err
		}
	}
}

// limit keeps every call of c from Jira until until, for refused, Jira's 429.
func (c *Client) limit(until time.Time, refused error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if until.After(c.limitedUntil) {
		c.limitedUntil, c.refused = until, refused
	}
}

// waitOutLimit waits until Jira's last 429 lets c call again; it answers that 429 at once when that is longer than
// maxWaitInCall away, and with ctx's error when ctx ends first.
func (c *Client) waitOutLimit(ctx context.Context) error {
	for {
		c.mu.Lock()
		wait, refused := time.Until(c.limitedUntil), c.refused
		c.mu.Unlock()
		if wait <= 0 {
			return nil
		}
		if wait > maxWaitInCall {
			return refused
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return errors.Join(refused, ctx.Err())
		case <-timer.C:
		}
	}
}

// sendOnce sends one request; a 429 answers its error with the wait before the next try, which is zero for any other
// answer.
func (c *Client) sendOnce(
	ctx context.Context, method, path string, query url.Values, body []byte, into any,
) (time.Duration, error) {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	target := c.site + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var reqBody io.Reader
	if body != nil {
		reqBody = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reqBody)
	if err != nil {
		return 0, fmt.Errorf("build %s %s: %w", method, path, err)
	}
	req.Header.Set("Authorization", "Basic "+c.authorization)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusTooManyRequests {
		// The body is left unread: a slow one would hold back the wait every other call keeps to.
		return retryAfter(resp.Header.Get("Retry-After"), time.Now()),
			&StatusError{Method: method, Path: path, Code: resp.StatusCode}
	}
	answer, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	// The status holds even when the body broke off.
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return 0, &StatusError{
			Method: method, Path: path, Code: resp.StatusCode, Messages: errorMessages(answer, c.authorization),
		}
	}
	if readErr != nil {
		return 0, &BodyReadError{Method: method, Path: path, Err: readErr}
	}
	if messages := errorMessages(answer, c.authorization); messages != "" {
		return 0, &StatusError{Method: method, Path: path, Code: resp.StatusCode, Messages: messages}
	}
	if into == nil {
		return 0, nil
	}
	if err := json.Unmarshal(answer, into); err != nil {
		return 0, &BodyReadError{Method: method, Path: path, Err: err}
	}
	return 0, nil
}

// retryAfter is the wait a Retry-After header asks for, in seconds or as an HTTP date after now, or defaultRetryWait
// when it names none; at least minRetryWait, and at most the longest time.Duration.
func retryAfter(header string, now time.Time) time.Duration {
	digits := strings.TrimSpace(header)
	seconds, err := strconv.ParseInt(digits, 10, 64)
	// ParseInt answers ErrRange with the largest int64, and without reading what follows the digits that are too many.
	if strings.Trim(digits, "0123456789") == "" && (err == nil || errors.Is(err, strconv.ErrRange)) {
		const longest = int64(math.MaxInt64 / time.Second)
		return max(time.Duration(min(seconds, longest))*time.Second, minRetryWait)
	}
	if at, err := http.ParseTime(header); err == nil {
		return max(at.Sub(now), minRetryWait)
	}
	return defaultRetryWait
}
