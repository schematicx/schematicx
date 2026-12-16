package workitem_test

import (
	"testing"

	"github.com/schematicx/schematicx/internal/workitem"
)

func TestRef_JoinsTheUpperCaseLetterAndTheNumber(t *testing.T) {
	// Given the letter g and the number 12
	letter, number := "g", 12

	// When building the reference
	got := workitem.Ref(letter, number)

	// Then it is G-12
	if got != "G-12" {
		t.Errorf("Ref = %q, want G-12", got)
	}
}
