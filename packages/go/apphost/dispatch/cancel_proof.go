package dispatch

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

const cancellationProofFormat = "go-dispatch-unissued-cancellation-v1"

type cancellationProof struct {
	Format      string         `json:"format"`
	Kind        string         `json:"kind"`
	Owner       string         `json:"provider_owner"`
	Account     string         `json:"core_account_id,omitempty"`
	ID          string         `json:"dispatch_id"`
	Application string         `json:"application_id"`
	CoreTaskID  string         `json:"core_task_id,omitempty"`
	Binding     string         `json:"binding_sha256"`
	Task        *protocol.Task `json:"queued_only_receipt,omitempty"`
	RecordedAt  int64          `json:"recorded_at_unix_nano"`
}

func cancelConflict() error {
	return fault.New(409, "dispatch_cancel_conflict", "未发出取消证明与原调用范围不符")
}
func emptyCancelValue(raw json.RawMessage) bool {
	return len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}
func cancellationBinding(record Record) (string, error) {
	if record.ID == "" || record.Owner == "" || len(record.Fingerprint) != 64 || len(record.Legacy) != 0 || record.Envelope.Schema != 2 {
		return "", cancelConflict()
	}
	e := record.Envelope
	e.Value = nil
	raw, err := json.Marshal(struct {
		ID, Owner, Fingerprint, CoreTaskID string
		Envelope                           Envelope
	}{record.ID, record.Owner, record.Fingerprint, record.TaskID, e})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw)), nil
}
func cancellationRequestsMatch(a, b protocol.Execution) bool {
	if a.Normalize() != nil || b.Normalize() != nil {
		return false
	}
	x, ex := json.Marshal(a)
	y, ey := json.Marshal(b)
	return ex == nil && ey == nil && bytes.Equal(x, y)
}
func cancellationTaskUnissued(task protocol.Task) bool {
	return task.Status == "cancelled" && task.Outcome == nil && task.ProviderTaskID == "" && task.Progress == 0 && task.Text == "" && task.Error == nil && !task.CanResume && emptyCancelValue(task.Result)
}
func makeCancellationProof(record Record, account string, task *protocol.Task) (json.RawMessage, error) {
	binding, err := cancellationBinding(record)
	if err != nil {
		return nil, err
	}
	p := cancellationProof{Format: cancellationProofFormat, Kind: "prepared", Owner: record.Owner, Account: account, ID: record.ID, Application: record.Envelope.Request.ApplicationID, CoreTaskID: record.TaskID, Binding: binding, Task: task, RecordedAt: time.Now().UnixNano()}
	if task != nil {
		p.Kind = "core-queued-only"
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	check := record
	check.Status = "cancelled"
	check.Envelope.Value = raw
	if !confirmedUnissuedCancellation(check) {
		return nil, cancelConflict()
	}
	return raw, nil
}
func confirmedUnissuedCancellation(record Record) bool {
	if record.Status != "cancelled" {
		return false
	}
	var p cancellationProof
	d := json.NewDecoder(bytes.NewReader(record.Envelope.Value))
	d.UseNumber()
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF || p.Format != cancellationProofFormat || p.RecordedAt <= 0 {
		return false
	}
	binding, err := cancellationBinding(record)
	if err != nil || p.Binding != binding || p.Owner != record.Owner || p.ID != record.ID || p.Application == "" || p.Application != record.Envelope.Request.ApplicationID || p.CoreTaskID != record.TaskID {
		return false
	}
	switch p.Kind {
	case "prepared":
		return p.Account == "" && p.Task == nil && record.TaskID == "" && record.Envelope.ResourceID == ""
	case "core-queued-only":
		return p.Account != "" && p.Task != nil && p.Task.ID == record.TaskID && record.TaskID != "" && p.Task.Request.ApplicationID == p.Application && p.Task.Request.Kind == "model" && cancellationTaskUnissued(*p.Task) && cancellationRequestsMatch(record.Envelope.Request, p.Task.Request)
	default:
		return false
	}
}
