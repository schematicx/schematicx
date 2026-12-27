// Package workitem holds work items: an issue admitted into a factory, and the rules for naming them.
package workitem

import "github.com/schematicx/schematicx/internal/factory"

// WorkItem is one ticket admitted into a factory, or one item a station's schedule made.
type WorkItem = factory.WorkItem

// Origin is a station of a factory, by their names.
type Origin = factory.Origin

// Ref is the reference for letter and number, the letter in upper case: G-12.
func Ref(letter string, number int) string {
	return factory.Ref(letter, number)
}

// NormalLetter is letter as references show it, so g and G name the same letter.
func NormalLetter(letter string) string {
	return factory.NormalLetter(letter)
}
