package tenants

import (
	"context"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-kit/fault"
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
