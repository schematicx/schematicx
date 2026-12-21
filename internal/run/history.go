package run

import (
	"encoding/json"
	"fmt"

	"github.com/schematicx/schematicx/internal/workitem"
)

// withDetail is a copy of history with Detail set to v as JSON, or nil when history is nil.
func withDetail(history *workitem.HistoryEntry, v any) (*workitem.HistoryEntry, error) {
	if history == nil {
		return nil, nil
	}
	detail, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("history detail: %w", err)
	}
	h := *history
	h.Detail = detail
	return &h, nil
}
