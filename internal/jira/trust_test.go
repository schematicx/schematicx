package jira_test

import (
	"testing"

	"github.com/schematicx/schematicx/internal/jira"
)

func TestTrust_TrustsOnlyTheListedAccountsAndNeverOwnAccount(t *testing.T) {
	trust := jira.NewTrust([]string{"acc-ann", jira.OwnAccount})
	tests := []struct {
		account string
		want    bool
	}{
		{"acc-ann", true},
		{"acc-bob", false},
		{jira.OwnAccount, false},
		{"ACC-ANN", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.account, func(t *testing.T) {
			// Given a trust listing acc-ann and, by mistake, OwnAccount

			// When asking whether tt.account may start work
			got := trust.MayStart(tt.account)

			// Then only acc-ann may
			if got != tt.want {
				t.Errorf("MayStart(%q) = %v, want %v", tt.account, got, tt.want)
			}
		})
	}
}
