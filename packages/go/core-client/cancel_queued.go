package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"sync"
)

// QueuedCancellation is produced only after this SDK receives a successful
// queue-only cancellation. Persisted Task DTOs cannot recreate this capability.
// Copies share one consumption state; it contains no token or HTTP context.
type QueuedCancellation struct{ state *queuedCancellationState }
type queuedCancellationState struct {
	mu                     sync.Mutex
	consumed               bool
	owner, application, id string
	task                   json.RawMessage
}

func (QueuedCancellation) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("排队取消证明不能序列化")
}
func (*QueuedCancellation) UnmarshalJSON([]byte) error {
	return fmt.Errorf("排队取消证明不能从JSON恢复")
}
func (QueuedCancellation) Format(s fmt.State, _ rune) { fmt.Fprint(s, "<private queued cancellation>") }
func cloneCancellationTask(raw json.RawMessage) protocol.Task {
	var task protocol.Task
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	_ = d.Decode(&task)
	return task
}
func (c QueuedCancellation) AccountID() string {
	if c.state == nil {
		return ""
	}
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	return c.state.owner
}
func (c QueuedCancellation) Task() protocol.Task {
	if c.state == nil {
		return protocol.Task{}
	}
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	return cloneCancellationTask(c.state.task)
}
func cancellationRequest(raw protocol.Execution) ([]byte, error) {
	if err := raw.Normalize(); err != nil {
		return nil, err
	}
	return json.Marshal(raw)
}
func unissuedCancellationTask(t protocol.Task) bool {
	return t.ID != "" && t.Status == "cancelled" && t.Progress == 0 && t.ProviderTaskID == "" && t.Text == "" && t.Outcome == nil && t.Error == nil && !t.CanResume && (len(t.Result) == 0 || bytes.Equal(bytes.TrimSpace(t.Result), []byte("null")))
}

// Consume validates the canonical Core account/application/CoreTask/request before
// giving one provider transaction the confirmed receipt. A rollback or unknown
// local COMMIT cannot mint a second capability from this object or its copies.
func (c QueuedCancellation) Consume(account, application, id string, request protocol.Execution) (protocol.Task, error) {
	bad := func() (protocol.Task, error) {
		return protocol.Task{}, fmt.Errorf("排队取消证明范围不符或已使用")
	}
	if c.state == nil {
		return bad()
	}
	s := c.state
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.consumed || s.owner != account || s.application != application || s.id != id {
		return bad()
	}
	task := cloneCancellationTask(s.task)
	a, ea := cancellationRequest(request)
	b, eb := cancellationRequest(task.Request)
	if ea != nil || eb != nil || !bytes.Equal(a, b) || task.Request.ApplicationID != application || !unissuedCancellationTask(task) {
		return bad()
	}
	s.consumed = true
	return task, nil
}

func (c *Client) CancelQueued(ctx context.Context, session, id string) (QueuedCancellation, error) {
	identity, err := c.Introspect(ctx, session)
	if err != nil {
		return QueuedCancellation{}, err
	}
	if identity.Account.ID == "" || identity.Audience != c.application {
		return QueuedCancellation{}, fmt.Errorf("排队取消账号范围不符")
	}
	var result protocol.Task
	if err = c.call(ctx, session, "task.cancel", map[string]any{"id": id, "queued_only": true}, &result); err != nil {
		return QueuedCancellation{}, err
	}
	if !unissuedCancellationTask(result) || result.ID != id || result.Request.ApplicationID != c.application || result.Request.Kind != "model" {
		return QueuedCancellation{}, fmt.Errorf("Core排队取消回执未完整确认")
	}
	if _, err = cancellationRequest(result.Request); err != nil {
		return QueuedCancellation{}, err
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return QueuedCancellation{}, err
	}
	return QueuedCancellation{state: &queuedCancellationState{owner: identity.Account.ID, application: c.application, id: id, task: raw}}, nil
}

// CancelQueuedTask refuses an issued task even if it starts between the
// caller's last observation and this request. It never cancels active work.
func (c *Client) CancelQueuedTask(ctx context.Context, session, id string) (protocol.Task, error) {
	receipt, err := c.CancelQueued(ctx, session, id)
	return receipt.Task(), err
}
