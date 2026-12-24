package run_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// threadPages serves GitHub's review threads over pages, as the client reads them: the request without an after cursor
// gets the first page, and the one whose after is "page-n" gets page n+1. Each page holds the threads of its entry, each
// a JSON thread node. Page down (counted from 1, none when 0) answers a 500.
type threadPages struct {
	pages [][]string
	down  int
}

func (p threadPages) serve(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Variables struct {
			After *string `json:"after"`
		} `json:"variables"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"message":"unreadable request"}`, http.StatusBadRequest)
		return
	}
	page := 1
	if after := body.Variables.After; after != nil {
		n, err := strconv.Atoi(strings.TrimPrefix(*after, "page-"))
		if err != nil || n < 1 || n >= len(p.pages) {
			http.Error(w, `{"message":"no page after `+*after+`"}`, http.StatusBadRequest)
			return
		}
		page = n + 1
	}
	if page == p.down {
		http.Error(w, `{"message":"Server Error"}`, http.StatusInternalServerError)
		return
	}
	pageInfo := `{"hasNextPage":false}`
	if page < len(p.pages) {
		pageInfo = fmt.Sprintf(`{"hasNextPage":true,"endCursor":"page-%d"}`, page)
	}
	_, _ = w.Write([]byte(`{"data":{"repository":{"pullRequest":{"reviewThreads":{"pageInfo":` + pageInfo +
		`,"nodes":[` + strings.Join(p.pages[page-1], ",") + `]}}}}}`))
}

// threadNode is a review thread node PRRT_<id> on path:line, resolved or not, holding comments, each a JSON comment.
func threadNode(id int, path string, line int, resolved bool, comments ...string) string {
	return fmt.Sprintf(`{"id":"PRRT_%d","path":%q,"line":%d,"isResolved":%t,"comments":{"nodes":[%s]}}`,
		id, path, line, resolved, strings.Join(comments, ","))
}

// openThreadOnSecondPage is a PR's review threads over two pages: a first of 100 threads alice started, each resolved or
// last answered by factory-bot, and a second with alice's one unresolved thread on later.txt:7 awaiting a reply.
func openThreadOnSecondPage() threadPages {
	first := make([]string, 0, 100)
	for i := 1; i <= 100; i++ {
		asked := ghCommentWithID("C"+strconv.Itoa(i), "alice", "Why this name?")
		if i%2 == 0 {
			first = append(first, threadNode(i, "made.txt", i, true, asked))
			continue
		}
		first = append(first, threadNode(i, "made.txt", i, false, asked, ghComment("factory-bot", "It says what it holds.")))
	}
	second := []string{threadNode(101, "later.txt", 7, false, ghCommentWithID("C101", "alice", "Rename this."))}
	return threadPages{pages: [][]string{first, second}}
}
