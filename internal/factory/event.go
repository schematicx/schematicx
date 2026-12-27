package factory

import "time"

// PauseEventKind is what happened to the whole factory.
type PauseEventKind string

// The kinds of factory event.
const (
	FactoryPaused  PauseEventKind = "paused"
	FactoryResumed PauseEventKind = "resumed"
)

// PauseEvent is a pause or resume of the whole factory at At, by the connection named Connection, for Reason.
type PauseEvent struct {
	At         time.Time
	Kind       PauseEventKind
	Connection string
	Reason     string
}
