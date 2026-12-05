// Package videoprovider implements the pinned AutoDL and ZEALMAN wire contracts.
// It owns no tasks, scheduling, retries, credentials, downloads or publication.
package videoprovider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

const (
	AutoDL  = "autodl_video"
	Zealman = "zealman_video"
	U17     = "U17-9图1视频3音频V1-api"
	U06     = "U06-9图3音频-V5"
)
const maxReferences = 45 << 20

// Access must check the current account, application, resource and credential
// grants. Neither callbacks nor credentials are retained in observations.
type Access struct {
	Authorize         func(context.Context) error
	ResolveCredential func(context.Context) (string, error)
}

func (Access) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "videoprovider.Access(redacted)") }
func (Access) MarshalJSON() ([]byte, error) { return nil, fault("private_capability", false, false) }

// Fault never wraps upstream errors, response bodies, URLs or credentials.
// Attempted means the transport was called; Uncertain is not a terminal state.
type Fault struct {
	Code                 string
	Attempted, Uncertain bool
}

func (f *Fault) Error() string                            { return "video provider: " + f.Code }
func fault(code string, attempted, uncertain bool) *Fault { return &Fault{code, attempted, uncertain} }

type Defaults struct {
	Seed     *uint64
	ClientID string
}
type ReferenceSlot struct{ ID, Kind, Role string }
type ReferenceValue struct {
	slot  ReferenceSlot
	mime  string
	size  int64
	value string
}

func NewReferenceValue(slot ReferenceSlot, mime string, size int64, value string) ReferenceValue {
	return ReferenceValue{slot, mime, size, value}
}
func (ReferenceValue) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "videoprovider.ReferenceValue(private)")
}
func (ReferenceValue) MarshalJSON() ([]byte, error) {
	return nil, fault("private_reference", false, false)
}

// ReferenceStream is opened by the owner after checking resource ownership.
// Name is a caller-generated opaque upload basename, never the source filename.
type ReferenceStream struct {
	Slot       ReferenceSlot
	MIME, Name string
	Size       int64
	Open       func(context.Context) (io.ReadCloser, error)
}

type Telemetry struct {
	Phase            string   `json:"phase"`
	QueuePosition    int      `json:"queue_position,omitempty"`
	ReportedProgress *float64 `json:"reported_progress,omitempty"`
}
type observationData struct {
	TaskID     string         `json:"provider_task_id,omitempty"`
	ResultURL  string         `json:"result_url,omitempty"`
	UploadName string         `json:"upload_name,omitempty"`
	State      string         `json:"state"`
	ErrorCode  string         `json:"error_code,omitempty"`
	Telemetry  *Telemetry     `json:"telemetry,omitempty"`
	Inline     *InlineSummary `json:"inline_result,omitempty"`
}

// Observation carries positive facts even when returned with late authorization
// failure. Only the owner may persist PrivateJSON; it is never a TaskOutcome.
type Observation struct {
	data          observationData
	inline        InlineResult
	inlinePresent bool
	resultErr     error
}

func (Observation) Format(s fmt.State, _ rune) { fmt.Fprint(s, "videoprovider.Observation(private)") }
func (Observation) MarshalJSON() ([]byte, error) {
	return nil, fault("private_observation", false, false)
}
func (o Observation) PrivateJSON() ([]byte, error) {
	if strings.HasPrefix(o.data.ResultURL, "data:") {
		return nil, fault("inline_sink_required", false, false)
	}
	return json.Marshal(o.data)
}
func (o Observation) State() string      { return o.data.State }
func (o Observation) HasTaskID() bool    { return o.data.TaskID != "" }
func (o Observation) HasResultURL() bool { return o.data.ResultURL != "" || o.inlinePresent }

// Prepared is immutable. Snapshot contains normalized input, including explicit
// seed/client ID; persist it before issuing any upload or paid submission.
type Prepared struct {
	kind, model, clientID string
	payload               map[string]any
	slots                 []ReferenceSlot
}

func (Prepared) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "videoprovider.Prepared(private)") }
func (Prepared) MarshalJSON() ([]byte, error) { return nil, fault("private_prepared", false, false) }
func (p Prepared) Snapshot() ([]byte, error) {
	return json.Marshal(struct {
		Version  int            `json:"version"`
		Kind     string         `json:"kind"`
		Model    string         `json:"model"`
		ClientID string         `json:"client_id,omitempty"`
		Payload  map[string]any `json:"payload"`
	}{1, p.kind, p.model, p.clientID, p.payload})
}
func (p Prepared) References() []ReferenceSlot { return append([]ReferenceSlot(nil), p.slots...) }
func (p Prepared) UsesTemporaryURLs() bool {
	return p.model == "minimax_h3_zm_titi" || p.model == "minimax_h3_zm_titim"
}
