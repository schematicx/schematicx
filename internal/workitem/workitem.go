// Package workitem holds work items: an issue admitted into a factory, and the rules for naming them.
package workitem

import (
	"strconv"
	"strings"
	"time"
)

// WorkItem is one GitHub issue admitted into a factory, numbered within its factory's letter.
type WorkItem struct {
	Factory string
	// Letter is the factory's letter when the work item was admitted; it stays the work item's even if the
	// factory's letter changes later.
	Letter         string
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

// Ref is the work item's reference, its letter in upper case and its number: G-12.
func (w WorkItem) Ref() string {
	return Ref(w.Letter, w.Number)
}

// Ref is the reference for letter and number, the letter in upper case: G-12.
func Ref(letter string, number int) string {
	return NormalLetter(letter) + "-" + strconv.Itoa(number)
}

// NormalLetter is letter as references show it, so g and G name the same letter.
func NormalLetter(letter string) string {
	return strings.ToUpper(letter)
}
