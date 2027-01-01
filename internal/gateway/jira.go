package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/schematicx/schematicx/internal/jira"
)

// jiraPrefix is where the gateway answers the engine's reads and moves of Jira's issues.
const jiraPrefix = "/gateway/v1/jira"

// jiraAccountWire answers a read of the access's Jira account.
type jiraAccountWire struct {
	AccountID string `json:"accountId"`
}

// jiraTransitionWire is the body of moving an issue: the id of the transition Jira offers it.
type jiraTransitionWire struct {
	ID string `json:"id"`
}

// jiraCommentWire is the body of commenting on an issue, a document in Jira's format (ADF), and the answer, the
// comment's id.
type jiraCommentWire struct {
	Body json.RawMessage `json:"body,omitempty"`
	ID   string          `json:"id,omitempty"`
}

// jiraBlockerWire is the body of marking an issue blocked: the key of the issue blocking it.
type jiraBlockerWire struct {
	Blocker string `json:"blocker"`
}

// maxJiraSummary is the most characters Jira takes in an issue's summary.
const maxJiraSummary = 255

// maxJiraComment bounds a comment's document; Jira itself takes at most 32,767 characters of text.
const maxJiraComment = 256 << 10

// jiraSiteParam names the Jira site the engine's settings read.
const jiraSiteParam = "site"

// jiraStartAtParam is how many of an issue's comments to skip before the page read.
const jiraStartAtParam = "startAt"

// jiraOf is s's Jira client, or false after answering that the gateway holds no Jira access, or one to another site than
// r names.
func (s *Server) jiraOf(w http.ResponseWriter, r *http.Request, action string) (*jira.Client, bool) {
	if s.jira == nil {
		s.fail(w, r, action, errorWire{Kind: kindNoJira})
		return nil, false
	}
	if site := r.URL.Query().Get(jiraSiteParam); site != s.jiraSite {
		s.fail(w, r, action, errorWire{Kind: kindOtherJiraSite, Site: s.jiraSite, OtherSite: site})
		return nil, false
	}
	return s.jira, true
}

// jiraKeyOf is the {key} of r, or false after answering 400 for one that is no Jira key.
func (s *Server) jiraKeyOf(w http.ResponseWriter, r *http.Request) (string, bool) {
	key := r.PathValue("key")
	if !jira.IsKey(key) {
		s.writeError(w, errorWire{Kind: kindBadRequest, Message: "the key is not a Jira issue's key such as ABC-12"})
		return "", false
	}
	return key, true
}

func (s *Server) jiraSearch(w http.ResponseWriter, r *http.Request) {
	client, ok := s.jiraOf(w, r, "jira search")
	if !ok {
		return
	}
	issues, err := client.Search(r.Context(), r.URL.Query().Get("jql"))
	s.answerJira(w, r, "jira search", issues, err)
}

func (s *Server) jiraIssue(w http.ResponseWriter, r *http.Request) {
	client, ok := s.jiraOf(w, r, "jira issue")
	key, isKey := "", false
	if ok {
		key, isKey = s.jiraKeyOf(w, r)
	}
	if !isKey {
		return
	}
	issue, err := client.GetIssue(r.Context(), key)
	s.answerJira(w, r, "jira issue", issue, err)
}

func (s *Server) jiraChangelog(w http.ResponseWriter, r *http.Request) {
	client, ok := s.jiraOf(w, r, "jira changelog")
	key, isKey := "", false
	if ok {
		key, isKey = s.jiraKeyOf(w, r)
	}
	if !isKey {
		return
	}
	changelog, err := client.Changelog(r.Context(), key)
	s.answerJira(w, r, "jira changelog", changelog, err)
}

func (s *Server) jiraTransitions(w http.ResponseWriter, r *http.Request) {
	client, ok := s.jiraOf(w, r, "jira transitions")
	key, isKey := "", false
	if ok {
		key, isKey = s.jiraKeyOf(w, r)
	}
	if !isKey {
		return
	}
	transitions, err := client.Transitions(r.Context(), key)
	s.answerJira(w, r, "jira transitions", transitions, err)
}

func (s *Server) jiraTransition(w http.ResponseWriter, r *http.Request) {
	client, ok := s.jiraOf(w, r, "jira transition")
	key, isKey := "", false
	if ok {
		key, isKey = s.jiraKeyOf(w, r)
	}
	var body jiraTransitionWire
	if !isKey || !s.decode(w, r, "jira transition", &body) {
		return
	}
	if body.ID == "" || strings.Trim(body.ID, "0123456789") != "" {
		s.writeError(w, errorWire{Kind: kindBadRequest, Message: "the id is not a Jira transition's id such as 21"})
		return
	}
	err := client.Transition(r.Context(), key, body.ID)
	s.answerJira(w, r, "jira transition", doneWire{}, err)
}

