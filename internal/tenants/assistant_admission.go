package tenants

import (
	"context"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// AdmitAssistant shares the same gate as PrepareStop. Expensive CLI/resource
// preparation must finish before entering; authorize is a local identity check.
// A successful stop cannot miss a run admitted between its scan and shutdown.
func (m *Manager) AdmitAssistant(ctx context.Context, account, conversation string, raw json.RawMessage, connection string, authorize func(context.Context) error) (assistant.OwnedRun, protocol.AssistantRunDetail, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.stopping {
		return assistant.OwnedRun{}, protocol.AssistantRunDetail{}, fault.New(409, "core_stopping", "Core 正在退出，未接收新的助手运行")
	}
	t := m.opened[account]
	if t == nil || t.Assistant == nil || authorize == nil {
		return assistant.OwnedRun{}, protocol.AssistantRunDetail{}, fault.New(503, "assistant_authorization_unavailable", "助手账号或运行身份端口未就绪")
	}
	records, err := t.Assistant.Records(t.AccountID, t.AccountID)
	if err != nil {
		return assistant.OwnedRun{}, protocol.AssistantRunDetail{}, err
	}
	return records.WithAuthorization(authorize).AdmitOwnedRun(ctx, conversation, raw, connection, t.AssistantBoot)
}

// ClaimAssistantAction shares the service-stop gate. Only a committed private
// claim may leave this gate and perform its bounded filesystem preparation.
func (m *Manager) ClaimAssistantAction(ctx context.Context, account, conversation, id string, authorize func(context.Context) error, available func(string) bool) (assistant.OwnedAction, json.RawMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.stopping {
		return assistant.OwnedAction{}, nil, fault.New(409, "core_stopping", "Core正在退出，未接收新的助手操作")
	}
	t := m.opened[account]
	if t == nil || t.Assistant == nil || authorize == nil {
		return assistant.OwnedAction{}, nil, fault.New(503, "assistant_authorization_unavailable", "助手账号或操作身份端口未就绪")
	}
	records, err := t.Assistant.Records(t.AccountID, t.AccountID)
	if err != nil {
		return assistant.OwnedAction{}, nil, err
	}
	return records.WithAuthorization(authorize).ClaimApprovedAction(ctx, conversation, id, t.AssistantBoot, available)
}
