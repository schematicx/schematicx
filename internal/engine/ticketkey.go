package engine

import (
	"encoding/json"
	"iter"
	"regexp"
	"strconv"
	"strings"

	"github.com/schematicx/schematicx/internal/factory"
)

// inTicketRepo reports whether the ticket key names a ticket in the repo of the work item's ticket.
func (s ToolSet) inTicketRepo(key string) bool {
	return sameRepo(key, s.run.TicketKey)
}

// sameRepo reports whether ticket keys a and b are in one scope: one repo for GitHub's owner/repo#12, whose case GitHub
// ignores, or one project for Jira's ABC-12.
func sameRepo(a, b string) bool {
	ka, okA := parseTicketKey(a)
	kb, okB := parseTicketKey(b)
	return okA && okB && ka.jira == kb.jira && strings.EqualFold(ka.scope, kb.scope)
}

// subTaskName is #<n> for a GitHub sub-task in the repo of the work item's ticket, and the whole key for a Jira one
// (ABC-13) or one in another repo.
func (s ToolSet) subTaskName(key string) string {
	k, ok := parseTicketKey(key)
	if !ok || k.jira || !s.inTicketRepo(key) {
		return key
	}
	return "#" + strconv.Itoa(k.number)
}

// numberName is how subTaskName names the sub-task numbered number in the scope of the work item's ticket.
func (s ToolSet) numberName(number int) string {
	return s.subTaskName(s.keyInTicketScope(number))
}

// keyInTicketScope is the key of the ticket numbered number in the scope of the work item's ticket.
func (s ToolSet) keyInTicketScope(number int) string {
	return keyInScope(s.run.TicketKey, number)
}

// keyInScope is the key of the ticket numbered number in the scope of the ticket with key.
func keyInScope(key string, number int) string {
	k, _ := parseTicketKey(key)
	if k.jira {
		return k.scope + "-" + strconv.Itoa(number)
	}
	return k.scope + "#" + strconv.Itoa(number)
}

// subissueKeys is the keys, lower-cased, of the sub-tasks of the ticket parentKey whose latest entry of kind subissue
// in entries, oldest first, keep holds for.
func subissueKeys(entries []factory.Entry, parentKey string, keep func(factory.SubissueData) bool) map[string]bool {
	keys := map[string]bool{}
	for key, data := range recordedSubissues(entries, parentKey) {
		keys[key] = keep(data)
	}
	return keys
}

// recordedSubissues is the data of each entry of kind subissue in entries, in their order, by its sub-task's lower-case
// key; an entry without a key names the sub-task numbered as it is in parentKey's scope.
func recordedSubissues(entries []factory.Entry, parentKey string) iter.Seq2[string, factory.SubissueData] {
	return func(yield func(string, factory.SubissueData) bool) {
		for _, e := range entries {
			var data factory.SubissueData
			if e.Kind != factory.KindSubissue || json.Unmarshal(e.Data, &data) != nil {
				continue
			}
			key := data.Key
			if key == "" {
				key = keyInScope(parentKey, data.Number)
			}
			if !yield(strings.ToLower(key), data) {
				return
			}
		}
	}
}

// scopeWord is what the scope of the work item's ticket is called: a repo on GitHub, a project in Jira.
func (s ToolSet) scopeWord() string {
	if k, _ := parseTicketKey(s.run.TicketKey); k.jira {
		return "project"
	}
	return "repo"
}

// numberedKey is a ticket key that names a ticket by a number within a scope: GitHub's owner/repo#12, in the repo
// owner/repo, or Jira's ABC-12, in the project ABC, whose keys number its issues uniquely too.
type numberedKey struct {
	scope  string
	number int
	jira   bool
}

var jiraKeyPattern = regexp.MustCompile(`^([A-Z][A-Z0-9_]*)-([1-9][0-9]*)$`)

// parseTicketKey is key's scope and number, or false for a key of neither form.
func parseTicketKey(key string) (numberedKey, bool) {
	if m := jiraKeyPattern.FindStringSubmatch(key); m != nil {
		n, err := strconv.Atoi(m[2])
		return numberedKey{scope: m[1], number: n, jira: true}, err == nil
	}
	i := strings.LastIndexByte(key, '#')
	if i <= 0 {
		return numberedKey{}, false
	}
	n, err := strconv.Atoi(key[i+1:])
	if err != nil || n <= 0 || strconv.Itoa(n) != key[i+1:] {
		return numberedKey{}, false
	}
	return numberedKey{scope: key[:i], number: n}, true
}

// isJiraKey reports whether key has the form of a Jira key, such as ABC-12.
func isJiraKey(key string) bool {
	k, ok := parseTicketKey(key)
	return ok && k.jira
}

// keyNumber is the number of a ticket key such as owner/repo#12 or ABC-12, 0 when it has none.
func keyNumber(key string) int {
	k, _ := parseTicketKey(key)
	return k.number
}
