// Package workitem holds work items: an issue admitted into a factory, and the rules for naming them.
package workitem

import (
	"strconv"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/ticket"
)

// WorkItem is one ticket admitted into a factory, or one item a station's schedule made, numbered within its factory's
// letter.
type WorkItem struct {
	Factory string
	// Letter is the factory's letter at admission; it stays even if the factory's letter changes.
	Letter string
	Number int
	Repo   string
	// Ticket is the ticket the work item was admitted from, nil for a work item a station's schedule made.
	Ticket *ticket.Ticket
	// Title and Body are the text the work item's next run works from: the ticket's, or the schedule's.
	Title     string
	Body      string
	Station   string
	CreatedAt time.Time
	// ScheduledBy is the station whose schedule made the work item, which then has no ticket. It is empty for a work
	// item admitted from a ticket.
	ScheduledBy string
	// Origin is the factory station whose agent filed the work item's issue, nil when no agent did.
	Origin *Origin
	// StartStation is the station the work item was admitted at from a labelled issue. It is empty for a scheduled work
	// item and for one admitted before the store recorded it.
	StartStation string
	// Ended is whether the work item has gone through its factory's end; Station then stays the last station it was at.
	Ended bool
}

// Origin is a station of a factory, by their names.
type Origin struct {
	Factory string
	Station string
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