func (s *Server) jiraComments(w http.ResponseWriter, r *http.Request) {
	client, ok := s.jiraOf(w, r, "jira comments")
	key, isKey := "", false
	if ok {
		key, isKey = s.jiraKeyOf(w, r)
	}
	if !isKey {
		return
	}
	startAt, err := strconv.Atoi(r.URL.Query().Get(jiraStartAtParam))
	if err != nil || startAt < 0 {
		s.writeError(w, errorWire{Kind: kindBadRequest, Message: "startAt is not how many comments to skip"})
		return
	}
	page, err := client.Comments(r.Context(), key, startAt)
	s.answerJira(w, r, "jira comments", page, err)
}

func (s *Server) jiraComment(w http.ResponseWriter, r *http.Request) {
	client, ok := s.jiraOf(w, r, "jira comment")
	key, isKey := "", false
	if ok {
		key, isKey = s.jiraKeyOf(w, r)
	}
	var body jiraCommentWire
	if !isKey || !s.decode(w, r, "jira comment", &body) {
		return
	}
	var doc struct {
		Type string `json:"type"`
	}
	if len(body.Body) > maxJiraComment || json.Unmarshal(body.Body, &doc) != nil || doc.Type != "doc" {
		s.writeError(w, errorWire{
			Kind: kindBadRequest, Message: "the body is not a Jira document of at most 256 KiB",
		})
		return
	}
	id, err := client.AddComment(r.Context(), key, body.Body)
	s.answerJira(w, r, "jira comment", jiraCommentWire{ID: id}, err)
}

func (s *Server) jiraIssueTypes(w http.ResponseWriter, r *http.Request) {
	client, ok := s.jiraOf(w, r, "jira issue types")
	if !ok {
		return
	}
	project := r.PathValue("project")
	if !jira.IsProjectKey(project) {
		s.writeError(w, errorWire{Kind: kindBadRequest, Message: "the project is not a Jira project's key such as ABC"})
		return
	}
	types, err := client.IssueTypes(r.Context(), project)
	s.answerJira(w, r, "jira issue types", types, err)
}

func (s *Server) jiraCreateIssue(w http.ResponseWriter, r *http.Request) {
	client, ok := s.jiraOf(w, r, "jira create issue")
	var body jira.NewIssue
	if !ok || !s.decode(w, r, "jira create issue", &body) {
		return
	}
	var doc struct {
		Type string `json:"type"`
	}
	switch {
	case !jira.IsProjectKey(body.Project) || (body.Parent != "" && !jira.IsKey(body.Parent)):
		s.writeError(w, errorWire{Kind: kindBadRequest, Message: "the project or parent is not a Jira key such as ABC or ABC-12"})
		return
	case body.IssueType == "" || strings.Trim(body.IssueType, "0123456789") != "":
		s.writeError(w, errorWire{Kind: kindBadRequest, Message: "the issue type is not a Jira issue type's id such as 10003"})
		return
	case strings.TrimSpace(body.Summary) == "" || utf8.RuneCountInString(body.Summary) > maxJiraSummary:
		s.writeError(w, errorWire{Kind: kindBadRequest, Message: "the summary is not 1 to 255 characters"})
		return
	case len(body.Description) > 0 &&
		(len(body.Description) > maxJiraComment || json.Unmarshal(body.Description, &doc) != nil || doc.Type != "doc"):
		s.writeError(w, errorWire{
			Kind: kindBadRequest, Message: "the description is not a Jira document of at most 256 KiB",
		})
		return
	}
	created, err := client.CreateJiraIssue(r.Context(), body)
	s.answerJira(w, r, "jira create issue", created, err)
}

func (s *Server) jiraAddBlocker(w http.ResponseWriter, r *http.Request) {
	client, ok := s.jiraOf(w, r, "jira add blocker")
	key, isKey := "", false
	if ok {
		key, isKey = s.jiraKeyOf(w, r)
	}
	var body jiraBlockerWire
	if !isKey || !s.decode(w, r, "jira add blocker", &body) {
		return
	}
	if !jira.IsKey(body.Blocker) {
		s.writeError(w, errorWire{Kind: kindBadRequest, Message: "the blocker is not a Jira issue's key such as ABC-12"})
		return
	}
	err := client.AddBlockLink(r.Context(), body.Blocker, key)
	s.answerJira(w, r, "jira add blocker", doneWire{}, err)
}

