package assistantturn

import (
	"context"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func runStatus(detail protocol.AssistantRunDetail) string {
	var out struct {
		Status string `json:"status"`
	}
	json.Unmarshal(detail.Run, &out)
	return out.Status
}

// Cancel only signals this manager's exact live child. Imported IDs, unknown
// jobs and another account's run cannot be adopted as a process to stop.
func (m *Manager) Cancel(ctx context.Context, account, conversation, id string, records assistant.Records, authorize func(context.Context) error) (protocol.AssistantRunDetail, error) {
	if authorize == nil {
		return protocol.AssistantRunDetail{}, fault.New(403, "forbidden", "运行身份端口未连接")
	}
	if err := authorize(ctx); err != nil {
		return protocol.AssistantRunDetail{}, err
	}
	current, err := records.Run(ctx, conversation, id)
	if err != nil {
		return protocol.AssistantRunDetail{}, err
	}
	switch runStatus(current) {
	case "completed", "failed", "cancelled", "interrupted":
		return current, nil
	case "running", "cancelling":
	default:
		return protocol.AssistantRunDetail{}, fault.New(409, "run_not_active", "运行已暂停或正在等待交互")
	}
	m.mu.Lock()
	job := m.entries[runKey{account, conversation, id}]
	m.mu.Unlock()
	if job == nil {
		// Completion may have raced the initial read. Query once; never attach a
		// new worker or infer process ownership from the persisted run ID.
		latest, err := records.Run(ctx, conversation, id)
		if err != nil {
			return protocol.AssistantRunDetail{}, err
		}
		switch runStatus(latest) {
		case "completed", "failed", "cancelled", "interrupted":
			return latest, nil
		}
		return protocol.AssistantRunDetail{}, fault.New(503, "run_ownership_lost", "此运行没有当前进程持有的执行器，请先核对状态")
	}
	job.userCancelled.Store(true)
	err = job.owned.MarkCancelling(ctx)
	job.cancel()
	if err != nil {
		return protocol.AssistantRunDetail{}, err
	}
	return records.Run(ctx, conversation, id)
}
