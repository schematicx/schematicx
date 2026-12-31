package gateway_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
)

func issueJSON(number int, state string) string {
	return fmt.Sprintf(`{"id":%d0,"number":%d,"title":"Issue %d","body":"Text","state":%q,`+
		`"created_at":"2026-12-01T10:00:00Z","user":{"login":"octo"},"labels":[{"name":"factory:build"}]}`,
		number, number, number, state)
}

func wantIssue(number int, state string) github.Issue {
	return github.Issue{
		ID: int64(number) * 10, Number: number, Title: "Issue " + strconv.Itoa(number), Body: "Text", State: state,
		Author: "octo", CreatedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), Labels: []string{"factory:build"},
	}
}

const pullAsIssueJSON = `{"id":120,"number":12,"title":"A PR","state":"open","pull_request":{"url":"x"}}`

func subIssuesJSON(numbers ...int) string {
	items := make([]string, 0, len(numbers))
	for _, n := range numbers {
		items = append(items, fmt.Sprintf(`{"number":%d,"id":%d0,"repository_url":"https://api.github.com/repos/acme/gears",`+
			`"title":"Sub %d","state":"closed","state_reason":"completed","labels":[{"name":"x"}]}`, n, n, n))
	}
	return "[" + strings.Join(items, ",") + "]"
}

func wantSubIssue(number int) github.SubIssue {
	return github.SubIssue{
		Number: number, ID: int64(number) * 10, Repo: "acme/gears", Title: "Sub " + strconv.Itoa(number),
		State: "closed", StateReason: "completed", Labels: []string{"x"},
	}
}

