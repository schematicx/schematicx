package httpapi

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/sqlite"
)

// NewWithPingEvery is New with GET /api/work-items/stream pinging after pingEvery of quiet.
func NewWithPingEvery(logger *slog.Logger, s *sqlite.Store, events *engine.Events, listen string, idleDays int,
	now func() time.Time, workItems WorkItems, retrier Retrier, replier Replier, mcpTools MCPTools,
	pingEvery time.Duration,
) http.Handler {
	return newHandler(logger, s, events, listen, idleDays, now, workItems, retrier, replier, mcpTools, pingEvery)
}
