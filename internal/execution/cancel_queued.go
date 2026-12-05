package execution

import (
	"context"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// CancelQueued preserves a provider's queue-only cancellation contract. The
// task store repeats the queued CAS so a worker starting after the read wins
// without being cancelled as an already-issued provider request.
func (b *Broker) CancelQueued(ctx context.Context, id string) (taskstore.Task, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t, err := b.Store.Task(ctx, id)
	if err != nil {
		return t, err
	}
	if t.Status != "queued" {
		return t, fault.New(409, "task_already_issued", "任务已开始或状态已变化，不能按排队任务取消")
	}
	if t.Request.Kind == "integration" || t.ExecutionProtocol == 2 && taskstore.ExecutionOwner(t) != taskstore.ModelOwner {
		return t, fault.New(409, "task_owner_mismatch", "任务须由其原属执行器处理")
	}
	return b.Store.CancelQueuedModelTask(ctx, id)
}