// issueHandlers answers acme/widgets' issues: issue 7 with its labels, events, sub-issues and blockers, issue 9 with
// more sub-issues and blockers than a page holds, and issue 404 refused as not found.
func issueHandlers(mux *http.ServeMux, refuse func(http.ResponseWriter, int)) {
	full := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Link", `<http://`+r.Host+r.URL.Path+`?page=2>; rel="next"`)
		hundred := make([]int, 100)
		for i := range hundred {
			hundred[i] = 100 + i
		}
		_, _ = io.WriteString(w, subIssuesJSON(hundred...))
	}
	mux.HandleFunc("GET /repos/acme/widgets/issues", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("state") {
		case "closed":
			_, _ = io.WriteString(w, "["+issueJSON(3, "closed")+"]")
			return
		case "all":
			if r.URL.Query().Get("page") == "2" {
				_, _ = io.WriteString(w, "["+issueJSON(3, "closed")+"]")
				return
			}
			w.Header().Set("Link", `<http://`+r.Host+r.URL.Path+`?page=2>; rel="next"`)
			_, _ = io.WriteString(w, "["+pullAsIssueJSON+","+issueJSON(7, "open")+"]")
			return
		}
		_, _ = io.WriteString(w, "["+issueJSON(7, "open")+","+pullAsIssueJSON+"]")
	})
	mux.HandleFunc("POST /repos/acme/widgets/issues", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"number":8,"id":80}`)
	})
	mux.HandleFunc("GET /repos/acme/widgets/issues/{number}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("number") != "7" {
			refuse(w, http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, issueJSON(7, "open"))
	})
	mux.HandleFunc("PATCH /repos/acme/widgets/issues/7", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	})
	mux.HandleFunc("GET /repos/acme/widgets/issues/7/events", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `[{"event":"labeled","created_at":"2026-12-01T10:00:00Z","actor":{"login":"octo"},`+
			`"label":{"name":"factory:build"}},{"event":"closed","actor":{"login":"bot"}}]`)
	})
	mux.HandleFunc("POST /repos/acme/widgets/issues/7/labels", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `[]`)
	})
	mux.HandleFunc("DELETE /repos/acme/widgets/issues/7/labels/{label}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("label") == "absent" {
			refuse(w, http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, `[]`)
	})
	mux.HandleFunc("POST /repos/acme/widgets/issues/7/sub_issues", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{}`)
	})
	mux.HandleFunc("POST /repos/acme/widgets/issues/8/dependencies/blocked_by",
		func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{}`)
		})
	mux.HandleFunc("GET /repos/acme/widgets/issues/7/sub_issues", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, subIssuesJSON(10, 11))
	})
	mux.HandleFunc("GET /repos/acme/widgets/issues/9/sub_issues", full)
	mux.HandleFunc("GET /repos/acme/widgets/issues/7/dependencies/blocked_by",
		func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, subIssuesJSON(10))
		})
	mux.HandleFunc("GET /repos/acme/widgets/issues/9/dependencies/blocked_by", full)
}

var gatewayCases = slices.Concat(pullCases, issueCases)

var issueCases = []gatewayCase{
	{
		name: "ListOpenIssues answers the labelled issues and pull requests",
		call: func(ctx context.Context, p pulls) (any, error) {
			return p.ListOpenIssues(ctx, "acme/widgets", "factory:build")
		},
		want: []github.Issue{
			wantIssue(7, "open"),
			{ID: 120, Number: 12, Title: "A PR", State: "open", Labels: []string{}, PullRequest: true},
		},
	},
	{
		name: "ListOpenIssues answers a 429 as the rate limit with its wait",
		call: func(ctx context.Context, p pulls) (any, error) {
			return p.ListOpenIssues(ctx, "acme/busy", "factory:build")
		},
		want: []github.Issue(nil),
		wantErr: &errorKind{
			Type: "rate limit", Code: 429, Method: "GET", Path: "/repos/acme/busy/issues", Wait: 30 * time.Second,
		},
	},
	{
		name: "ListIssues answers the issues in the state, leaving pull requests out",
		call: func(ctx context.Context, p pulls) (any, error) {
			return p.ListIssues(ctx, "acme/widgets", "closed", "", 10)
		},
		want: []github.Issue{wantIssue(3, "closed")},
	},
	{
		name: "NewestEntries answers a page of the open and closed issues and pull requests and that another follows",
		call: func(ctx context.Context, p pulls) (any, error) { return p.NewestEntries(ctx, "acme/widgets", 1) },
		want: github.EntryPage{More: true, Entries: []github.Issue{
			{ID: 120, Number: 12, Title: "A PR", State: "open", Labels: []string{}, PullRequest: true}, wantIssue(7, "open"),
		}},
	},
	{
		name: "NewestEntries answers the last page",
		call: func(ctx context.Context, p pulls) (any, error) { return p.NewestEntries(ctx, "acme/widgets", 2) },
		want: github.EntryPage{Entries: []github.Issue{wantIssue(3, "closed")}},
	},
	{
		name: "Issue answers the issue",
		call: func(ctx context.Context, p pulls) (any, error) { return p.Issue(ctx, "acme/widgets", 7) },
		want: wantIssue(7, "open"),
	},
	{
		name:    "Issue answers a 404 as GitHub's refusal",
		call:    func(ctx context.Context, p pulls) (any, error) { return p.Issue(ctx, "acme/widgets", 404) },
		want:    github.Issue{},
		wantErr: &errorKind{Type: "status", Code: 404, Method: "GET", Path: "/repos/acme/widgets/issues/404"},
	},
	{
		name: "LabelAdders answers who added each label",
		call: func(ctx context.Context, p pulls) (any, error) { return p.LabelAdders(ctx, "acme/widgets", 7) },
		want: map[string]string{"factory:build": "octo"},
	},
	{
		name: "AddLabels adds the labels",
		call: func(ctx context.Context, p pulls) (any, error) {
			return nil, p.AddLabels(ctx, "acme/widgets", 7, "factory:build", "factory:review")
		},
	},
	{
		name: "AddLabels answers a 401 as the token refused",
		call: func(ctx context.Context, p pulls) (any, error) {
			return nil, p.AddLabels(ctx, "acme/locked", 7, "factory:build")
		},
		wantErr: &errorKind{Type: "unauthorized", Source: github.SourceEnv},
	},
	{
		name: "RemoveLabel removes the label",
		call: func(ctx context.Context, p pulls) (any, error) {
			return nil, p.RemoveLabel(ctx, "acme/widgets", 7, "factory:build")
		},
	},
	{
		name: "RemoveLabel answers a label the issue does not carry as removed",
		call: func(ctx context.Context, p pulls) (any, error) {
			return nil, p.RemoveLabel(ctx, "acme/widgets", 7, "absent")
		},
	},
	{
		name: "CreateIssue answers the created issue",
		call: func(ctx context.Context, p pulls) (any, error) {
			return p.CreateIssue(ctx, "acme/widgets", "New", "Text")
		},
		want: github.CreatedIssue{Number: 8, ID: 80},
	},
	{
		name: "AddSubIssue adds the sub-issue",
		call: func(ctx context.Context, p pulls) (any, error) {
			return nil, p.AddSubIssue(ctx, "acme/widgets", 7, 80)
		},
	},
	{
		name: "AddBlockedBy marks the issue blocked",
		call: func(ctx context.Context, p pulls) (any, error) {
			return nil, p.AddBlockedBy(ctx, "acme/widgets", 8, 100)
		},
	},
	{
		name: "ListSubIssues answers the sub-issues in their own repo",
		call: func(ctx context.Context, p pulls) (any, error) { return p.ListSubIssues(ctx, "acme/widgets", 7) },
		want: []github.SubIssue{wantSubIssue(10), wantSubIssue(11)},
	},
	{
		name:    "ListSubIssues answers 101 sub-issues as too many",
		call:    func(ctx context.Context, p pulls) (any, error) { return p.ListSubIssues(ctx, "acme/widgets", 9) },
		want:    []github.SubIssue(nil),
		wantErr: &errorKind{TooManySubs: true},
	},
	{
		name: "ListBlockedBy answers the blockers",
		call: func(ctx context.Context, p pulls) (any, error) { return p.ListBlockedBy(ctx, "acme/widgets", 7) },
		want: []github.SubIssue{wantSubIssue(10)},
	},
	{
		name:    "ListBlockedBy answers 101 blockers as too many",
		call:    func(ctx context.Context, p pulls) (any, error) { return p.ListBlockedBy(ctx, "acme/widgets", 9) },
		want:    []github.SubIssue(nil),
		wantErr: &errorKind{TooManyBlocks: true},
	},
	{
		name: "CloseIssue closes the issue",
		call: func(ctx context.Context, p pulls) (any, error) {
			return nil, p.CloseIssue(ctx, "acme/widgets", 7, "completed")
		},
	},
	{
		name: "ReopenIssue reopens the issue",
		call: func(ctx context.Context, p pulls) (any, error) { return nil, p.ReopenIssue(ctx, "acme/widgets", 7) },
	},
	{
		name: "ReopenIssue answers a 403 with no requests left as the rate limit with its wait",
		call: func(ctx context.Context, p pulls) (any, error) { return nil, p.ReopenIssue(ctx, "acme/spent", 7) },
		wantErr: &errorKind{
			Type: "rate limit", Code: 403, Method: "PATCH", Path: "/repos/acme/spent/issues/7", Wait: 7 * time.Second,
		},
	},
}

// pagedIssues is a GitHub whose acme/widgets holds 100 open issues labelled factory:build, answered 30 to a page
// whatever page size is asked for, counting every request.
func pagedIssues(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	const total, perPage = 100, 30
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/repos/acme/widgets/issues" {
			http.NotFound(w, r)
			return
		}
		page, err := strconv.Atoi(r.URL.Query().Get("page"))
		if err != nil {
			page = 1
		}
		first := (page - 1) * perPage
		last := min(first+perPage, total)
		if last < total {
			w.Header().Set("Link", fmt.Sprintf(`<http://%s/repos/acme/widgets/issues?page=%d>; rel="next"`, r.Host,
				page+1))
		}
		items := make([]string, 0, perPage)
		for n := first + 1; n <= last; n++ {
			items = append(items, issueJSON(n, "open"))
		}
		_, _ = io.WriteString(w, "["+strings.Join(items, ",")+"]")
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

func TestGateway_ListsTicketsWithAsManyRequestsToGitHubAsDirectly(t *testing.T) {
	counts := map[string]int32{}
	for _, through := range []string{"directly", "through the gateway"} {
		// Given a GitHub holding 100 labelled open issues across pages, read directly or through a gateway
		server, requests := pagedIssues(t)
		var client github.IssueClient = githubClient(server)
		if through == "through the gateway" {
			client = throughGateway(t, githubClient(server), io.Discard)
		}

		// When listing the started tickets
		tickets, err := github.IssueTracker{Client: client}.Started(t.Context(), "acme/widgets", "factory:build")
		if err != nil || len(tickets) != 100 {
			t.Fatalf("Started %s = %d tickets, %v; want 100", through, len(tickets), err)
		}
		counts[through] = requests.Load()
	}

	// Then every issue is a ticket each way, and the gateway asks GitHub for the same four pages as a direct read
	if diff := cmp.Diff(map[string]int32{"directly": 4, "through the gateway": 4}, counts); diff != "" {
		t.Errorf("requests to GitHub (-want +got):\n%s", diff)
	}
}