func (s *Server) jiraMyself(w http.ResponseWriter, r *http.Request) {
	client, ok := s.jiraOf(w, r, "jira myself")
	if !ok {
		return
	}
	accountID, err := client.Myself(r.Context())
	s.answerJira(w, r, "jira myself", jiraAccountWire{AccountID: accountID}, err)
}

func (s *Server) answerJira(w http.ResponseWriter, r *http.Request, action string, value any, err error) {
	if err != nil {
		s.fail(w, r, action, jiraWireOf(err))
		return
	}
	s.answerValue(w, action, value)
}

// jiraWireOf is err, from a *jira.Client, as the gateway answers it. Of Jira's text it holds only its messages, which
// the client keeps without the access.
func jiraWireOf(err error) errorWire {
	var status *jira.StatusError
	var unreadable *jira.BodyReadError
	var unreachable *url.Error
	switch {
	case errors.As(err, &status):
		return errorWire{
			Kind: kindJiraRefused, Method: status.Method, Path: status.Path, Code: status.Code, Detail: status.Messages,
			Timeout: isTimeout(err),
		}
	case errors.As(err, &unreadable):
		return errorWire{Kind: kindJiraUnreadable, Method: unreadable.Method, Path: unreadable.Path, Timeout: isTimeout(err)}
	case errors.As(err, &unreachable):
		// The URL is Jira's site and path, which hold no access.
		return errorWire{Kind: kindJiraUnreachable, Method: unreachable.Op, Path: unreachable.URL, Timeout: isTimeout(err)}
	}
	return errorWire{Kind: kindFailed, Message: "Jira could not be read", Timeout: isTimeout(err)}
}

// JiraClient reads Jira and moves its issues through the gateway, which holds the access, with the methods of
// jira.API: the engine builds its jira.Tracker on it.
type JiraClient struct {
	client *Client
	site   string
}

var _ jira.API = JiraClient{}

// Jira is c's reads and moves of the Jira site (https://example.atlassian.net), made in no run's name and as no identity. A gateway
// reading another site answers each with an *OtherJiraSiteError.
func (c *Client) Jira(site string) JiraClient {
	own := *c.engine()
	own.identity = ""
	return JiraClient{client: &own, site: jiraSiteName(site)}
}

// jiraSiteName is site in the one form the engine and the gateway compare: lower case, without a closing slash or its
// scheme's default port.
func jiraSiteName(site string) string {
	name := strings.ToLower(strings.TrimSuffix(site, "/"))
	u, err := url.Parse(name)
	if err != nil {
		return name
	}
	if port := u.Port(); (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		return strings.TrimSuffix(name, ":"+port)
	}
	return name
}

// get answers the gateway's action below jiraPrefix for j's site into into.
func (j JiraClient) get(ctx context.Context, action string, query url.Values, into any) error {
	if query == nil {
		query = url.Values{}
	}
	query.Set(jiraSiteParam, j.site)
	return j.client.send(ctx, http.MethodGet, jiraPrefix+action+"?"+query.Encode(), nil, into)
}

// post sends body to the gateway's action below jiraPrefix for j's site.
func (j JiraClient) post(ctx context.Context, action string, body any) error {
	query := url.Values{jiraSiteParam: {j.site}}
	return j.client.send(ctx, http.MethodPost, jiraPrefix+action+"?"+query.Encode(), body, &doneWire{})
}

// Search returns every issue jql finds.
func (j JiraClient) Search(ctx context.Context, jql string) ([]jira.Issue, error) {
	var issues []jira.Issue
	if err := j.get(ctx, "/search", url.Values{"jql": {jql}}, &issues); err != nil {
		return nil, fmt.Errorf("search Jira through the gateway: %w", err)
	}
	return issues, nil
}

// GetIssue returns the issue with key (ABC-12) as Jira has it now.
func (j JiraClient) GetIssue(ctx context.Context, key string) (jira.Issue, error) {
	var issue jira.Issue
	if err := j.get(ctx, "/issues/"+url.PathEscape(key), nil, &issue); err != nil {
		return jira.Issue{}, fmt.Errorf("read Jira issue %s through the gateway: %w", key, err)
	}
	return issue, nil
}

