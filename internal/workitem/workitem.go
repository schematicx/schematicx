// Package workitem holds work items: an issue admitted into a factory, and the rules for naming them.
package workitem

import (
	"strconv"
	"strings"
	"time"
)

// WorkItem is one GitHub issue admitted into a factory, numbered within that factory.
type WorkItem struct {
	Factory        string
	Number         int
	Repo           string
	Issue          int
	Title          string
	Body           string
	Author         string
	IssueCreatedAt time.Time
	Station        string
	CreatedAt      time.Time
}

// Ref is the work item's reference, the factory's letter in upper case and the number: G-12.
func Ref(letter string, number int) string {
	return strings.ToUpper(letter) + "-" + strconv.Itoa(number)
}
