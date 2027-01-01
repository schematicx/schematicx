package runner

import (
	"encoding/json"
	"errors"
	"time"
)

// ProtocolVersion is the version of the runner protocol this program speaks, sent in ProtocolHeader on every call by a
// runner and on every answer by an engine. An engine of version 1 names none.
const ProtocolVersion = 2

// answerProtocolVersion is the first protocol version whose engine reads Answer outputs and the fields of ToolCall that
// go with them.
const answerProtocolVersion = 2

// OldestProtocolVersion is the oldest runner protocol version the engine's side speaks; a call with an older one is
// refused with 426 and a VersionRefusal.
const OldestProtocolVersion = 1

// ProtocolHeader is the header every call of the runner protocol, and every answer to one, carries its version in.
const ProtocolHeader = "Schematicx-Runner-Protocol"

// ProtocolPath is the path under which the runner protocol's endpoints are served.
const ProtocolPath = "/runner/v1/"

// The bodies below are the runner protocol's JSON. The data they carry (TurnRequest, Output, TurnEnd, TurnStop,
// ActionRequest, ActionAnswer) travels in encoding/json's default shape, keyed by Go field name, as the engine already
// stores turn requests and action answers; renaming one of their fields changes the protocol.

// AnnounceBody is the body of POST announce.
type AnnounceBody struct {
	Holder      string            `json:"holder"`
	Places      int               `json:"places"`
	Unavailable map[string]string `json:"unavailable,omitempty"`
	Draining    StrictBool        `json:"draining,omitempty"`
	Session     string            `json:"session,omitempty"`
	Protocol    int               `json:"protocol"`
}

// StrictBool is a JSON true or false; unlike bool, which encoding/json leaves as it is for null, it refuses null.
type StrictBool bool

// UnmarshalJSON reads true or false and refuses anything else, null too.
func (b *StrictBool) UnmarshalJSON(data []byte) error {
	var v *bool
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	if v == nil {
		return errors.New("null is neither true nor false")
	}
	*b = StrictBool(*v)
	return nil
}

// HeldPlaces answers POST places: how many runs hold a place on the holder.
type HeldPlaces struct {
	Held int `json:"held"`
}

// HolderBody is the body of POST jobs/{id}/extend and places.
type HolderBody struct {
	Holder string `json:"holder"`
}

// TakeBody is the body of POST jobs/take and actions/take. Session names the runner's client, a new one each time it
// starts, and Take numbers its takes from 1, growing with each new take and the same each time one is sent again: a
// take the engine gave a job or an action is answered with that job or action again while it lasts, and a take
// numbered below one the engine saw of the same session is a stale copy that gets nothing.
type TakeBody struct {
	Holder  string `json:"holder"`
	Session string `json:"session"`
	Take    int64  `json:"take"`
}

// TakenJob answers POST jobs/take with a job; no job is 204 No Content.
type TakenJob struct {
	Job     int64       `json:"job"`
	Request TurnRequest `json:"request"`
}

// Extension answers POST jobs/{id}/extend: the lease's new end when Extended, and the turn's stop once it is to end.
type Extension struct {
	Extended bool      `json:"extended"`
	Until    time.Time `json:"until"`
	Stop     *TurnStop `json:"stop,omitempty"`
}

// ReportBody is the body of POST jobs/{id}/reports.
type ReportBody struct {
	Holder  string   `json:"holder"`
	Number  int64    `json:"number"`
	Outputs []Output `json:"outputs,omitempty"`
	Session string   `json:"session,omitempty"`
	End     *TurnEnd `json:"end,omitempty"`
}

// ReportReceipt answers POST jobs/{id}/reports as Jobs.ReportJob does.
type ReportReceipt struct {
	Stored   bool      `json:"stored"`
	Expected int64     `json:"expected"`
	Stop     *TurnStop `json:"stop,omitempty"`
}

// TakenAction answers POST actions/take with an action; no action is 204 No Content.
type TakenAction struct {
	Job     int64         `json:"job"`
	Request ActionRequest `json:"request"`
}

// AnswerBody is the body of POST actions/{id}/answer.
type AnswerBody struct {
	Holder string        `json:"holder"`
	Answer *ActionAnswer `json:"answer"`
}

// ProtocolError is the body of every refusal but 426: what was wrong.
type ProtocolError struct {
	Error string `json:"error"`
}

// WrongKeyText is the Error of the engine's 401 to a call without the right key. Client knows the engine's refusal of
// its key by it from a proxy's own 401, so changing it changes the protocol.
const WrongKeyText = "the runner key is missing or wrong"

// VersionRefusal is the body of 426 Upgrade Required: the oldest protocol version the engine speaks.
type VersionRefusal struct {
	Error  string `json:"error"`
	Needed int    `json:"needed"`
}
