package jira_test

import (
	"testing"

	"github.com/schematicx/schematicx/internal/jira"
)

func TestTrust_TrustsOnlyTheListedAccountsAndNeverTheAccessesOwn(t *testing.T) {
	trust := jira.NewTrust([]string{"acc-ann", "acc-factory"}, "acc-factory")
	tests := []struct {
		account string
		want    bool
	}{
		{"acc-ann", true},
		{"acc-bob", false},
		{"acc-factory", false},
		{"ACC-ANN", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.account, func(t *testing.T) {
			// Given a trust listing acc-ann and acc-factory, whose access is acc-factory's

			// When asking whether tt.account may start work
			got := trust.MayStart(tt.account)

			// Then only acc-ann may
			if got != tt.want {
				t.Errorf("MayStart(%q) = %v, want %v", tt.account, got, tt.want)
			}
		})
	}
}
