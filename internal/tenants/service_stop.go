package tenants

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-kit/fault"
)

func (m *Manager) Stopping() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.stopping }

// PrepareStop fences both new account opens and every opened broker before
// inspecting active work. A refused stop reopens admission; it does not cancel
// workers, erase approvals or convert unknown outcomes into retryable work.
func (m *Manager) PrepareStop(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return fault.New(409, "core_stopped", "Core 已经停止")
	}
	m.stopping = true
	blocked := []protocol.LifecycleBlocker{}
	var result error
	for _, t := range m.opened {
		items, err := t.Execution.PauseAdmission(ctx)
		result = errors.Join(result, err)
		blocked = append(blocked, items...)
		items, err = t.Assistant.ServiceBlockers(ctx)
		result = errors.Join(result, err)
		blocked = append(blocked, items...)
	}
	if result != nil || len(blocked) > 0 {
		m.stopping = false
		for _, t := range m.opened {
			result = errors.Join(result, t.Execution.ResumeAdmission(ctx))
		}
		if result != nil {
			return result
		}
		raw, _ := json.Marshal(map[string]any{"blocked": blocked})
		return &fault.Error{Status: 409, Code: "core_stop_blocked", Detail: "仍有运行任务或未确认回执，Core 保留运行", Current: raw}
	}
	return nil
}