// Changelog returns every change of the issue with key (ABC-12), with the account of the gateway's access.
func (j JiraClient) Changelog(ctx context.Context, key string) (jira.Changelog, error) {
	var changelog jira.Changelog
	if err := j.get(ctx, "/issues/"+url.PathEscape(key)+"/changelog", nil, &changelog); err != nil {
		return jira.Changelog{}, fmt.Errorf("read the changelog of Jira issue %s through the gateway: %w", key, err)
	}
	return changelog, nil
}

// Transitions returns the moves Jira offers the issue with key (ABC-12) from its status now.
func (j JiraClient) Transitions(ctx context.Context, key string) ([]jira.Transition, error) {
	var transitions []jira.Transition
	if err := j.get(ctx, "/issues/"+url.PathEscape(key)+"/transitions", nil, &transitions); err != nil {
		return nil, fmt.Errorf("read the transitions of Jira issue %s through the gateway: %w", key, err)
	}
	return transitions, nil
}

// Transition moves the issue with key (ABC-12) by the transition with id.
func (j JiraClient) Transition(ctx context.Context, key, id string) error {
	if err := j.post(ctx, "/issues/"+url.PathEscape(key)+"/transitions", jiraTransitionWire{ID: id}); err != nil {
		return fmt.Errorf("move Jira issue %s by transition %s through the gateway: %w", key, id, err)
	}
	return nil
}

// AddComment posts body, a document in Jira's format, as a comment on the issue with key (ABC-12) and answers the
// comment's id.
func (j JiraClient) AddComment(ctx context.Context, key string, body json.RawMessage) (string, error) {
	query := url.Values{jiraSiteParam: {j.site}}
	var added jiraCommentWire
	err := j.client.send(ctx, http.MethodPost, jiraPrefix+"/issues/"+url.PathEscape(key)+"/comments?"+query.Encode(),
		jiraCommentWire{Body: body}, &added)
	if err != nil {
		return "", fmt.Errorf("comment on Jira issue %s through the gateway: %w", key, err)
	}
	return added.ID, nil
}

// Comments returns a page of the comments on the issue with key (ABC-12), oldest first, from the one after the first
// startAt.
func (j JiraClient) Comments(ctx context.Context, key string, startAt int) (jira.CommentPage, error) {
	var page jira.CommentPage
	query := url.Values{jiraStartAtParam: {strconv.Itoa(startAt)}}
	if err := j.get(ctx, "/issues/"+url.PathEscape(key)+"/comments", query, &page); err != nil {
		return jira.CommentPage{}, fmt.Errorf("read the comments of Jira issue %s through the gateway: %w", key, err)
	}
	return page, nil
}

// Myself returns the accountId of the account of the gateway's Jira access.
func (j JiraClient) Myself(ctx context.Context) (string, error) {
	var wire jiraAccountWire
	if err := j.get(ctx, "/myself", nil, &wire); err != nil {
		return "", fmt.Errorf("read the Jira account of the gateway's access: %w", err)
	}
	return wire.AccountID, nil
}

// IssueTypes returns the kinds of issue that can be created in project (ABC).
func (j JiraClient) IssueTypes(ctx context.Context, project string) ([]jira.IssueType, error) {
	var types []jira.IssueType
	if err := j.get(ctx, "/projects/"+url.PathEscape(project)+"/issuetypes", nil, &types); err != nil {
		return nil, fmt.Errorf("read the issue types of Jira project %s through the gateway: %w", project, err)
	}
	return types, nil
}

// CreateJiraIssue creates the issue in describes and answers its id and key; a lost answer is an
// *OutcomeUnknownError, and the issue may have been created.
func (j JiraClient) CreateJiraIssue(ctx context.Context, in jira.NewIssue) (jira.Issue, error) {
	query := url.Values{jiraSiteParam: {j.site}}
	var created jira.Issue
	if err := j.client.send(ctx, http.MethodPost, jiraPrefix+"/issues?"+query.Encode(), in, &created); err != nil {
		return jira.Issue{}, fmt.Errorf("create a Jira issue in %s through the gateway: %w", in.Project, err)
	}
	return created, nil
}

// AddBlockLink links the issue with key blocker (ABC-12) to the one with key blocked as blocking it.
func (j JiraClient) AddBlockLink(ctx context.Context, blocker, blocked string) error {
	if err := j.post(ctx, "/issues/"+url.PathEscape(blocked)+"/blockers", jiraBlockerWire{Blocker: blocker}); err != nil {
		return fmt.Errorf("mark Jira issue %s blocked by %s through the gateway: %w", blocked, blocker, err)
	}
	return nil
}
