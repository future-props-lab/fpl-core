package tenants

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-kit/fault"
	"github.com/future-props-lab/fpl-kit/privatefile"
)

func (m *Manager) Stopping() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.stopping }

// PrepareStop fences both new account opens and every opened broker before
// inspecting active work. A refused stop reopens admission; it does not cancel
// workers, erase approvals or convert unknown outcomes into retryable work.
func (m *Manager) PrepareStop(ctx context.Context) error {
	return m.PrepareStopForAccounts(ctx, nil)
}

// PrepareStopForAccounts additionally checks existing inactive/unopened
// profiles from the identity owner's current account list. It must not Open a
// tenant: recovery and model scheduling are not part of a stop safety probe.
func (m *Manager) PrepareStopForAccounts(ctx context.Context, accounts []protocol.Account) error {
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
		items, err = t.Store.ControllerBlockers(ctx)
		result = errors.Join(result, err)
		blocked = append(blocked, items...)
		items, err = t.Assistant.ServiceBlockers(ctx)
		result = errors.Join(result, err)
		blocked = append(blocked, items...)
	}
	for _, account := range accounts {
		if m.opened[account.ID] != nil {
			continue
		}
		items, err := m.unopenedControllerBlockers(ctx, account)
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

func (m *Manager) unopenedControllerBlockers(ctx context.Context, account protocol.Account) ([]protocol.LifecycleBlocker, error) {
	root := m.location(account)
	if _, err := privatefile.CheckRoot(root); err != nil {
		return nil, err
	}
	raw, err := privatefile.Read(filepath.Join(root, "profile.json"), 4096)
	if err != nil {
		return nil, err
	}
	var p profile
	if json.Unmarshal(raw, &p) != nil || p.Schema != 1 || p.AccountID != account.ID || account.ID == "" {
		return nil, fmt.Errorf("账号存储归属不匹配")
	}
	return taskstore.ReadControllerBlockers(ctx, filepath.Join(root, "state"))
}
